package runhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"strings"
	"time"

	"lever/internal/localipc"
	"lever/internal/model"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const checkpointInterval = 2 * time.Second

type ItemProgress struct {
	ID         string `json:"id"`
	Checkpoint int64  `json:"checkpoint"`
	Append     string `json:"append"`
}

type itemCheckpoint struct {
	model.Item
	seq int64
}

func durableWrite(operation func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return retryBusy(ctx, func() error { return operation(ctx) })
}

func isBusy(err error) bool {
	var failure *sqlite.Error
	return errors.As(err, &failure) && failure.Code()&0xff == sqlite3.SQLITE_BUSY
}

func retryBusy(ctx context.Context, operation func() error) error {
	for {
		err := operation()
		if !isBusy(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: %v", ctx.Err(), err)
		case <-time.After(Poll):
		}
	}
}

func (w *worker) pollItems(now time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.items) == 0 {
		return nil
	}
	if now.Sub(w.checkpointAt) >= checkpointInterval {
		return w.commitLocked(w.ctx, "", nil)
	}
	if !w.changed {
		return nil
	}
	var updates []ItemProgress
	for _, item := range w.items {
		base, ok := w.checkpoints[item.ID]
		if !ok || !item.StreamsText() {
			return w.commitLocked(w.ctx, "", nil)
		}
		suffix, extends := strings.CutPrefix(item.Text, base.Text)
		base.Text = item.Text
		if !extends || !reflect.DeepEqual(base.Item, item) {
			return w.commitLocked(w.ctx, "", nil)
		}
		if suffix != "" {
			updates = append(updates, ItemProgress{ID: item.ID, Checkpoint: base.seq, Append: suffix})
		}
	}
	if len(updates) > 0 {
		select {
		case w.progress <- updates:
		default:
			return nil
		}
	}
	w.changed = false
	return nil
}

func sendProgress(ctx context.Context, dir, token string, frames <-chan []ItemProgress) {
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return localipc.Dial(ctx, dir) }}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 500 * time.Millisecond}
	for {
		select {
		case <-ctx.Done():
			return
		case frame := <-frames:
			data, err := json.Marshal(frame)
			if err != nil {
				continue
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://lever/internal/run-progress", bytes.NewReader(data))
			if err != nil {
				continue
			}
			req.Header.Set("Authorization", "Bearer "+token)
			if res, err := client.Do(req); err == nil {
				res.Body.Close()
			}
		}
	}
}
