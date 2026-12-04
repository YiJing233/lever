package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"lever/internal/model"
	"lever/internal/workspace"
)

const codexBundledMarketplace = "openai-bundled"

// A shadow home has its own login and model cache. Codex uses its native
// SQLITE_HOME for the shared database, and follows links for shared files.
func prepareCodexShadow(shared, shadow string) error {
	if !filepath.IsAbs(shared) || !filepath.IsAbs(shadow) {
		return errors.New("Codex homes must be absolute directories")
	}
	if workspace.Contains(shared, shadow) || workspace.Contains(shadow, shared) {
		return errors.New("Choose separate, non-nested Codex homes")
	}
	for _, dir := range []string{shared, shadow} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	shared, err := filepath.EvalSymlinks(shared)
	if err != nil {
		return err
	}
	shadow, err = filepath.EvalSymlinks(shadow)
	if err != nil {
		return err
	}
	if workspace.Contains(shared, shadow) || workspace.Contains(shadow, shared) {
		return errors.New("Choose separate, non-nested Codex homes")
	}
	for _, file := range []string{"auth.json", "auth.lock", "models_cache.json"} {
		info, err := os.Lstat(filepath.Join(shadow, file))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		source, _ := os.Stat(filepath.Join(shared, file))
		if !info.Mode().IsRegular() || (source != nil && os.SameFile(info, source)) {
			return fmt.Errorf("Shadow home needs its own %s", file)
		}
	}
	ensureDirs := []string{"sessions", "archived_sessions", "shell_snapshots", "worktrees", "skills", "plugins", "rules", "prompts"}
	for _, name := range ensureDirs {
		src := filepath.Join(shared, name)
		if err := os.MkdirAll(src, 0700); err != nil {
			return err
		}
		if err := linkCodexShadowEntry(src, filepath.Join(shadow, name), name); err != nil {
			return err
		}
	}
	optionalEntries := []string{
		"config.toml",
		"AGENTS.md",
		"computer-use",
		"browser",
		".tmp",
		"chrome-native-hosts.json",
		"chrome-native-hosts-v2.json",
		"mcp-oauth-locks",
		"thread-writer-locks",
	}
	for _, name := range optionalEntries {
		src := filepath.Join(shared, name)
		if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := linkCodexShadowEntry(src, filepath.Join(shadow, name), name); err != nil {
			return err
		}
	}
	return nil
}

func linkCodexShadowEntry(src, dst, name string) error {
	if err := os.Symlink(src, dst); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		target, err := filepath.EvalSymlinks(dst)
		source, srcErr := filepath.EvalSymlinks(src)
		if err != nil || srcErr != nil || source != target {
			return fmt.Errorf("Shadow home already has a different %s", name)
		}
	}
	return nil
}

// insertCodexShadowArgs overrides openai-bundled marketplace path to go through
// the shadow home's .tmp link so Codex loads bundled browser/computer-use plugins.
// Inserted right after "app-server" so explicit user args still take precedence.
func insertCodexShadowArgs(args []string, config model.Provider) []string {
	if config.ShadowHome == "" || len(args) < 2 {
		return args
	}
	source := filepath.Join(config.ShadowHome, ".tmp", "bundled-marketplaces", codexBundledMarketplace)
	if info, err := os.Stat(source); err != nil || !info.IsDir() {
		return args
	}
	quoted, err := json.Marshal(source)
	if err != nil {
		return args
	}
	override := fmt.Sprintf("marketplaces.%s.source=%s", codexBundledMarketplace, string(quoted))
	out := make([]string, 0, len(args)+2)
	out = append(out, args[0], args[1], "-c", override)
	out = append(out, args[2:]...)
	return out
}
