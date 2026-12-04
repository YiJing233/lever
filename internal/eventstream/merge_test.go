package eventstream

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lever/internal/model"
)

func TestSignalPreservesTaskNoteID(t *testing.T) {
	ev := signal(model.Event{
		Type:            "task-note",
		Sequence:        42,
		NodeID:          "node-a",
		TaskNoteID:      "note-123",
		TaskNoteVersion: "ver-abc",
	})
	if ev.TaskNoteID != "note-123" || ev.TaskNoteVersion != "ver-abc" || ev.Type != "task-note" || ev.NodeID != "node-a" || ev.Sequence != 42 {
		t.Fatalf("signal stripped fields: %+v", ev)
	}
}

func TestMergeResetRunProgressEOFAndWake(t *testing.T) {
	var (
		mu       sync.Mutex
		wakeCh   = make(chan struct{})
		showNode atomic.Bool
		attempts atomic.Int32
		seenInit []int64
	)
	wake := func() <-chan struct{} {
		mu.Lock()
		defer mu.Unlock()
		return wakeCh
	}
	notifyWake := func() {
		mu.Lock()
		close(wakeCh)
		wakeCh = make(chan struct{})
		mu.Unlock()
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		Merge(w, r, "", wake, func(ctx context.Context) map[string]Source {
			if !showNode.Load() {
				return map[string]Source{}
			}
			return map[string]Source{
				"node-1": func(ctx context.Context, after int64, emit func(Record) error) error {
					n := attempts.Add(1)
					mu.Lock()
					seenInit = append(seenInit, after)
					mu.Unlock()
					if n == 1 {
						// Emit persisted event, live run-progress (ID == 0), and reset, then exit cleanly (EOF).
						if err := emit(Record{ID: 10, Data: []byte(`{"type":"run","runId":"r1"}`)}); err != nil {
							return err
						}
						if err := emit(Record{ID: 0, Type: "run-progress", Data: []byte(`{"type":"run-progress","runId":"r1","progress":{"id":"p1","kind":"text","base":"","append":"hi"}}`)}); err != nil {
							return err
						}
						if err := emit(Record{ID: 11, Type: "reset", Data: []byte(`{}`)}); err != nil {
							return err
						}
						return nil // clean EOF must reconnect, not silently die
					}
					if err := emit(Record{ID: 12, Data: []byte(`{"type":"run","runId":"r2"}`)}); err != nil {
						return err
					}
					<-ctx.Done()
					return ctx.Err()
				},
			}
		})
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/events?after=latest", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	// Wake the merge loop with a newly attached node — should NOT wait for the 5s ticker.
	started := time.Now()
	showNode.Store(true)
	notifyWake()

	var (
		gotRun1     bool
		gotProgress bool
		gotReset    bool
		gotRun2     bool
		wakeLatency time.Duration
	)
	err = Consume(ctx, resp.Body, func(rec Record) error {
		if wakeLatency == 0 {
			wakeLatency = time.Since(started)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Data, &body); err != nil {
			t.Errorf("invalid json payload %q: %v", string(rec.Data), err)
			return io.EOF
		}
		if body["nodeId"] != "node-1" {
			t.Errorf("expected nodeId=node-1, got %v", body["nodeId"])
		}
		switch {
		case rec.Type == "run-progress":
			gotProgress = true
		case rec.Type == "reset":
			if body["type"] != "reset" {
				t.Errorf("expected reset data.type=reset, got %v", body["type"])
			}
			gotReset = true
		case body["runId"] == "r1":
			gotRun1 = true
		case body["runId"] == "r2":
			gotRun2 = true
			return io.EOF
		}
		return nil
	})
	if err != nil && err != io.EOF {
		t.Fatalf("unexpected consume error: %v", err)
	}
	if !gotRun1 || !gotProgress || !gotReset || !gotRun2 {
		t.Fatalf("missing expected events: run1=%v progress=%v reset=%v run2=%v", gotRun1, gotProgress, gotReset, gotRun2)
	}
	if wakeLatency > 2*time.Second {
		t.Fatalf("expected instant wake discovery, took %v", wakeLatency)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seenInit) < 2 || seenInit[0] != -1 || seenInit[1] != 11 {
		t.Fatalf("expected initial after=-1 (latest) then resumed after=11 (unaffected by run-progress ID=0), got %v", seenInit)
	}
}
