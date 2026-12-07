package realtime

import (
	"context"
	"strings"
	"time"

	"lever/internal/model"
	"lever/internal/store"
)

const (
	hydrateRetryDelay = 150 * time.Millisecond
	maxHydrateRetries = 5
)

var worksEventSet = func() map[string]bool {
	out := map[string]bool{}
	for _, name := range strings.Split(store.WorksEventTypes, ",") {
		out[strings.Trim(name, "'")] = true
	}
	return out
}()

// IsWorksEvent reports whether an event type belongs to the Works / Automations stream.
func IsWorksEvent(eventType string) bool {
	return worksEventSet[eventType]
}

// BridgeOptions customizes how store events are projected onto Centrifuge channels.
type BridgeOptions struct {
	// NodeID selects channel naming: empty uses `local:*`, non-empty uses `node:<id>:*`.
	NodeID string
	// Visible optionally filters events (e.g. for remote peer scope enforcement).
	Visible func(*model.Event) (bool, error)
	// Project optionally mutates/sanitizes an event before publication.
	Project func(*model.Event)
}

// WatchStore reads committed SQLite events in strict sequence order and forwards
// 60ms coalesced latest-wins LiveText frames. It advances the replay cursor only
// after HydrateEvents succeeds; transient errors back off and retry, emitting a
// reset after repeated failures rather than silently dropping a batch.
func WatchStore(
	ctx context.Context,
	st *store.Store,
	hasListeners func() bool,
	onLive func(model.Event),
	onBatch func(events []model.Event, reset bool, cursor int64),
) {
	if st == nil || onBatch == nil {
		return
	}
	cursor, err := st.LatestEventSequence(ctx)
	if err != nil {
		return
	}

	if onLive != nil {
		stopLive := st.LiveText.RegisterHook(func(e model.Event) {
			if ctx.Err() != nil || e.ChatID == "" || e.Progress == nil {
				return
			}
			if hasListeners != nil && !hasListeners() {
				return
			}
			e.Epoch = st.Epoch()
			onLive(e)
		})
		defer stopLive()
	}

	watch, unsubscribe := st.Subscribe()
	defer unsubscribe()

	hydrateFailures := 0
	for ctx.Err() == nil {
		page, err := st.ReplayPage(ctx, cursor)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-watch:
				continue
			}
		}
		if hasListeners != nil && !hasListeners() {
			cursor = page.Cursor
			hydrateFailures = 0
			if page.Full {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-watch:
				continue
			}
		}

		var hydrated []model.Event
		if len(page.Events) > 0 {
			hydrated, err = st.HydrateEvents(ctx, page.Events, true)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				hydrateFailures++
				if hydrateFailures < maxHydrateRetries {
					timer := time.NewTimer(hydrateRetryDelay)
					select {
					case <-ctx.Done():
						timer.Stop()
						return
					case <-timer.C:
						continue
					}
				}
				hydrateFailures = 0
				cursor = page.Cursor
				onBatch(nil, true, cursor)
				continue
			}
			for i := range hydrated {
				if hydrated[i].Run != nil {
					st.LiveText.Overlay(hydrated[i].Run)
				}
			}
		}
		hydrateFailures = 0
		cursor = page.Cursor
		if page.Reset || len(hydrated) > 0 {
			onBatch(hydrated, page.Reset, cursor)
		}
		if page.Full {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-watch:
		}
	}
}

func overviewSignal(e model.Event) model.Event {
	out := model.Event{
		Type:            e.Type,
		Sequence:        e.Sequence,
		Epoch:           e.Epoch,
		NodeID:          e.NodeID,
		ChatID:          e.ChatID,
		SessionID:       e.SessionID,
		RunID:           e.RunID,
		RequestID:       e.RequestID,
		ReadSequence:    e.ReadSequence,
		ClearedSequence: e.ClearedSequence,
		Conversation:    e.Conversation,
		TaskNoteID:      e.TaskNoteID,
		TaskNoteVersion: e.TaskNoteVersion,
	}
	if e.Run != nil && !e.Run.Superseded {
		out.RunStatus = e.Run.Status
		out.RunWaiting = len(e.Run.WaitingOn) > 0
		out.RunCanPause = e.Run.CanPause
	}
	return out
}

