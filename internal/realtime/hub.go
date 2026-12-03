// Package realtime embeds a Centrifuge Pub/Sub broker for Lever Host and Hub.
//
// Channel topology:
//   - space:<spaceId>                 Space membership, online state, read/cleared, shared tasks
//   - node:<nodeId>:overview          Remote node overview / agents / chats / conversations / runs summary
//   - node:<nodeId>:chat:<chatId>     Persisted run/request/conversation events (history + recovery)
//   - node:<nodeId>:live:<chatId>     Ephemeral 60ms latest-wins streaming progress (no history)
//   - node:<nodeId>:works             Remote node Works / Automations events
//   - local:overview                  Local desktop Host overview events
//   - local:chat:<chatId>             Local desktop Host persisted chat events
//   - local:live:<chatId>             Local desktop Host ephemeral streaming progress
//   - local:works                     Local desktop Host Works / Automations events
package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/centrifugal/centrifuge"
)

const (
	DefaultHistorySize = 256
	DefaultHistoryTTL  = 5 * time.Minute
	DefaultMaxQueue    = 4 << 20 // 4 MiB slow-client protection cap
)

const (
	LocalOverviewChannel = "local:overview"
	LocalWorksChannel    = "local:works"
)

func SpaceChannel(spaceID string) string              { return "space:" + spaceID }
func NodeOverviewChannel(nodeID string) string        { return "node:" + nodeID + ":overview" }
func NodeChatChannel(nodeID, chatID string) string    { return "node:" + nodeID + ":chat:" + chatID }
func NodeLiveChannel(nodeID, chatID string) string    { return "node:" + nodeID + ":live:" + chatID }
func NodeWorksChannel(nodeID string) string           { return "node:" + nodeID + ":works" }
func LocalChatChannel(chatID string) string           { return "local:chat:" + chatID }
func LocalLiveChannel(chatID string) string           { return "local:live:" + chatID }
func IsEphemeralChannel(channel string) bool          { return strings.Contains(channel, ":live:") }

// SpaceEvent is published on space:<spaceId> whenever space-level state changes.
type SpaceEvent struct {
	Type     string `json:"type"`
	SpaceID  string `json:"spaceId"`
	DeviceID string `json:"deviceId,omitempty"`
	Online   *bool  `json:"online,omitempty"`
	TaskID   string `json:"taskId,omitempty"`
}

// Config configures an embedded Centrifuge Broker.
type Config struct {
	HistorySize       int
	HistoryTTL        time.Duration
	Authorize         func(ctx context.Context, userID, channel string) bool
	AuthenticateToken func(ctx context.Context, token string) (string, error)
	CheckOrigin       func(r *http.Request) bool
}

// Broker wraps an embedded Centrifuge Node with Lever's channel policy,
// recovery history, slow-client protection, and HTTP WebSocket entry point.
type Broker struct {
	node              *centrifuge.Node
	wsHandler         http.Handler
	historySize       int
	historyTTL        time.Duration
	authenticateToken func(ctx context.Context, token string) (string, error)
	closeOnce         sync.Once
}

