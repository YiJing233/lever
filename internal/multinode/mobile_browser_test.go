package multinode

import (
	"strings"
	"testing"

	p "lever/internal/remoteproto"
)

func TestMobileBrowserOpenValidation(t *testing.T) {
	var dir MobileDirectory
	var mb MobileBrowser
	defer mb.Close()

	// Unpaired device.
	if _, err := mb.Open(&dir, BrowserUseStreamRequest{Node: "missing"}); err == nil {
		t.Fatal("expected error for unpaired node")
	}

	// Offline device.
	offline := &Node{
		status: Status{
			NodeDescriptor: p.NodeDescriptor{
				NodeID:                "n1",
				Online:                false,
				MinCompatibleProtocol: 1,
				ProtocolVersion:       p.Version,
				Features:              []string{p.FeaturePeer},
				AccessLevel:           p.AccessWorkspace,
			},
		},
	}
	dir.mu.Lock()
	dir.nodes = map[string]*Node{"n1": offline}
	dir.mu.Unlock()
	if _, err := mb.Open(&dir, BrowserUseStreamRequest{Node: "n1"}); err == nil {
		t.Fatal("expected error for offline node")
	}

	// Online device without workspace access.
	chatOnly := &Node{
		status: Status{
			NodeDescriptor: p.NodeDescriptor{
				NodeID:                "n2",
				Online:                true,
				MinCompatibleProtocol: 1,
				ProtocolVersion:       p.Version,
				Features:              []string{p.FeaturePeer},
				AccessLevel:           p.AccessChat,
			},
		},
	}
	dir.mu.Lock()
	dir.nodes["n2"] = chatOnly
	dir.mu.Unlock()
	if _, err := mb.Open(&dir, BrowserUseStreamRequest{Node: "n2"}); err == nil {
		t.Fatal("expected error for chat-only access level")
	}

	// Online device with workspace access + invalid tabId.
	ready := &Node{
		status: Status{
			NodeDescriptor: p.NodeDescriptor{
				NodeID:                "n3",
				Online:                true,
				MinCompatibleProtocol: 1,
				ProtocolVersion:       p.Version,
				Features:              []string{p.FeaturePeer},
				AccessLevel:           p.AccessWorkspace,
			},
		},
	}
	dir.mu.Lock()
	dir.nodes["n3"] = ready
	dir.mu.Unlock()
	if _, err := mb.Open(&dir, BrowserUseStreamRequest{Node: "n3", TabID: "../bad"}); err == nil {
		t.Fatal("expected error for invalid tabId")
	}

	// Valid open returns a loopback ws://127.0.0.1:<port>/browser-use?token=... URL.
	loc, err := mb.Open(&dir, BrowserUseStreamRequest{Node: "n3", TabID: "tab-1", Width: 390, Height: 844})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if !strings.HasPrefix(loc, "ws://127.0.0.1:") || !strings.Contains(loc, "/browser-use?token=") {
		t.Fatalf("unexpected loopback URL: %q", loc)
	}
}
