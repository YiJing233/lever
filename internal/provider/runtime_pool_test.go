package provider

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"lever/internal/model"
)

type stubPoolSink struct {
	mu      sync.Mutex
	runtime model.SessionRuntime
	asked   chan struct{}
	release chan struct{}
}

func (s *stubPoolSink) Bind(string) error     { return nil }
func (s *stubPoolSink) BindTurn(string) error { return nil }
func (s *stubPoolSink) UpdateRuntime(fn func(*model.SessionRuntime)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.runtime)
	return nil
}
func (s *stubPoolSink) Usage([]model.UsageWindow) error                             { return nil }
func (s *stubPoolSink) Title(string) error                                          { return nil }
func (s *stubPoolSink) Item(model.Item) error                                       { return nil }
func (s *stubPoolSink) TurnDiff(string) error                                       { return nil }
func (s *stubPoolSink) EnablePermissionChanges(func(context.Context, string) error) {}
func (s *stubPoolSink) SetSteerState(SteerState) error                              { return nil }
func (s *stubPoolSink) SetIdleExempt(bool)                                          {}
func (s *stubPoolSink) NextSteer() (*Input, error)                                  { return nil, nil }
func (s *stubPoolSink) Steered(string, error) error                                 { return nil }
func (s *stubPoolSink) Ask(context.Context, model.Request) (model.Answer, error) {
	if s.asked != nil {
		select {
		case s.asked <- struct{}{}:
		default:
		}
	}
	if s.release != nil {
		<-s.release
	}
	return model.Answer{Allow: true, OptionID: "allow"}, nil
}

func TestFinishClaudePreservesCacheExpiry(t *testing.T) {
	live := startSleepingProcess(t)
	r := &claudeResident{p: live}
	sink := &stubPoolSink{
		runtime: model.SessionRuntime{
			Context: &model.ContextUsage{
				Used:                  120000,
				Window:                200000,
				PromptCacheExpiresAt:  1893456000000,
				PromptCacheTTLSeconds: 3600,
				CacheRunID:            "run-cache-owner",
			},
		},
	}
	resp, err := json.Marshal(object{
		"type": "control_response",
		"response": object{
			"request_id": "lever-context-1",
			"subtype":    "success",
			"response": object{
				"totalTokens":          150000,
				"maxTokens":            200000,
				"autoCompactThreshold": 180000,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	live.Frames <- json.RawMessage(resp)
	reusable, err := finishClaude(t.Context(), r, sink, false, true, 0)
	if err != nil || !reusable {
		t.Fatalf("finishClaude failed: reusable=%v err=%v", reusable, err)
	}
	got := sink.runtime.Context
	if got == nil || got.Used != 150000 || got.Window != 200000 || got.AutoCompactThreshold != 180000 {
		t.Fatalf("unexpected refreshed context: %+v", got)
	}
	if got.PromptCacheExpiresAt != 1893456000000 || got.PromptCacheTTLSeconds != 3600 || got.CacheRunID != "run-cache-owner" {
		t.Fatalf("finishClaude wiped prompt cache metadata: %+v", got)
	}
}

func TestACPSinkSnapshotSafeWhenParkingConcurrently(t *testing.T) {
	for _, method := range []string{"session/request_permission", acp.ClientMethodElicitationCreate} {
		t.Run(method, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			sink := &stubPoolSink{asked: make(chan struct{}, 1), release: make(chan struct{})}
			c := &acpRuntime{
				ctx:     ctx,
				cancel:  cancel,
				sink:    sink,
				active:  true,
				session: "sess-1",
				items:   map[string]model.Item{},
				tools:   map[string]*acpToolState{},
			}
			var raw json.RawMessage
			var err error
			if method == "session/request_permission" {
				raw, err = json.Marshal(acp.RequestPermissionRequest{
					SessionId: "sess-1",
					ToolCall:  acp.ToolCallUpdate{ToolCallId: "tc-1"},
					Options: []acp.PermissionOption{{
						OptionId: "allow",
						Name:     "Allow once",
						Kind:     acp.PermissionOptionKindAllowOnce,
					}},
				})
			} else {
				raw, err = json.Marshal(object{
					"sessionId":       "sess-1",
					"mode":            "form",
					"message":         "Confirm?",
					"requestedSchema": object{"type": "object", "properties": object{}},
				})
			}
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan *acp.RequestError, 1)
			go func() {
				_, handleErr := c.handle(ctx, method, raw)
				done <- handleErr
			}()
			select {
			case <-sink.asked:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for sink.Ask")
			}
			// Simulate resident park clearing c.sink while Ask is in flight.
			c.mu.Lock()
			c.active = false
			c.sink = nil
			c.mu.Unlock()
			close(sink.release)
			if err := <-done; err != nil {
				t.Fatalf("unexpected handle error: %v", err)
			}
		})
	}
}
