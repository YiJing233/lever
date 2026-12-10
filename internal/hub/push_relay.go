package hub

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"lever/internal/pushclient"
)

// Only a publisher that explicitly supplies a relay credential serves this
// route. A tenant cannot select a destination URL, title or notification body.
func (h *Hub) relayPush(w http.ResponseWriter, r *http.Request, _ principal) error {
	if h.push == nil || h.push.RelayKey == "" {
		return problem{404, "not found"}
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+h.push.RelayKey)) != 1 {
		return denied
	}
	r.Body = http.MaxBytesReader(w, r.Body, 12<<10)
	var d pushclient.RelayDelivery
	if err := read(r, &d); err != nil {
		return err
	}
	apnsEnv, ok := pushclient.NormalizeAPNsEnvironment(d.Environment)
	if !ok {
		return invalid("invalid APNs environment")
	}
	if d.Activity != nil {
		token, e := hex.DecodeString(d.Token)
		if e != nil || len(token) < 16 || len(token) > 256 || d.Platform != "ios" || !d.Activity.Valid() || !pushclient.ValidActivitySpace(d.Space) {
			return invalid("invalid live activity")
		}
		event := d.ActivityEvent
		if event == "" {
			switch {
			case d.ActivityStart:
				event = pushclient.EventStart
			case d.Activity.Ended():
				event = pushclient.EventEnd
			default:
				event = pushclient.EventUpdate
			}
		}
		if event != pushclient.EventStart && event != pushclient.EventUpdate && event != pushclient.EventEnd {
			return invalid("invalid live activity event")
		}
		if event == pushclient.EventStart && d.Activity.Ended() {
			return invalid("invalid live activity start")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		resolvedEnv, err := h.push.SendActivity(ctx, d.Token, pushclient.ActivityDelivery{
			Event:         event,
			State:         *d.Activity,
			Timestamp:     d.Timestamp,
			StaleDate:     d.StaleDate,
			DismissalDate: d.DismissalDate,
			Space:         d.Space,
			Environment:   apnsEnv,
			Locale:        d.Locale,
			Alert:         d.Alert,
		})
		if errors.Is(err, pushclient.ErrInvalidPushToken) {
			return problem{410, "activity expired"}
		}
		if err != nil {
			return problem{502, "platform delivery failed"}
		}
		if resolvedEnv != "" {
			w.Header().Set(pushclient.RelayAPNsEnvHeader, resolvedEnv)
		}
		return send(w, true)
	}
	if !h.push.Available(d.Platform) || len(d.Token) < 16 || len(d.Token) > 4096 || strings.ContainsAny(d.Token, " \t\r\n") || len(d.Notice.Payload) > 4096 || len(d.Notice.Tag) != 64 {
		return invalid("invalid notification")
	}
	if d.Platform == "ios" {
		if _, err := hex.DecodeString(d.Token); err != nil {
			return invalid("invalid APNs token")
		}
	}
	if _, err := hex.DecodeString(d.Notice.Tag); err != nil {
		return invalid("invalid notification tag")
	}
	raw, err := base64.RawURLEncoding.DecodeString(d.Notice.Payload)
	if err != nil || len(raw) < 28 {
		return invalid("invalid notification payload")
	}
	switch d.Notice.Kind {
	case "request", "failure", "result", "test":
	default:
		return invalid("invalid notification kind")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	resolvedEnv, err := h.push.SendNoticeWithLocale(ctx, d.Platform, d.Token, apnsEnv, d.Locale, d.Notice)
	if errors.Is(err, pushclient.ErrInvalidPushToken) {
		return problem{410, "device token expired"}
	}
	if err != nil {
		return problem{502, "platform delivery failed"}
	}
	if resolvedEnv != "" {
		w.Header().Set(pushclient.RelayAPNsEnvHeader, resolvedEnv)
	}
	return send(w, true)
}
