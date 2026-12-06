package app

import (
	"bytes"
	"embed"
	"os"
	"path/filepath"

	"lever/internal/model"
)

//go:embed builtin_skills/lever-cli/SKILL.md builtin_skills/lever-topics/SKILL.md builtin_skills/lever-evidence/SKILL.md
var builtinSkillFiles embed.FS

var builtinSkillNames = []string{"lever-cli", "lever-topics", "lever-evidence"}

func (a *App) ensureBuiltinSkillPaths() ([]string, error) {
	baseDir := filepath.Join(a.Store.Dir, "tools", "builtin-skills")
	paths := make([]string, 0, len(builtinSkillNames))
	for _, name := range builtinSkillNames {
		data, err := builtinSkillFiles.ReadFile("builtin_skills/" + name + "/" + model.SkillEntry)
		if err != nil {
			return nil, err
		}
		dir := filepath.Join(baseDir, name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, err
		}
		target := filepath.Join(dir, model.SkillEntry)
		if existing, err := os.ReadFile(target); err != nil || !bytes.Equal(existing, data) {
			tmp, err := os.CreateTemp(dir, ".skill-*")
			if err != nil {
				return nil, err
			}
			tmpPath := tmp.Name()
			if err := tmp.Chmod(0644); err != nil {
				_ = tmp.Close()
				_ = os.Remove(tmpPath)
				return nil, err
			}
			if _, err := tmp.Write(data); err != nil {
				_ = tmp.Close()
				_ = os.Remove(tmpPath)
				return nil, err
			}
			if err := tmp.Close(); err != nil {
				_ = os.Remove(tmpPath)
				return nil, err
			}
			if err := os.Rename(tmpPath, target); err != nil {
				_ = os.Remove(tmpPath)
				return nil, err
			}
		}
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			dir = resolved
		}
		paths = append(paths, dir)
	}
	return paths, nil
}
