package realtime

import (
	"context"
	"strings"

	"lever/internal/model"
	"lever/internal/store"
)

var worksEventSet = func() map[string]bool {
	out := map[string]bool{}
	for _, name := range strings.Split(store.WorksEventTypes, ",") {
		out[strings.Trim(name, "'")] = true
	}
	return out
}()

// BridgeOptions customizes how store events are projected onto Centrifuge channels.
type BridgeOptions struct {
	// NodeID selects channel naming: empty uses `local:*`, non-empty uses `node:<id>:*`.
	NodeID string
	// Visible optionally filters events (e.g. for remote peer scope enforcement).
	Visible func(*model.Event) (bool, error)
	// Project optionally mutates/sanitizes an event before publication.
	Project func(*model.Event)
}

// BridgeStore streams committed SQLite events (in strict sequence order) and
// 60ms coalesced latest-wins LiveText frames into broker until ctx is cancelled.
func BridgeStore(ctx context.Context, st *store.Store, broker *Broker, opts BridgeOptions) {
	if st == nil || broker == nil {
		return
	}
	cursor, err := st.LatestEventSequence(ctx)
	if err != nil {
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

	// Publish 60ms coalesced latest-wins streaming frames to ephemeral `:live:` channels.
	stopLive := st.LiveText.RegisterHook(func(e model.Event) {
		if ctx.Err() != nil || e.ChatID == "" || e.Progress == nil {
			return
		}
		if opts.NodeID != "" {
			e.NodeID = opts.NodeID
		}
		e.Epoch = st.Epoch()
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
	})
	defer stopLive()

	watch, unsubscribe := st.Subscribe()
	defer unsubscribe()

	publishEvent := func(e model.Event) {
		if opts.NodeID != "" {
			e.NodeID = opts.NodeID
		}
		if opts.Project != nil {
			opts.Project(&e)
		}
		if e.ChatID != "" {
			_, _ = broker.Publish(chatCh(e.ChatID), e)
			// Also publish a lightweight signal on overview so conversation lists,
			// unread badges, and active run indicators update without subscribing
			// to every chat channel.
			sig := model.Event{
				Type:         e.Type,
				Sequence:     e.Sequence,
				Epoch:        e.Epoch,
				NodeID:       e.NodeID,
				ChatID:       e.ChatID,
				SessionID:    e.SessionID,
				RunID:           e.RunID,
				RequestID:       e.RequestID,
				ReadSequence:    e.ReadSequence,
				ClearedSequence: e.ClearedSequence,
				Conversation:    e.Conversation,
				TaskNoteID:      e.TaskNoteID,
			}
			_, _ = broker.Publish(overviewCh, sig)
		} else {
			_, _ = broker.Publish(overviewCh, e)
		}
		if worksEventSet[e.Type] {
			_, _ = broker.Publish(worksCh, e)
		}
	}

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
		cursor = page.Cursor
		if page.Reset {
			resetEv := model.Event{Type: "reset", Sequence: cursor, Epoch: st.Epoch(), NodeID: opts.NodeID}
			_, _ = broker.Publish(overviewCh, resetEv)
			_, _ = broker.Publish(worksCh, resetEv)
		}
		visible := make([]model.Event, 0, len(page.Events))
		for _, e := range page.Events {
			if opts.Visible != nil {
				ok, err := opts.Visible(&e)
				if err != nil || !ok {
					continue
				}
			}
			visible = append(visible, e)
		}
		if len(visible) > 0 {
			if err := st.HydrateEvents(ctx, visible, true); err == nil {
				for _, e := range visible {
					if e.Run != nil {
						st.LiveText.Overlay(e.Run)
					}
					publishEvent(e)
				}
			}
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

// RouteRemoteEvent routes an already-hydrated remote node event (for example,
// read over a Host↔Hub tunnel) onto Hub's Centrifuge channels for nodeID.
func RouteRemoteEvent(broker *Broker, nodeID string, e model.Event) {
	if broker == nil || nodeID == "" {
		return
	}
	e.NodeID = nodeID
	if e.Type == "run-progress" {
		if e.ChatID != "" {
			_, _ = broker.Publish(NodeLiveChannel(nodeID, e.ChatID), e)
		}
		return
	}
	if e.Type == "reset" {
		_, _ = broker.Publish(NodeOverviewChannel(nodeID), e)
		_, _ = broker.Publish(NodeWorksChannel(nodeID), e)
		return
	}
	if e.ChatID != "" {
		_, _ = broker.Publish(NodeChatChannel(nodeID, e.ChatID), e)
		sig := model.Event{
			Type:         e.Type,
			Sequence:     e.Sequence,
			Epoch:        e.Epoch,
			NodeID:       nodeID,
			ChatID:       e.ChatID,
			SessionID:    e.SessionID,
			RunID:           e.RunID,
			RequestID:       e.RequestID,
			ReadSequence:    e.ReadSequence,
			ClearedSequence: e.ClearedSequence,
			Conversation:    e.Conversation,
			TaskNoteID:      e.TaskNoteID,
		}
		_, _ = broker.Publish(NodeOverviewChannel(nodeID), sig)
	} else {
		_, _ = broker.Publish(NodeOverviewChannel(nodeID), e)
	}
	if worksEventSet[e.Type] {
		_, _ = broker.Publish(NodeWorksChannel(nodeID), e)
	}
}
