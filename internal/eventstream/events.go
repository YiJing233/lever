// Package eventstream delivers cursor-based Lever events from the authoritative store.
package eventstream

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"lever/internal/model"
	"lever/internal/store"
)

type View struct {
	Visible func(*model.Event) (bool, error)
	Project func(*model.Event)
}

type Options struct {
	Signal, Lazy, Live bool
}

func StreamOptions(query url.Values) Options {
	return Options{Signal: query.Get("mode") == "signal", Lazy: query.Get("toolOutput") == "lazy", Live: query.Get("live") == "1"}
}

func (o Options) PeerQuery() string {
	var q string
	if o.Signal {
		q = "&mode=signal&toolOutput=lazy"
	} else {
		if o.Live {
			q += "&live=1"
		}
		if o.Lazy {
			q += "&toolOutput=lazy"
		}
	}
	return q
}

func signal(e model.Event) model.Event {
	return model.Event{Type: e.Type, Sequence: e.Sequence, Epoch: e.Epoch, ChatID: e.ChatID, SessionID: e.SessionID, RunID: e.RunID, RequestID: e.RequestID, ReadSequence: e.ReadSequence, NodeID: e.NodeID, TaskNoteID: e.TaskNoteID, TaskNoteVersion: e.TaskNoteVersion}
}

func Serve(w http.ResponseWriter, r *http.Request, st *store.Store, authorize func() bool, view View) {
	f, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unavailable", 500)
		return
	}
	query := r.URL.Query()
	var cursor int64
	if h := r.Header.Get("Last-Event-ID"); h != "" {
		cursor, _ = strconv.ParseInt(h, 10, 64)
	} else if afterRaw := query.Get("after"); afterRaw == "latest" {
		cursor, _ = st.LatestEventSequence(r.Context())
	} else {
		cursor, _ = strconv.ParseInt(afterRaw, 10, 64)
	}
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	f.Flush()
	options := StreamOptions(query)
	var live <-chan model.Event
	if options.Live && !options.Signal {
		var stop func()
		live, stop = st.LiveText.Subscribe(query.Get("chat"))
		defer stop()
	}
	epoch := query.Get("epoch")
	_ = fromStore(r.Context(), st, epoch, cursor, options, authorize, view, live, func(rec Record) error {
		_ = rc.SetWriteDeadline(time.Now().Add(15 * time.Second))
		var err error
		switch rec.Type {
		case "heartbeat":
			_, err = fmt.Fprint(w, ": heartbeat\n\n")
		case "run-progress":
			_, err = fmt.Fprintf(w, "event: run-progress\ndata: %s\n\n", rec.Data)
		case "reset":
			_, err = fmt.Fprintf(w, "id: %d\nevent: reset\ndata: {}\n\n", rec.ID)
		default:
			_, err = fmt.Fprintf(w, "id: %d\ndata: %s\n\n", rec.ID, rec.Data)
		}
		if err == nil {
			f.Flush()
		}
		_ = rc.SetWriteDeadline(time.Time{})
		return err
	})
}

func Local(st *store.Store, options Options, view View) Source {
	return func(ctx context.Context, cursor int64, emit func(Record) error) error {
		if cursor < 0 {
			var err error
			cursor, err = st.LatestEventSequence(ctx)
			if err != nil {
				return err
			}
		}
		return fromStore(ctx, st, "", cursor, options, nil, view, nil, func(rec Record) error {
			if rec.Type == "heartbeat" {
				return nil
			}
			return emit(rec)
		})
	}
}

func fromStore(ctx context.Context, st *store.Store, epoch string, cursor int64, options Options, authorize func() bool, view View, live <-chan model.Event, emit func(Record) error) error {
	ch, unsubscribe := st.Subscribe()
	defer unsubscribe()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	canSee := func(event *model.Event) (bool, error) {
		if view.Visible == nil {
			return true, nil
		}
		return view.Visible(event)
	}
	for ctx.Err() == nil {
		if authorize != nil && !authorize() {
			return nil
		}
		page, err := st.ReplayPageWithEpoch(ctx, epoch, cursor)
		if err != nil {
			return err
		}
		cursor = page.Cursor
		if page.Reset {
			epoch = st.Epoch()
			if err := emit(Record{ID: cursor, Type: "reset", Data: []byte("{}")}); err != nil {
				return err
			}
		}
		visible := page.Events
		if !options.Signal {
			visible = visible[:0]
			for _, e := range page.Events {
				ok, err := canSee(&e)
				if err != nil {
					return err
				}
				if ok {
					visible = append(visible, e)
				}
			}
			visible, err = st.HydrateEvents(ctx, visible, options.Lazy)
			if err != nil {
				return err
			}
		}
		for _, e := range visible {
			if authorize != nil && !authorize() {
				return nil
			}
			if options.Signal || authorize != nil {
				ok, err := canSee(&e)
				if err != nil {
					return err
				}
				if !ok {
					continue
				}
			}
			if options.Signal {
				e = signal(e)
			} else if live != nil && e.Run != nil {
				st.LiveText.Overlay(e.Run)
			}
			if view.Project != nil {
				view.Project(&e)
			}
			if err := emit(Record{ID: e.Sequence, Data: []byte(store.JSON(e))}); err != nil {
				return err
			}
		}
		if page.Full {
			continue
		}
	wait:
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ch:
				break wait
			case <-ticker.C:
				if err := emit(Record{Type: "heartbeat"}); err != nil {
					return err
				}
				break wait
			case e := <-live:
				if !st.LiveText.Latest(&e) {
					continue
				}
				if authorize != nil && !authorize() {
					return nil
				}
				ok, err := canSee(&e)
				if err != nil {
					return err
				}
				if !ok {
					continue
				}
				if err := emit(Record{Type: "run-progress", Data: []byte(store.JSON(e))}); err != nil {
					return err
				}
			}
		}
	}
	return ctx.Err()
}