// New creates and starts an embedded Centrifuge Broker.
func New(cfg Config) (*Broker, error) {
	histSize := cfg.HistorySize
	if histSize <= 0 {
		histSize = DefaultHistorySize
	}
	histTTL := cfg.HistoryTTL
	if histTTL <= 0 {
		histTTL = DefaultHistoryTTL
	}
	node, err := centrifuge.New(centrifuge.Config{
		ClientQueueMaxSize: DefaultMaxQueue,
	})
	if err != nil {
		return nil, err
	}

	b := &Broker{
		node:              node,
		historySize:       histSize,
		historyTTL:        histTTL,
		authenticateToken: cfg.AuthenticateToken,
	}

	node.OnConnecting(func(ctx context.Context, e centrifuge.ConnectEvent) (centrifuge.ConnectReply, error) {
		if cred, ok := centrifuge.GetCredentials(ctx); ok && cred != nil && cred.UserID != "" {
			return centrifuge.ConnectReply{Credentials: cred}, nil
		}
		if e.Token != "" && b.authenticateToken != nil {
			uid, err := b.authenticateToken(ctx, e.Token)
			if err != nil || uid == "" {
				return centrifuge.ConnectReply{}, centrifuge.DisconnectInvalidToken
			}
			return centrifuge.ConnectReply{
				Credentials: &centrifuge.Credentials{UserID: uid},
			}, nil
		}
		return centrifuge.ConnectReply{}, centrifuge.DisconnectInvalidToken
	})

	node.OnConnect(func(client *centrifuge.Client) {
		client.OnSubscribe(func(e centrifuge.SubscribeEvent, cb centrifuge.SubscribeCallback) {
			if cfg.Authorize != nil && !cfg.Authorize(client.Context(), client.UserID(), e.Channel) {
				cb(centrifuge.SubscribeReply{}, centrifuge.ErrorPermissionDenied)
				return
			}
			ephemeral := IsEphemeralChannel(e.Channel)
			cb(centrifuge.SubscribeReply{
				Options: centrifuge.SubscribeOptions{
					EnableRecovery:    !ephemeral,
					EnablePositioning: !ephemeral,
				},
			}, nil)
		})
	})

	if err := node.Run(); err != nil {
		return nil, err
	}

	checkOrigin := cfg.CheckOrigin
	if checkOrigin == nil {
		checkOrigin = func(r *http.Request) bool {
			origin := r.Header.Get("Origin")
			if origin == "" {
				return true
			}
			// Match Host or loopback origins by default; callers can tighten.
			return strings.Contains(origin, r.Host)
		}
	}
	b.wsHandler = centrifuge.NewWebsocketHandler(node, centrifuge.WebsocketConfig{
		CheckOrigin:        checkOrigin,
		WriteTimeout:       5 * time.Second,
		UseWriteBufferPool: true,
		MessageSizeLimit:   256 << 10,
	})
	return b, nil
}

// ServeClient hands an HTTP upgrade off to Centrifuge's WebSocket handler.
// When userID is non-empty, credentials are attached from HTTP auth (cookies /
// bearer). When userID is empty, AuthenticateToken must succeed in OnConnecting.
func (b *Broker) ServeClient(w http.ResponseWriter, r *http.Request, userID string) {
	if b == nil || b.wsHandler == nil {
		http.Error(w, "realtime broker unavailable", http.StatusServiceUnavailable)
		return
	}
	if userID == "" {
		if b.authenticateToken == nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		b.wsHandler.ServeHTTP(w, r)
		return
	}
	ctx := centrifuge.SetCredentials(r.Context(), &centrifuge.Credentials{UserID: userID})
	b.wsHandler.ServeHTTP(w, r.WithContext(ctx))
}

// Publish marshals v as JSON and publishes it to channel.
// Persisted channels retain a bounded recovery ring; ephemeral `:live:` channels
// skip history so rapid streaming updates never bloat recovery storage.
func (b *Broker) Publish(channel string, v any) (centrifuge.PublishResult, error) {
	if b == nil || b.node == nil {
		return centrifuge.PublishResult{}, errors.New("broker closed")
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return centrifuge.PublishResult{}, err
	}
	return b.PublishRaw(channel, raw)
}

// PublishRaw publishes a pre-encoded JSON payload to channel.
func (b *Broker) PublishRaw(channel string, data []byte) (centrifuge.PublishResult, error) {
	if b == nil || b.node == nil {
		return centrifuge.PublishResult{}, errors.New("broker closed")
	}
	if IsEphemeralChannel(channel) {
		return b.node.Publish(channel, data)
	}
	return b.node.Publish(channel, data, centrifuge.WithHistory(b.historySize, b.historyTTL))
}

// DisconnectUser forcefully terminates all active connections authenticated as
// userID (for example, when a paired LAN controller is untrusted/revoked).
func (b *Broker) DisconnectUser(userID string) error {
	if b == nil || b.node == nil || userID == "" {
		return nil
	}
	return b.node.Disconnect(userID)
}

// Close gracefully shuts down the embedded Centrifuge node.
func (b *Broker) Close(ctx context.Context) error {
	if b == nil || b.node == nil {
		return nil
	}
	var err error
	b.closeOnce.Do(func() {
		err = b.node.Shutdown(ctx)
	})
	return err
}
