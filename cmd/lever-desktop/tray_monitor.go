package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"lever/internal/model"
)

type trayNotice struct {
	ID        string
	Kind      string // "approval" | "input" | "completed" | "failed" | "unknown"
	AgentName string
	Target    NotificationTarget
}

type trayMonitor struct {
	origin string
	token  string
	client *http.Client

	onSummary func(TrayStatusSummary)
	onNotice  func(trayNotice)

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu          sync.Mutex
	mode        string
	summary     TrayStatusSummary
	hasEmitted  bool
	refreshTrig chan struct{}

	agents        map[string]string
	conversations map[string]model.Conversation
	runs          map[string]model.Run
	requests      map[string]model.Request
	delegationVis string
	seeded        bool
	seenNotices   map[string]struct{}
}

func newTrayMonitor(origin, pairURL, initialMode string, onSummary func(TrayStatusSummary), onNotice func(trayNotice)) *trayMonitor {
	return &trayMonitor{
		origin:        strings.TrimRight(origin, "/"),
		token:         trayPairToken(pairURL),
		client:        &http.Client{Timeout: 15 * time.Second},
		onSummary:     onSummary,
		onNotice:      onNotice,
		mode:          initialMode,
		summary:       defaultTraySummary(),
		refreshTrig:   make(chan struct{}, 1),
		agents:        make(map[string]string),
		conversations: make(map[string]model.Conversation),
		runs:          make(map[string]model.Run),
		requests:      make(map[string]model.Request),
		seenNotices:   make(map[string]struct{}),
	}
}

func (m *trayMonitor) start() {
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.wg.Add(2)
	go func() {
		defer m.wg.Done()
		m.runEventLoop()
	}()
	go func() {
		defer m.wg.Done()
		m.runMetricsLoop()
	}()
}

func (m *trayMonitor) stop() {
	if m.cancel != nil {
		m.cancel()
	}
	m.wg.Wait()
}

func (m *trayMonitor) setMode(mode string) {
	m.mu.Lock()
	changed := m.mode != mode
	m.mode = mode
	m.mu.Unlock()
	if changed && (mode == trayStatusTextQuota || mode == trayStatusTextToday) {
		m.triggerMetricsRefresh()
	}
}

func (m *trayMonitor) triggerMetricsRefresh() {
	select {
	case m.refreshTrig <- struct{}{}:
	default:
	}
}

func (m *trayMonitor) authedRequest(ctx context.Context, path string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.origin+path, nil)
	if err != nil {
		return nil, err
	}
	if m.token != "" {
		req.Header.Set("Authorization", "Bearer "+m.token)
	}
	return req, nil
}

func (m *trayMonitor) fetchJSON(ctx context.Context, path string, dst any) error {
	req, err := m.authedRequest(ctx, path)
	if err != nil {
		return err
	}
	res, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: status %d", path, res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(dst)
}

func (m *trayMonitor) runEventLoop() {
	backoff := time.Second
	for {
		if m.ctx.Err() != nil {
			return
		}
		cursor, err := m.syncOverview()
		if err != nil {
			if !sleepContext(m.ctx, backoff) {
				return
			}
			backoff = min(backoff*2, 15*time.Second)
			continue
		}
		backoff = time.Second
		if err := m.streamEvents(cursor); err != nil && m.ctx.Err() == nil {
			if !sleepContext(m.ctx, backoff) {
				return
			}
			backoff = min(backoff*2, 15*time.Second)
		}
	}
}

func (m *trayMonitor) syncOverview() (int64, error) {
	var ov model.Overview
	if err := m.fetchJSON(m.ctx, "/api/overview?scope=local&toolOutput=lazy", &ov); err != nil {
		return 0, err
	}
	m.applyOverview(ov)
	return ov.Cursor, nil
}

func (m *trayMonitor) applyOverview(ov model.Overview) {
	m.mu.Lock()
	clear(m.agents)
	for _, a := range ov.Agents {
		m.agents[a.ID] = a.Name
	}
	clear(m.conversations)
	for _, c := range ov.Conversations {
		m.conversations[c.ID] = c
	}
	clear(m.runs)
	for _, r := range ov.Runs {
		m.runs[r.ID] = r
	}
	clear(m.requests)
	for _, req := range ov.Requests {
		if req.Status == "pending" {
			m.requests[req.ID] = req
		}
	}
	m.delegationVis = string(ov.DelegationSettings.Visibility)
	if !m.seeded {
		// Seed existing requests/runs so startup doesn't re-notify historical activity.
		for _, req := range ov.Requests {
			if req.Status == "pending" {
				m.seenNotices[req.ID] = struct{}{}
			}
		}
		for _, r := range ov.Runs {
			if r.Status == "completed" || r.Status == "failed" {
				m.seenNotices[r.ID] = struct{}{}
			} else if r.Status == "unknown" {
				m.seenNotices[r.ID+":unknown"] = struct{}{}
			}
		}
		m.seeded = true
	}
	summary, changed := m.recomputeCountsLocked()
	m.mu.Unlock()
	if changed && m.onSummary != nil {
		m.onSummary(summary)
	}
}

