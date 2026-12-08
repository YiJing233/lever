package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"lever/internal/model"
)

func newTempRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	runGit(t, dir, "init", "-q")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s: %v", args, out, err)
	}
	return strings.TrimSpace(string(out))
}

func stubCloudOnly(t *testing.T, cloudPaths ...string) {
	t.Helper()
	origInfo := isCloudOnlyInfo
	origRepo := repoMayHaveCloudOnlyFiles
	t.Cleanup(func() {
		isCloudOnlyInfo = origInfo
		repoMayHaveCloudOnlyFiles = origRepo
	})

	targets := make([]os.FileInfo, 0, len(cloudPaths))
	for _, p := range cloudPaths {
		info, err := os.Lstat(p)
		if err != nil {
			t.Fatalf("lstat %s: %v", p, err)
		}
		targets = append(targets, info)
	}
	repoMayHaveCloudOnlyFiles = func(string) bool { return true }
	isCloudOnlyInfo = func(info os.FileInfo) bool {
		if info == nil {
			return false
		}
		for _, target := range targets {
			if os.SameFile(info, target) {
				return true
			}
		}
		return false
	}
}

func makeUnreadable(t *testing.T, paths ...string) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		return
	}
	for _, p := range paths {
		if err := os.Chmod(p, 0); err != nil {
			t.Fatalf("chmod 0 %s: %v", p, err)
		}
		path := p
		t.Cleanup(func() { _ = os.Chmod(path, 0600) })
	}
}

