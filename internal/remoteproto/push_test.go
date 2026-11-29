package remoteproto

import (
	"encoding/hex"
	"testing"
)

func TestSealAndOpenEnrichedPushNotice(t *testing.T) {
	key, err := hex.DecodeString("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f")
	if err != nil {
		t.Fatal(err)
	}
	want := PushNotice{
		HubID:        "hub-1",
		SpaceID:      "space-1",
		DeviceID:     "dev-1",
		ChatID:       "chat-1",
		SessionID:    "topic-1",
		RunID:        "run-1",
		RequestID:    "req-1",
		Kind:         "request",
		DeviceName:   "MacBook Pro",
		AgentID:      "agent-1",
		AgentName:    "Claude",
		SessionTitle: "优化灵动岛与通知",
		Summary:      "等待你审批，点击处理",
	}
	env, err := SealPush(want, key)
	if err != nil {
		t.Fatal(err)
	}
	if env.Kind != want.Kind || len(env.Tag) != 64 || env.Payload == "" {
		t.Fatalf("invalid envelope: %+v", env)
	}
	got, err := OpenPush(env.Payload, key)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
}
