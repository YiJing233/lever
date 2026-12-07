package workspace

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"lever/internal/model"
)

func TestPeerFileBoundaries(t *testing.T) {
	root, err := Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "LeverData")
	for _, dir := range []string{data, filepath.Join(root, ".ssh"), filepath.Join(root, "home")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"LeverData/state", ".ssh/config", "home/example.PEM", "home/.zshrc", "visible.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("contents"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.Link(filepath.Join(root, ".ssh/config"), filepath.Join(root, "linked.txt")); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(filepath.Join(root, ".ssh"), filepath.Join(root, "alias")); err != nil {
		t.Skipf("creating a symlink: %v", err)
	}
	for _, name := range []string{"LeverData/state", ".ssh/config", "home/example.PEM", "linked.txt", "alias/config", "../secret"} {
		if _, err := PeerFile(root, name, data, nil); err == nil {
			t.Errorf("unexpected read permission for %s", name)
		}
	}
	content, err := PeerFile(root, "home/.zshrc", data, nil)
	if err == nil {
		if _, err = PeerFile(root, "home/.zshrc", data, &model.FileWrite{Content: "update", Version: content.Version, RootPath: root}); err == nil {
			t.Fatal("startup file writable")
		}
	}
	matches, err := PeerSearchFiles(t.Context(), model.Scope{Roots: []model.Root{{ID: "root", Path: root}}}, "linked", false, data)
	if err != nil || len(matches.Matches) != 0 {
		t.Fatal("file search disclosed a protected entry", matches, err)
	}
	list, err := PeerList(context.Background(), root, ".", data)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"LeverData", ".ssh", "linked.txt", "alias"} {
		if slices.ContainsFunc(list, func(e model.FileEntry) bool { return e.Name == name }) {
			t.Errorf("listed restricted file %s", name)
		}
	}
}

func TestPeerHostImageAllowed(t *testing.T) {
	allowed := []string{
		"/var/lib/lever/sessions/s1/generated-images/r1/out.png",
		"/opt/codex/generated_images/poster.png",
		"/opt/antigravity/brain/child-1/diagram.png",
		"/opt/project/src/dev/preview.png",
		"/opt/project/pkg/sys/diagram.png",
		"/opt/project/internal/proc/flow.png",
		"/opt/project/auth/credentials/schema.png",
	}
	for _, p := range allowed {
		if !PeerHostImageAllowed(p) {
			t.Errorf("expected allowed path %q", p)
		}
	}
	blocked := []string{
		"/opt/example/.ssh/preview.png",
		"/opt/example/.aws/credentials",
		"/opt/example/repo/.git/logo.png",
		"/opt/example/.lever/generated.png",
		"/opt/example/keys/secret.key",
		"/opt/example/keys/cert.pem",
		"/opt/example/.ssh/id_ecdsa_sk",
		"/opt/example/profile/id_ed25519_sk",
		"/opt/example/profile/.pypirc",
		"/opt/example/profile/.pgpass",
		"/opt/example/profile/.local/share/keyrings/login.keyring",
		"/opt/example/Library/Mobile Documents/com~apple~CloudDocs/note.md",
		"/proc/self/environ",
		"/sys/kernel/notes",
		"/dev/mem",
	}
	for _, p := range blocked {
		if PeerHostImageAllowed(p) {
			t.Errorf("expected blocked path %q", p)
		}
	}
}

func TestPeerReadAndListHost(t *testing.T) {
	dir, err := Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	okFile := filepath.Join(dir, "plan.md")
	hiddenFile := filepath.Join(dir, "settings.json")
	secretDir := filepath.Join(dir, ".ssh")
	if err := os.Mkdir(secretDir, 0o700); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(secretDir, "id_rsa")
	for p, body := range map[string]string{
		okFile:     "# Plan\n",
		hiddenFile: `{"token":"secret"}`,
		secretFile: "private-key",
	} {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hardlink := filepath.Join(dir, "linked.md")
	if err := os.Link(secretFile, hardlink); err != nil {
		t.Fatal(err)
	}
	symlink := filepath.Join(dir, "sym.md")
	_ = os.Symlink(okFile, symlink)

	got, err := PeerReadHost(okFile)
	if err != nil || got.Content != "# Plan\n" || got.Path != filepath.ToSlash(okFile) {
		t.Fatalf("PeerReadHost(okFile) = %+v, %v", got, err)
	}
	if _, err := PeerReadHost(dir); err != ErrDirectory {
		t.Fatalf("PeerReadHost(dir) err = %v, want ErrDirectory", err)
	}
	if _, err := PeerReadHost(hardlink); err == nil {
		t.Fatal("expected hardlink to be rejected by PeerReadHost")
	}

	entries, err := PeerListHost(t.Context(), dir, func(entry string) bool {
		return filepath.Base(entry) != "settings.json"
	})
	if err != nil {
		t.Fatalf("PeerListHost failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "plan.md" || entries[0].Path != "plan.md" {
		t.Fatalf("unexpected PeerListHost entries: %+v", entries)
	}
	if _, err := PeerListHost(t.Context(), okFile, nil); err == nil {
		t.Fatal("expected PeerListHost on regular file to fail")
	}
}