func TestCaptureTreeSkipsCloudOnlyFiles(t *testing.T) {
	repo := newTempRepo(t)
	write := func(rel, content string) string {
		t.Helper()
		full := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return full
	}

	cloudTracked := write("cloud-tracked.pdf", "initial cloud tracked\n")
	write("local.txt", "before\n")
	write("deleted.txt", "bye\n")
	cloudGlob := write("a*[b]?:c.txt", "glob tracked\n")
	sibling := write("a1b:c.txt", "sibling before\n")
	nestedCloud := write("nested/cloud.bin", "nested initial\n")
	write("nested/note.md", "nested before\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "init")

	// Modify stat metadata on cloud-tracked files so Git would have to open them if not excluded.
	future := time.Now().Add(2 * time.Second)
	for _, p := range []string{cloudTracked, cloudGlob, nestedCloud} {
		if err := os.WriteFile(p, []byte("different size content\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, future, future); err != nil {
			t.Fatal(err)
		}
	}
	untrackedCloud := write("untracked-cloud.pdf", "untracked cloud payload\n")
	nestedUntrackedCloud := write("nested/untracked-cloud.png", "nested untracked cloud\n")

	stubCloudOnly(t, cloudTracked, cloudGlob, untrackedCloud, nestedCloud, nestedUntrackedCloud)
	makeUnreadable(t, cloudTracked, cloudGlob, untrackedCloud, nestedCloud, nestedUntrackedCloud)

	ctx := context.Background()
	root := model.Root{ID: "r1", Path: repo}
	before, err := CaptureTree(ctx, repo, CheckpointRef("run-1", root.ID, "before"))
	if err != nil {
		t.Fatalf("CaptureTree before failed: %v", err)
	}

	write("local.txt", "after\n")
	if err := os.WriteFile(sibling, []byte("sibling after\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repo, "deleted.txt")); err != nil {
		t.Fatal(err)
	}
	write("new 中文.txt", "created\n")

	change := model.RunChanges{Root: root, Before: before, Files: []model.DiffFile{}}
	FinishRunChange(ctx, "run-1", &change)
	if change.Error != "" {
		t.Fatalf("FinishRunChange failed: %s", change.Error)
	}
	got := map[string]string{}
	for _, f := range change.Files {
		got[f.Path] = f.Status
	}
	want := map[string]string{
		"local.txt":   "M",
		"a1b:c.txt":   "M",
		"deleted.txt": "D",
		"new 中文.txt":  "A",
	}
	if len(got) != len(want) {
		t.Fatalf("unexpected diff files: got %+v, want %+v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("file %q status = %q, want %q", k, got[k], v)
		}
	}

	// Subdirectory root also excludes its cloud-only entries without opening them.
	nestedRoot := model.Root{ID: "r2", Path: filepath.Join(repo, "nested")}
	nestedBefore, err := CaptureTree(ctx, nestedRoot.Path, CheckpointRef("run-2", nestedRoot.ID, "before"))
	if err != nil {
		t.Fatalf("CaptureTree nested before failed: %v", err)
	}
	write("nested/note.md", "nested after\n")
	nestedChange := model.RunChanges{Root: nestedRoot, Before: nestedBefore, Files: []model.DiffFile{}}
	FinishRunChange(ctx, "run-2", &nestedChange)
	if nestedChange.Error != "" {
		t.Fatalf("FinishRunChange nested failed: %s", nestedChange.Error)
	}
	if len(nestedChange.Files) != 1 || nestedChange.Files[0].Path != "note.md" {
		t.Fatalf("unexpected nested diff files: %+v", nestedChange.Files)
	}
}

func TestCaptureTreeUnbornAllCloudOnly(t *testing.T) {
	repo := newTempRepo(t)
	cloudFile := filepath.Join(repo, "only.pdf")
	if err := os.WriteFile(cloudFile, []byte("cloud\n"), 0600); err != nil {
		t.Fatal(err)
	}
	stubCloudOnly(t, cloudFile)
	makeUnreadable(t, cloudFile)

	tree, err := CaptureTree(context.Background(), repo, "")
	if err != nil {
		t.Fatalf("CaptureTree on unborn repo failed: %v", err)
	}
	empty, err := emptyTree(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if tree != empty {
		t.Fatalf("tree = %s, want empty tree %s", tree, empty)
	}
}

func TestCaptureTreeRejectsCloudOnlyIndex(t *testing.T) {
	repo := newTempRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", ".")
	indexPath := runGit(t, repo, "rev-parse", "--path-format=absolute", "--git-path", "index")

	stubCloudOnly(t, indexPath)
	makeUnreadable(t, indexPath)

	_, err := CaptureTree(context.Background(), repo, "")
	if !errors.Is(err, ErrCloudOnlyIndex) {
		t.Fatalf("expected ErrCloudOnlyIndex, got %v", err)
	}
}

func TestFinishRunChangeCleansUpUnchangedTurnRef(t *testing.T) {
	repo := newTempRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("hello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", ".")
	runGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "init")
	// Add a dirty edit so the captured tree differs from HEAD and would be GC'd once unreferenced.
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("dirty\n"), 0600); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	root := model.Root{ID: "root", Path: repo}
	beforeRef := CheckpointRef("unchanged-run", root.ID, "before")
	afterRef := CheckpointRef("unchanged-run", root.ID, "after")
	before, err := CaptureTree(ctx, repo, beforeRef)
	if err != nil {
		t.Fatal(err)
	}
	change := model.RunChanges{Root: root, Before: before, Files: []model.DiffFile{}}
	FinishRunChange(ctx, "unchanged-run", &change)
	if change.Error != "" {
		t.Fatalf("unexpected error: %s", change.Error)
	}
	if change.After != before || len(change.Files) != 0 {
		t.Fatalf("unexpected unchanged result: %+v", change)
	}
	for _, ref := range []string{beforeRef, afterRef} {
		if err := exec.Command("git", "-C", repo, "show-ref", "--verify", "--quiet", ref).Run(); err == nil {
			t.Fatalf("expected checkpoint ref %s to be absent", ref)
		}
	}

	// Reviewing the unchanged turn continues to work even after Git prunes the unreferenced tree.
	runGit(t, repo, "gc", "--prune=now")
	res, err := TurnDiff(ctx, change, DiffOptions{})
	if err != nil {
		t.Fatalf("TurnDiff after gc failed: %v", err)
	}
	if len(res.Files) != 0 || res.Patch != "" {
		t.Fatalf("expected empty diff, got %+v", res)
	}
	if _, err := TurnDiff(ctx, change, DiffOptions{Path: "a.txt"}); err == nil {
		t.Fatal("expected error when requesting a missing file from an empty diff")
	}
}

func TestGitSummarySkipsCloudOnlyFilesAndObjects(t *testing.T) {
	repo := newTempRepo(t)
	tracked := filepath.Join(repo, "tracked.txt")
	if err := os.WriteFile(tracked, []byte("one\ntwo\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", ".")
	runGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "init")
	blobOID := runGit(t, repo, "rev-parse", "HEAD:tracked.txt")
	blobPath := filepath.Join(repo, ".git", "objects", blobOID[:2], blobOID[2:])

	// Untracked cloud-only file is counted without reading its contents.
	untrackedCloud := filepath.Join(repo, "cloud.txt")
	if err := os.WriteFile(untrackedCloud, []byte("line1\nline2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	untrackedLocal := filepath.Join(repo, "local.txt")
	if err := os.WriteFile(untrackedLocal, []byte("a\nb\nc\n"), 0600); err != nil {
		t.Fatal(err)
	}
	stubCloudOnly(t, untrackedCloud)
	makeUnreadable(t, untrackedCloud)

	summary, err := GitSummary(context.Background(), model.Root{ID: "r", Path: repo})
	if err != nil {
		t.Fatalf("GitSummary failed with cloud-only untracked file: %v", err)
	}
	if summary.Files != 2 || summary.Additions != 3 || !summary.Truncated {
		t.Fatalf("unexpected untracked summary: %+v", summary)
	}

	// Deleted tracked file whose loose HEAD blob is cloud-only skips tracked numstat cleanly.
	if err := os.Remove(tracked); err != nil {
		t.Fatal(err)
	}
	stubCloudOnly(t, untrackedCloud, blobPath)
	makeUnreadable(t, blobPath)

	summary, err = GitSummary(context.Background(), model.Root{ID: "r", Path: repo})
	if err != nil {
		t.Fatalf("GitSummary failed with cloud-only blob: %v", err)
	}
	if summary.Files != 3 || summary.Additions != 3 || summary.Deletions != 0 || !summary.Truncated {
		t.Fatalf("unexpected tracked cloud-only summary: %+v", summary)
	}
}

func TestPlatformMayHaveCloudOnlyFiles(t *testing.T) {
	if runtime.GOOS != "darwin" {
		return
	}
	if platformMayHaveCloudOnlyFiles(t.TempDir()) {
		t.Fatal("expected local temp dir not to be flagged as cloud-synced")
	}
	for _, p := range []string{
		"/Users/<user>/Library/Mobile Documents/iCloud~md~obsidian/Documents/Notes",
		"/Users/<user>/Library/CloudStorage/OneDrive-Personal/Vault",
	} {
		if !platformMayHaveCloudOnlyFiles(p) {
			t.Fatalf("expected %q to be flagged as cloud-synced", p)
		}
	}
}
