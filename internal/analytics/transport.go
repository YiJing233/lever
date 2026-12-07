package analytics

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"time"
)

const (
	runtimeOS   = runtime.GOOS
	runtimeArch = runtime.GOARCH
	sendTimeout = 5 * time.Second
)

// send posts directly to PostHog's public capture API so our single bounded
// queue owns opt-out cancellation without a second SDK buffer.
// https://posthog.com/docs/api/capture
func (s *Service) send(item queuedEvent) {
	s.mu.Lock()
	if !s.collectingLocked() || item.generation != s.generation {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(s.sendContext, sendTimeout)
	s.mu.Unlock()
	defer cancel()

	data, err := json.Marshal(item.event)
	if err != nil {
		slog.Error("analytics_encode_failed", "event", item.event.Event)
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(data))
	if err != nil {
		slog.Warn("analytics_request_failed", "event", item.event.Event)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Lever/"+s.version)

	resp, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("analytics_delivery_failed", "event", item.event.Event)
		}
		return
	}
	defer resp.Body.Close()

	var receipt struct {
		Status       json.RawMessage `json:"status"`
		QuotaLimited []string        `json:"quota_limited"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&receipt)
	accepted := string(receipt.Status) == `1` || string(receipt.Status) == `"Ok"`
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || decodeErr != nil || !accepted || len(receipt.QuotaLimited) != 0 {
		slog.Warn("analytics_delivery_rejected", "event", item.event.Event, "status", resp.StatusCode)
	}
}
