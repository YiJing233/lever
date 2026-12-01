package store

import (
	"strings"
	"sync"

	"lever/internal/model"
)

type LiveText struct {
	mu       sync.Mutex
	byRun    map[string]map[string]liveItem
	watchers map[chan model.Event]string
}

type liveItem struct {
	seq  int64
	text model.TextProgress
}

func (live *LiveText) Checkpoint(runID string, item model.Item, seq int64) {
	live.mu.Lock()
	defer live.mu.Unlock()
	if !item.StreamsText() || seq == 0 {
		delete(live.byRun[runID], item.ID)
		return
	}
	if live.byRun == nil {
		live.byRun = make(map[string]map[string]liveItem)
	}
	if live.byRun[runID] == nil {
		live.byRun[runID] = make(map[string]liveItem)
	}
	live.byRun[runID][item.ID] = liveItem{seq: seq, text: model.TextProgress{ID: item.ID, Kind: item.Kind, Base: item.Text}}
}

func (live *LiveText) Publish(run model.Run, id string, seq int64, suffix string) {
	live.mu.Lock()
	defer live.mu.Unlock()
	item, ok := live.byRun[run.ID][id]
	if !ok || item.seq != seq || len(suffix) <= len(item.text.Append) || !strings.HasPrefix(suffix, item.text.Append) {
		return
	}
	item.text.Append = suffix
	live.byRun[run.ID][id] = item
	event := model.Event{Type: "run-progress", ChatID: run.ChatID, SessionID: run.SessionID, RunID: run.ID, Progress: &item.text}
	for ch, chat := range live.watchers {
		if chat == "" || chat == run.ChatID {
			select {
			case ch <- event:
			default:
			}
		}
	}
}

func (live *LiveText) Forget(runID string) {
	live.mu.Lock()
	defer live.mu.Unlock()
	delete(live.byRun, runID)
}

func (live *LiveText) Latest(event *model.Event) bool {
	live.mu.Lock()
	defer live.mu.Unlock()
	item, ok := live.byRun[event.RunID][event.Progress.ID]
	if !ok || item.text.Append == "" {
		return false
	}
	event.Progress = &item.text
	return true
}

func (live *LiveText) Overlay(run *model.Run) {
	if run.Status != "running" {
		return
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	items := live.byRun[run.ID]
	if len(items) == 0 {
		return
	}
	for index, item := range run.Items {
		if p, ok := items[item.ID]; ok && p.text.Extends(item) {
			run.Items[index].Text = p.text.Base + p.text.Append
		}
	}
}

func (live *LiveText) overlayRuns(runs []model.Run) {
	for index := range runs {
		live.Overlay(&runs[index])
	}
}

func (live *LiveText) Subscribe(chat string) (<-chan model.Event, func()) {
	live.mu.Lock()
	defer live.mu.Unlock()
	if live.watchers == nil {
		live.watchers = make(map[chan model.Event]string)
	}
	ch := make(chan model.Event, 1)
	live.watchers[ch] = chat
	return ch, func() { live.mu.Lock(); delete(live.watchers, ch); live.mu.Unlock() }
}
