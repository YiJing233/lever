package runhost

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"lever/internal/model"
)

func progressWorker(t *testing.T) (*worker, string) {
	t.Helper()
	dsn := "file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "worker.db")) + "?_pragma=busy_timeout(10)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; CREATE TABLE runtime_events(seq INTEGER PRIMARY KEY,run_id,kind,data,item_id,UNIQUE(run_id,item_id));`); err != nil {
		t.Fatal(err)
	}
	return &worker{db: db, id: "run", ctx: t.Context(), positions: map[string]int{}, progress: make(chan []ItemProgress, 20)}, dsn
}

func TestStreamingCheckpointsPreserveMailboxBoundaries(t *testing.T) {
	w, _ := progressWorker(t)
	item := model.Item{ID: "text", Kind: "text", Status: "running", Text: "开始"}
	send := func() {
		t.Helper()
		if err := w.Item(item); err != nil {
			t.Fatal(err)
		}
	}
	poll := func(now time.Time) {
		t.Helper()
		if err := w.pollItems(now); err != nil {
			t.Fatal(err)
		}
	}
	text := func() string {
		t.Helper()
		var stored string
		if err := w.db.QueryRow("SELECT data->>'$.text' FROM runtime_events WHERE kind='item' ORDER BY seq DESC LIMIT 1").Scan(&stored); err != nil {
			t.Fatal(err)
		}
		return stored
	}
	writes := func() int {
		t.Helper()
		var changes int
		if err := w.db.QueryRow("SELECT total_changes()").Scan(&changes); err != nil {
			t.Fatal(err)
		}
		return changes
	}
	send()
	poll(time.Now())
	initialWrites := writes()
	first := w.checkpointAt
	for tick := 1; tick < 20; tick++ {
		item.Text += "续"
		send()
		poll(first.Add(time.Duration(tick) * Poll))
		if got := text(); got != "开始" {
			t.Fatalf("tick %d leaked progress into mailbox: %q", tick, got)
		}
		select {
		case batch := <-w.progress:
			if len(batch) != 1 || batch[0].Checkpoint != 1 || "开始"+batch[0].Append != item.Text {
				t.Fatal(batch)
			}
		default:
			t.Fatalf("tick %d missing live frame", tick)
		}
	}
	if got := writes() - initialWrites; got != 0 {
		t.Fatalf("19 transient updates wrote %d rows", got)
	}
	poll(first.Add(checkpointInterval))
	if got := writes() - initialWrites; got != 1 || text() != item.Text {
		t.Fatalf("expected one durable checkpoint, got %d with %q", got, text())
	}
	item.Text += " before approval"
	send()
	if err := w.emit("ask", model.Request{ID: "request"}); err != nil {
		t.Fatal(err)
	}
	item.Text += " and after approval"
	send()
	poll(time.Now())
	if got := text(); got != item.Text || len(w.progress) != 0 {
		t.Fatalf("reused pre-approval checkpoint: %q", got)
	}
	item.Text = "replaced"
	item.Status = "completed"
	send()
	item.Status, item.Text = "running", "second block"
	send()
	poll(time.Now())
	rows, err := w.db.Query("SELECT kind,data FROM runtime_events ORDER BY seq")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var phases []string
	for rows.Next() {
		var kind, raw string
		if err := rows.Scan(&kind, &raw); err != nil {
			t.Fatal(err)
		}
		if kind == "item" {
			var legacy model.Item
			if err := json.Unmarshal([]byte(raw), &legacy); err != nil {
				t.Fatal(err)
			}
			phases = append(phases, legacy.Status+":"+legacy.Text)
		} else {
			phases = append(phases, kind)
		}
	}
	want := []string{"running:开始" + strings.Repeat("续", 19) + " before approval", "ask", "completed:replaced", "running:second block"}
	if rows.Err() != nil || !reflect.DeepEqual(phases, want) {
		t.Fatalf("legacy replay: %v, %v", phases, rows.Err())
	}
}

func TestControlSealsNonTextItems(t *testing.T) {
	w, _ := progressWorker(t)
	item := model.Item{ID: "plan", Kind: "plan", Status: "running", Title: "before"}
	if err := w.Item(item); err != nil {
		t.Fatal(err)
	}
	if err := w.pollItems(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := w.emit("ask", model.Request{ID: "request"}); err != nil {
		t.Fatal(err)
	}
	item.Title = "after"
	if err := w.Item(item); err != nil {
		t.Fatal(err)
	}
	if err := w.pollItems(time.Now()); err != nil {
		t.Fatal(err)
	}
	var order string
	if err := w.db.QueryRow(`SELECT group_concat(CASE WHEN kind='item' THEN data->>'$.title' ELSE kind END, ',') FROM (SELECT kind,data FROM runtime_events ORDER BY seq)`).Scan(&order); err != nil || order != "before,ask,after" {
		t.Fatalf("plan changed across approval: %q, %v", order, err)
	}
}

func TestBusyCheckpointPreservesFinalItem(t *testing.T) {
	w, dsn := progressWorker(t)
	locker, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer locker.Close()
	tx, err := locker.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	item := model.Item{ID: "tool", Kind: "tool", Status: "running", Text: "busy"}
	if err := w.Item(item); err != nil {
		t.Fatal(err)
	}
	if err := w.pollItems(time.Now()); !isBusy(err) || len(w.items) != 1 {
		t.Fatalf("lost pending item: %v, %v", w.items, err)
	}
	item.Status, item.Text = "completed", "final"
	done := make(chan error, 1)
	go func() { done <- w.Item(item) }()
	select {
	case err := <-done:
		t.Fatalf("did not wait for lock: %v", err)
	case <-time.After(3 * Poll):
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("did not recover")
	}
	var count int
	if err := w.db.QueryRowContext(context.Background(), "SELECT count(*) FROM runtime_events WHERE data->>'$.text'='final' AND data->>'$.status'='completed'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("final count %d: %v", count, err)
	}
}
