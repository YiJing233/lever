package httpapi_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"lever/internal/cli"
	"lever/internal/eventstream"
	"lever/internal/model"
	"lever/internal/store"
)

func TestReplayCoalescesAdjacentRunUpdates(t *testing.T) {
	f := newFixture(t)
	f.startLocalCLI()
	agent := f.agent("codex")
	chat := f.chat(agent)
	run := f.wait(f.send(chat.ID, "main", "", "[approval]").ID, "waiting_user")
	approval := f.pendingRequestForRun(run.ID)
	other := f.wait(f.send(f.chat(agent).ID, "main", "", "hello").ID, "completed")
	update := model.Event{Type: "run", ChatID: chat.ID, RunID: run.ID}
	request := model.Event{Type: "request", ChatID: chat.ID, RequestID: approval.ID}
	otherUpdate := model.Event{Type: "run", ChatID: other.ChatID, RunID: other.ID}
	var cursor int64
	if err := f.a.Store.Write(t.Context(), func(tx *sql.Tx) error {
		if err := tx.QueryRow("SELECT MAX(sequence) FROM events").Scan(&cursor); err != nil {
			return err
		}
		// Fill one page with a single run, then interleave an approval and another run.
		for range 100 {
			if err := store.Event(tx, update); err != nil {
				return err
			}
		}
		for _, e := range []model.Event{update, request, update, otherUpdate, update, update} {
			if err := store.Event(tx, e); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	t.Run("SSE reconnect", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.s.URL+"/api/events?scope=local&toolOutput=lazy", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+f.s.Token)
		req.Header.Set("Last-Event-ID", strconv.FormatInt(cursor, 10))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		wantOffsets := []int64{100, 101, 102, 103, 104, 106}
		wantIDs := []string{run.ID, run.ID, approval.ID, run.ID, other.ID, run.ID}
		index := 0
		err = eventstream.Consume(ctx, res.Body, func(record eventstream.Record) error {
			var e model.Event
			if err := json.Unmarshal(record.Data, &e); err != nil {
				return err
			}
			var id string
			if e.Run != nil {
				id = e.Run.ID
			} else if e.Request != nil {
				id = e.Request.ID
			}
			if record.ID != cursor+wantOffsets[index] || e.Sequence != record.ID || id != wantIDs[index] {
				t.Fatalf("event %d: offset %d, sequence %d, object %q", index, record.ID-cursor, e.Sequence, id)
			}
			index++
			if index == len(wantOffsets) {
				return io.EOF
			}
			return nil
		})
		if !errors.Is(err, io.EOF) || index != len(wantOffsets) {
			t.Fatalf("replayed %d events: %v", index, err)
		}
	})

	for _, test := range []struct {
		name, chatID, runID string
		offsets             []int64
	}{
		{"CLI filtered by chat and type", chat.ID, run.ID, []int64{100, 101, 103, 106}},
		{"CLI skips a whole filtered page", other.ChatID, other.ID, []int64{104}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			args := []string{"events", "tail", "--after", strconv.FormatInt(cursor, 10), "--chat", test.chatID, "--type", "run", "--limit", strconv.Itoa(len(test.offsets)), "--timeout", "3s"}
			if handled, err := cli.Run(args, f.a.Store.Dir, &out, io.Discard); err != nil || !handled {
				t.Fatalf("events tail: %v (handled %v)", err, handled)
			}
			var offsets []int64
			dec := json.NewDecoder(&out)
			for {
				var e model.Event
				if err := dec.Decode(&e); err == io.EOF {
					break
				} else if err != nil {
					t.Fatal(err)
				}
				if e.Run == nil || e.Run.ID != test.runID {
					t.Fatalf("unexpected %s event for run %q", e.Type, e.RunID)
				}
				offsets = append(offsets, e.Sequence-cursor)
			}
			if !slices.Equal(offsets, test.offsets) {
				t.Fatalf("replayed offsets %v, want %v", offsets, test.offsets)
			}
		})
	}
}
