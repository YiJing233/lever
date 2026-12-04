package main

import (
	"context"
	"encoding/json"
	"testing"

	"lever/internal/multinode"
	p "lever/internal/remoteproto"
)

func TestClientPlatformAndDefaultName(t *testing.T) {
	c := newCore()
	if got := c.clientPlatform(); got != "ios" {
		t.Fatalf("default platform = %q, want ios", got)
	}
	if got := c.clientDefaultName(); got != "iPhone" {
		t.Fatalf("default name = %q, want iPhone", got)
	}

	c.cbMu.Lock()
	c.platformName = "android"
	c.cbMu.Unlock()
	if got := c.clientPlatform(); got != "android" {
		t.Fatalf("android platform = %q, want android", got)
	}
	if got := c.clientDefaultName(); got != "Android" {
		t.Fatalf("android default name = %q, want Android", got)
	}

	c.cbMu.Lock()
	c.defaultName = "Pixel 9"
	c.cbMu.Unlock()
	if got := c.clientDefaultName(); got != "Pixel 9" {
		t.Fatalf("custom default name = %q, want Pixel 9", got)
	}

	// Verify requestDirect /devices reports configured platform & name for controller.
	acc := multinode.Accounts{
		ClientState: p.ClientState{
			Direct:   true,
			HostName: "Work Mac",
			Membership: p.Membership{
				Hub:      p.Identity{ID: "host-1"},
				SpaceID:  "space-1",
				UserID:   "local",
				DeviceID: "ctrl-1",
				Role:     p.Controller,
			},
		},
	}
	raw, err := c.requestDirect(context.Background(), acc.ClientState, "GET", "/api/spaces/space-1/devices", "")
	if err != nil {
		t.Fatalf("requestDirect /devices failed: %v", err)
	}
	var devs []p.Device
	if err := json.Unmarshal(raw, &devs); err != nil {
		t.Fatalf("unmarshal devices: %v", err)
	}
	if len(devs) != 2 {
		t.Fatalf("expected 2 devices, got %d", len(devs))
	}
	self := devs[1]
	if self.Platform != "android" || self.Name != "Pixel 9" {
		t.Fatalf("unexpected controller device: platform=%q name=%q", self.Platform, self.Name)
	}
}
