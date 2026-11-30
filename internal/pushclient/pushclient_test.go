package pushclient

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sideshow/apns2"
)

func TestSendActivityPayloads(t *testing.T) {
	var posted []byte
	var headers http.Header
	apns := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers = r.Header.Clone()
		posted, _ = io.ReadAll(r.Body)
	}))
	defer apns.Close()

	p := &Providers{
		Topic: "app.lever.mobile",
		Apple: &apns2.Client{Host: apns.URL, HTTPClient: apns.Client()},
	}
	tok := strings.Repeat("ab", 32)
	now := time.Now().Unix()

	// 1. Start carries stale-date, attributes.space, and alert.
	err := p.SendActivity(t.Context(), tok, ActivityDelivery{
		Event:     EventStart,
		State:     ActivityState{Phase: "running", RunningCount: 1, StartedAt: now - 5},
		Timestamp: now,
		Space:     "direct:host-1",
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if headers.Get("apns-push-type") != "liveactivity" || headers.Get("apns-topic") != "app.lever.mobile.push-type.liveactivity" {
		t.Fatalf("unexpected headers: %v", headers)
	}
	var startDoc struct {
		Aps struct {
			Event          string         `json:"event"`
			Timestamp      int64          `json:"timestamp"`
			StaleDate      int64          `json:"stale-date"`
			AttributesType string         `json:"attributes-type"`
			Attributes     map[string]any `json:"attributes"`
			Alert          map[string]any `json:"alert"`
		} `json:"aps"`
	}
	if err := json.Unmarshal(posted, &startDoc); err != nil {
		t.Fatalf("unmarshal start: %v", err)
	}
	if startDoc.Aps.Event != "start" || startDoc.Aps.StaleDate <= now+3600 {
		t.Fatalf("unexpected start aps: %+v", startDoc.Aps)
	}
	if startDoc.Aps.Attributes["space"] != "direct:host-1" || startDoc.Aps.AttributesType != "LeverActivityAttributes" {
		t.Fatalf("unexpected start attributes: %+v", startDoc.Aps)
	}

	// 2. Two-phase completion update with alert carries stale-date + alert + sound.
	err = p.SendActivity(t.Context(), tok, ActivityDelivery{
		Event:     EventUpdate,
		State:     ActivityState{Phase: "completed", CompletedCount: 2},
		Timestamp: now + 1,
		Alert:     true,
	})
	if err != nil {
		t.Fatalf("completion update: %v", err)
	}
	var updDoc struct {
		Aps struct {
			Event     string         `json:"event"`
			Timestamp int64          `json:"timestamp"`
			StaleDate int64          `json:"stale-date"`
			Alert     map[string]any `json:"alert"`
		} `json:"aps"`
	}
	if err := json.Unmarshal(posted, &updDoc); err != nil {
		t.Fatalf("unmarshal update: %v", err)
	}
	if updDoc.Aps.Event != "update" || updDoc.Aps.Timestamp != now+1 || updDoc.Aps.StaleDate <= now+120 {
		t.Fatalf("unexpected update aps: %+v", updDoc.Aps)
	}
	if updDoc.Aps.Alert["body"] != "2 个任务已完成" || updDoc.Aps.Alert["sound"] != "default" {
		t.Fatalf("unexpected completion alert: %+v", updDoc.Aps.Alert)
	}

	// 3. Silent end carries dismissal-date and no alert.
	err = p.SendActivity(t.Context(), tok, ActivityDelivery{
		Event:         EventEnd,
		State:         ActivityState{Phase: "completed", CompletedCount: 2},
		Timestamp:     now + 90,
		DismissalDate: now + 90,
	})
	if err != nil {
		t.Fatalf("end: %v", err)
	}
	var endDoc struct {
		Aps struct {
			Event         string         `json:"event"`
			DismissalDate int64          `json:"dismissal-date"`
			Alert         map[string]any `json:"alert"`
		} `json:"aps"`
	}
	if err := json.Unmarshal(posted, &endDoc); err != nil {
		t.Fatalf("unmarshal end: %v", err)
	}
	if endDoc.Aps.Event != "end" || endDoc.Aps.DismissalDate != now+90 || endDoc.Aps.Alert != nil {
		t.Fatalf("unexpected end aps: %+v", endDoc.Aps)
	}
}

func TestValidActivitySpace(t *testing.T) {
	for _, good := range []string{"", "hub", "direct:abc-123_XYZ"} {
		if !ValidActivitySpace(good) {
			t.Errorf("expected %q to be valid", good)
		}
	}
	for _, bad := range []string{"secret chat title", "direct:", "direct:bad/slash", "direct:has space", "other:123"} {
		if ValidActivitySpace(bad) {
			t.Errorf("expected %q to be invalid", bad)
		}
	}
}
