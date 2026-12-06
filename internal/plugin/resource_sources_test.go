package plugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"lever/internal/model"
	"lever/internal/workspace"
)

func TestResourceIDHelpers(t *testing.T) {
	if !ValidResourceItemID("thread:66:50") || !ValidResourceItemID("dm:12345") {
		t.Fatal("expected valid resource item IDs")
	}
	for _, bad := range []string{"", "../etc", "a/b", "a..b", " bad"} {
		if ValidResourceItemID(bad) {
			t.Fatalf("expected invalid resource item ID: %q", bad)
		}
	}
	full := FormatResourceID("lever.larkx", "messages", "thread:66:50")
	p, c, item, ok := ParseResourceID(full)
	if !ok || p != "lever.larkx" || c != "messages" || item != "thread:66:50" {
		t.Fatalf("unexpected ParseResourceID result: %q %q %q %v", p, c, item, ok)
	}
	if _, _, _, ok := ParseResourceID("lever.larkx/messages/a/b"); ok {
		t.Fatal("expected multi-slash item ID to fail")
	}
}

func TestResourceSourceManifestAndStdio(t *testing.T) {
	base := func() model.PluginManifest {
		return model.PluginManifest{
			ManifestVersion: 1,
			ID:              "example.notes-source",
			Name:            "Example Notes",
			Version:         "1.0.0",
			Contributes: model.PluginContributions{
				Providers: []model.ProviderContribution{},
				Channels: []model.ChannelContribution{
					{ID: "ch", Name: "Channel", Driver: PersonalChannelDriver, Command: "bin/ch"},
				},
				ResourceSources: []model.ResourceSourceContribution{
					{
						ID:          "items",
						Name:        "Items",
						Description: "Read-only archive",
						GroupLabel:  "Example",
						Driver:      ResourceSourceStdioDriver,
						Command:     "bin/resource",
						Skill:       "skills/example",
					},
				},
			},
		}
	}
	if err := Validate(base()); err != nil {
		t.Fatalf("expected valid channel + resource source manifest: %v", err)
	}
	bad := base()
	bad.Contributes.ResourceSources[0].Skill = "../escape"
	if err := Validate(bad); err == nil {
		t.Fatal("expected escaping skill path to be rejected")
	}
	badDriver := base()
	badDriver.Contributes.ResourceSources[0].Driver = "http-v1"
	if err := Validate(badDriver); err == nil {
		t.Fatal("expected unsupported driver to be rejected")
	}

	if runtime.GOOS == "windows" {
		return
	}
	dir, err := workspace.Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "skills", "example"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skills", "example", "SKILL.md"), []byte("---\nname: example\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "ch"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	script := `#!/usr/bin/env python3
import json, sys
req = json.load(sys.stdin)
act = req["action"]
if act == "info":
    print(json.dumps({"ready": True, "stats": {"count": 1}}))
elif act == "query":
    print(json.dumps({"items": [{"itemId": "item-1", "title": "Spec", "description": "Match"}, {"itemId": "../bad", "title": "Bad"}], "total": 1, "untrusted": True}))
elif act == "read":
    print(json.dumps({"title": "Spec", "text": "Hello " + req["itemId"], "untrusted": True}))
`
	if err := os.WriteFile(filepath.Join(dir, "bin", "resource"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(base())
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Read(dir); err != nil {
		t.Fatalf("Read failed: %v", err)
	}

	src := StdioResourceSource{
		PluginID:       "example.notes-source",
		Directory:      dir,
		ContributionID: "items",
		Command:        "bin/resource",
	}
	ready, reason, stats := src.Info(context.Background())
	if !ready || reason != "" || stats["count"] != float64(1) {
		t.Fatalf("unexpected Info: ready=%v reason=%q stats=%v", ready, reason, stats)
	}
	qres, err := src.Query(context.Background(), model.ResourceQueryInput{Query: "Spec"})
	if err != nil {
		t.Fatalf("Query failed: %v", err)
	}
	if len(qres.Items) != 1 || qres.Items[0].ID != "example.notes-source/items/item-1" {
		t.Fatalf("unexpected Query items: %+v", qres.Items)
	}
	doc, err := src.Read(context.Background(), "item-1", 0, 1024)
	if err != nil || doc.Text != "Hello item-1" || !doc.Untrusted {
		t.Fatalf("unexpected Read doc: %+v err=%v", doc, err)
	}
}
