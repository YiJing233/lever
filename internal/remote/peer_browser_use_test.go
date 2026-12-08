package remote

import (
	"testing"

	"lever/internal/model"
	p "lever/internal/remoteproto"
	"lever/internal/store"
)

func TestPeerDescriptorBrowserUseReady(t *testing.T) {
	t.Run("workspace_access_reflects_enabled_and_binary_presence", func(t *testing.T) {
		host, actor, _ := setupPeerTestHost(t, p.AccessWorkspace)
		cred, err := store.Get[p.Membership](t.Context(), host.App.Store.ReadDB(), "SELECT credential FROM remote_memberships WHERE hub=? AND space=?", actor.scope.HubID, actor.scope.SpaceID)
		if err != nil {
			t.Fatal(err)
		}

		// Binary detected, but host setting disabled (default) -> false.
		host.App.BrowserUse.SetFindBinary(func() string { return "/usr/bin/chromium" })
		desc, err := host.descriptor(t.Context(), cred)
		if err != nil {
			t.Fatal(err)
		}
		if desc.BrowserUseReady == nil || *desc.BrowserUseReady {
			t.Fatalf("BrowserUseReady = %v, want false when disabled", desc.BrowserUseReady)
		}

		// Enabled, but no Chrome/Chromium detected -> false.
		host.App.BrowserUse.SetFindBinary(func() string { return "" })
		if _, err := host.App.SaveBrowserUseSettings(t.Context(), model.BrowserUseSettings{Enabled: true}); err != nil {
			t.Fatal(err)
		}
		desc, err = host.descriptor(t.Context(), cred)
		if err != nil {
			t.Fatal(err)
		}
		if desc.BrowserUseReady == nil || *desc.BrowserUseReady {
			t.Fatalf("BrowserUseReady = %v, want false when binary missing", desc.BrowserUseReady)
		}

		// Enabled and binary detected -> true.
		host.App.BrowserUse.SetFindBinary(func() string { return "/usr/bin/chromium" })
		desc, err = host.descriptor(t.Context(), cred)
		if err != nil {
			t.Fatal(err)
		}
		if desc.BrowserUseReady == nil || !*desc.BrowserUseReady {
			t.Fatalf("BrowserUseReady = %v, want true when enabled and binary detected", desc.BrowserUseReady)
		}
	})

	t.Run("chat_only_access_never_advertises_shared_browser_ready", func(t *testing.T) {
		host, actor, _ := setupPeerTestHost(t, p.AccessChat)
		cred, err := store.Get[p.Membership](t.Context(), host.App.Store.ReadDB(), "SELECT credential FROM remote_memberships WHERE hub=? AND space=?", actor.scope.HubID, actor.scope.SpaceID)
		if err != nil {
			t.Fatal(err)
		}

		host.App.BrowserUse.SetFindBinary(func() string { return "/usr/bin/chromium" })
		if _, err := host.App.SaveBrowserUseSettings(t.Context(), model.BrowserUseSettings{Enabled: true}); err != nil {
			t.Fatal(err)
		}
		desc, err := host.descriptor(t.Context(), cred)
		if err != nil {
			t.Fatal(err)
		}
		if desc.BrowserUseReady == nil || *desc.BrowserUseReady {
			t.Fatalf("BrowserUseReady = %v, want false for chat-only access", desc.BrowserUseReady)
		}
	})
}