// BridgeStore streams committed SQLite events (in strict sequence order) and
// 60ms coalesced latest-wins LiveText frames into broker until ctx is cancelled.
func BridgeStore(ctx context.Context, st *store.Store, broker *Broker, opts BridgeOptions) {
	if st == nil || broker == nil {
		return
	}
	overviewCh := LocalOverviewChannel
	worksCh := LocalWorksChannel
	chatCh := LocalChatChannel
	liveCh := LocalLiveChannel
	if opts.NodeID != "" {
		overviewCh = NodeOverviewChannel(opts.NodeID)
		worksCh = NodeWorksChannel(opts.NodeID)
		chatCh = func(chatID string) string { return NodeChatChannel(opts.NodeID, chatID) }
		liveCh = func(chatID string) string { return NodeLiveChannel(opts.NodeID, chatID) }
	}

	onLive := func(e model.Event) {
		if opts.NodeID != "" {
			e.NodeID = opts.NodeID
		}
		if opts.Visible != nil {
			ok, err := opts.Visible(&e)
			if err != nil || !ok {
				return
			}
		}
		if opts.Project != nil {
			opts.Project(&e)
		}
		_, _ = broker.Publish(liveCh(e.ChatID), e)
	}

	onBatch := func(events []model.Event, reset bool, cursor int64) {
		if reset {
			resetEv := model.Event{Type: "reset", Sequence: cursor, Epoch: st.Epoch(), NodeID: opts.NodeID}
			_, _ = broker.Publish(overviewCh, resetEv)
			_, _ = broker.Publish(worksCh, resetEv)
		}
		for _, e := range events {
			if opts.NodeID != "" {
				e.NodeID = opts.NodeID
			}
			if opts.Visible != nil {
				ok, err := opts.Visible(&e)
				if err != nil || !ok {
					continue
				}
			}
			if opts.Project != nil {
				opts.Project(&e)
			}
			if opts.NodeID != "" {
				RouteRemoteEvent(broker, opts.NodeID, e)
				continue
			}
			if e.ChatID != "" {
				_, _ = broker.Publish(chatCh(e.ChatID), e)
				_, _ = broker.Publish(overviewCh, overviewSignal(e))
			} else {
				_, _ = broker.Publish(overviewCh, e)
			}
			if worksEventSet[e.Type] {
				_, _ = broker.Publish(worksCh, e)
			}
		}
	}

	WatchStore(ctx, st, nil, onLive, onBatch)
}

// RouteRemoteEvent routes an already-hydrated, policy-filtered remote node event
// onto Centrifuge channels for nodeID with bounded recovery history.
func RouteRemoteEvent(broker *Broker, nodeID string, e model.Event) {
	RouteRemoteEventWithOptions(broker, nodeID, e, true)
}

// RouteRemoteEventWithOptions routes a remote node event onto Centrifuge channels.
// Chat-less events are allowlisted strictly to Works events and delivered only on
// `node:<id>:works` so `AccessChat` subscribers on `:overview` never receive
// Works or admin-only events.
func RouteRemoteEventWithOptions(broker *Broker, nodeID string, e model.Event, retainHistory bool) {
	if broker == nil || nodeID == "" {
		return
	}
	pub := broker.Publish
	if !retainHistory {
		pub = broker.PublishNoHistory
	}
	e.NodeID = nodeID
	if e.Type == "run-progress" {
		if e.ChatID != "" {
			_, _ = broker.PublishNoHistory(NodeLiveChannel(nodeID, e.ChatID), e)
		}
		return
	}
	if e.Type == "reset" {
		_, _ = pub(NodeOverviewChannel(nodeID), e)
		_, _ = pub(NodeWorksChannel(nodeID), e)
		return
	}
	if e.ChatID != "" {
		_, _ = pub(NodeChatChannel(nodeID, e.ChatID), e)
		_, _ = pub(NodeOverviewChannel(nodeID), overviewSignal(e))
		if worksEventSet[e.Type] {
			_, _ = pub(NodeWorksChannel(nodeID), e)
		}
		return
	}
	if worksEventSet[e.Type] {
		_, _ = pub(NodeWorksChannel(nodeID), e)
	}
}