func (m *trayMonitor) streamEvents(after int64) error {
	streamClient := &http.Client{} // no overall timeout for SSE
	path := fmt.Sprintf("/api/events?scope=local&toolOutput=lazy&live=0&after=%d", after)
	req, err := m.authedRequest(m.ctx, path)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	res, err := streamClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("SSE status %d", res.StatusCode)
	}

	reader := bufio.NewReaderSize(res.Body, 64*1024)
	var eventName string
	var dataLines []string

	// Coalesce bursty events into a single summary emission (150ms debounce).
	var (
		debounceMu    sync.Mutex
		debounceTimer *time.Timer
		pendingEmit   *TrayStatusSummary
	)
	flushDebounced := func() {
		debounceMu.Lock()
		s := pendingEmit
		pendingEmit = nil
		debounceMu.Unlock()
		if s != nil && m.onSummary != nil {
			m.onSummary(*s)
		}
	}
	defer func() {
		debounceMu.Lock()
		if debounceTimer != nil {
			debounceTimer.Stop()
		}
		debounceMu.Unlock()
	}()
	scheduleEmit := func(s TrayStatusSummary) {
		debounceMu.Lock()
		cp := s
		pendingEmit = &cp
		if debounceTimer == nil {
			debounceTimer = time.AfterFunc(150*time.Millisecond, flushDebounced)
		} else {
			debounceTimer.Reset(150 * time.Millisecond)
		}
		debounceMu.Unlock()
	}

	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			flushDebounced()
			return err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if len(dataLines) > 0 {
				payload := strings.Join(dataLines, "\n")
				evType := eventName
				eventName = ""
				dataLines = dataLines[:0]
				if evType == "run-progress" {
					continue
				}
				if evType == "reset" {
					flushDebounced()
					return nil // reconnect and re-sync overview
				}
				var ev model.Event
				if json.Unmarshal([]byte(payload), &ev) == nil {
					if summary, changed, notice := m.applyEvent(ev); changed || notice != nil {
						if changed {
							scheduleEmit(summary)
						}
						if notice != nil && m.onNotice != nil {
							m.onNotice(*notice)
						}
					}
				}
			} else {
				eventName = ""
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if v, ok := strings.CutPrefix(line, "event:"); ok {
			eventName = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(line, "data:"); ok {
			dataLines = append(dataLines, strings.TrimSpace(v))
		}
	}
}

func (m *trayMonitor) applyEvent(ev model.Event) (TrayStatusSummary, bool, *trayNotice) {
	if ev.Type == "progress" || ev.Type == "run-progress" {
		return TrayStatusSummary{}, false, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if ev.Conversation != nil && ev.Conversation.ID != "" {
		m.conversations[ev.Conversation.ID] = *ev.Conversation
	}
	if ev.ReadSequence > 0 && ev.SessionID != "" {
		if conv, ok := m.conversations[ev.SessionID]; ok && ev.ReadSequence > conv.ReadSequence {
			conv.ReadSequence = ev.ReadSequence
			m.conversations[ev.SessionID] = conv
		}
	}
	if ev.Run != nil && ev.Run.ID != "" {
		m.runs[ev.Run.ID] = *ev.Run
		if ev.Run.Status == "completed" || ev.Run.Status == "failed" {
			// Refresh today/quota counters lazily when a run finishes if displayed.
			if m.mode == trayStatusTextQuota || m.mode == trayStatusTextToday {
				m.triggerMetricsRefresh()
			}
		}
	}
	if ev.Request != nil && ev.Request.ID != "" {
		if ev.Request.Status == "pending" {
			m.requests[ev.Request.ID] = *ev.Request
		} else {
			delete(m.requests, ev.Request.ID)
		}
	}

	notice := m.extractNoticeLocked(ev)
	summary, changed := m.recomputeCountsLocked()
	return summary, changed, notice
}

func (m *trayMonitor) extractNoticeLocked(ev model.Event) *trayNotice {
	conv := ev.Conversation
	if conv == nil {
		if ev.SessionID != "" {
			if existing, ok := m.conversations[ev.SessionID]; ok {
				conv = &existing
			}
		}
	}
	if conv == nil {
		return nil
	}
	var id, runID, kind string
	switch {
	case ev.Type == "request" && ev.Request != nil && ev.Request.Status == "pending":
		id = ev.Request.ID
		runID = ev.Request.RunID
		if ev.Request.Kind == "approval" {
			kind = "approval"
		} else {
			kind = "input"
		}
	case ev.Type == "run" && ev.Run != nil && !ev.Run.Superseded:
		r := ev.Run
		switch {
		case !r.Quiet && r.Status == "completed":
			id, runID, kind = r.ID, r.ID, "completed"
		case !r.QuietFailure && r.Status == "failed":
			id, runID, kind = r.ID, r.ID, "failed"
		case r.Quiet && r.Status == "unknown":
			id, runID, kind = r.ID+":unknown", r.ID, "unknown"
		default:
			return nil
		}
	default:
		return nil
	}
	if id == "" {
		return nil
	}
	if _, seen := m.seenNotices[id]; seen {
		return nil
	}
	if len(m.seenNotices) > 2000 {
		clear(m.seenNotices)
	}
	m.seenNotices[id] = struct{}{}

	topicID := ""
	if conv.Kind == "topic" {
		topicID = conv.ID
	}
	return &trayNotice{
		ID:        id,
		Kind:      kind,
		AgentName: m.agents[conv.AgentID],
		Target: NotificationTarget{
			Kind:    "chat",
			ChatID:  conv.ChatID,
			TopicID: topicID,
			RunID:   runID,
		},
	}
}

func isActiveTrayRunStatus(status string) bool {
	switch status {
	case "starting", "running", "waiting_user", "cancelling", "unknown":
		return true
	default:
		return false
	}
}

func (m *trayMonitor) recomputeCountsLocked() (TrayStatusSummary, bool) {
	pending := 0
	for _, req := range m.requests {
		if req.Status == "pending" {
			pending++
		}
	}
	showDelegations := m.delegationVis == "running"
	runningSessions := make(map[string]struct{})
	for _, run := range m.runs {
		if !isActiveTrayRunStatus(run.Status) {
			continue
		}
		if run.Quiet && run.Status != "waiting_user" && run.Status != "unknown" {
			if !(showDelegations && run.LocalDelegation) {
				continue
			}
		}
		key := run.SessionID
		if key == "" {
			key = run.ID
		}
		runningSessions[key] = struct{}{}
	}
	unread := 0
	for _, conv := range m.conversations {
		if !conv.BackgroundOnly && conv.UnreadSequence > conv.ReadSequence {
			unread++
		}
	}

	next := m.summary
	next.PendingCount = pending
	next.RunningCount = len(runningSessions)
	next.UnreadCount = unread
	changed := !m.hasEmitted || next != m.summary
	m.summary = next
	m.hasEmitted = true
	return next, changed
}

func (m *trayMonitor) runMetricsLoop() {
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()

	for {
		m.mu.Lock()
		mode := m.mode
		m.mu.Unlock()

		if mode == trayStatusTextQuota {
			m.refreshQuota()
		} else if mode == trayStatusTextToday {
			m.refreshTodayStats()
		}

		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
		case <-m.refreshTrig:
		}
	}
}

func (m *trayMonitor) refreshQuota() {
	var providers []model.ProviderInfo
	if err := m.fetchJSON(m.ctx, "/api/providers", &providers); err != nil {
		return
	}
	lowest := -1
	now := time.Now()
	seen := make(map[string]struct{})
	for _, p := range providers {
		if !p.Available || !p.Installed || !p.ReportsUsage {
			continue
		}
		profileKey := p.Type + "|" + p.Path + "|" + p.ConfigPath
		if _, ok := seen[profileKey]; ok {
			continue
		}
		seen[profileKey] = struct{}{}
		var usage model.ProviderUsage
		path := "/api/providers/" + url.PathEscape(p.ID) + "/usage"
		if err := m.fetchJSON(m.ctx, path, &usage); err != nil {
			continue
		}
		for _, w := range usage.Windows {
			if w.ResetsAt != "" {
				if ts, err := time.Parse(time.RFC3339, w.ResetsAt); err == nil && !ts.After(now) {
					continue
				}
			}
			rem := int(math.Round(100 - w.UsedPercent))
			rem = max(0, min(100, rem))
			if lowest < 0 || rem < lowest {
				lowest = rem
			}
		}
	}
	m.mu.Lock()
	changed := m.summary.LowestQuotaPercent != lowest
	m.summary.LowestQuotaPercent = lowest
	summary := m.summary
	m.mu.Unlock()
	if changed && m.onSummary != nil {
		m.onSummary(summary)
	}
}

func (m *trayMonitor) refreshTodayStats() {
	tz := localTimeZoneName()
	path := "/api/stats/local/summary"
	if tz != "" {
		path += "?tz=" + url.QueryEscape(tz)
	}
	var summary model.LocalStatsQuickSummary
	if err := m.fetchJSON(m.ctx, path, &summary); err != nil {
		return
	}
	m.mu.Lock()
	changed := m.summary.TodayCostUSD != summary.Today.CostUsd || m.summary.TodayTokens != summary.Today.Tokens
	m.summary.TodayCostUSD = summary.Today.CostUsd
	m.summary.TodayTokens = summary.Today.Tokens
	out := m.summary
	m.mu.Unlock()
	if changed && m.onSummary != nil {
		m.onSummary(out)
	}
}

func localTimeZoneName() string {
	loc := time.Now().Location().String()
	if loc != "" && loc != "Local" {
		return loc
	}
	return ""
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
