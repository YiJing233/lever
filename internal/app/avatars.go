package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"lever/internal/model"
	"lever/internal/workspace"
)

const MaxAvatarBytes = 5 << 20

var validAvatarColors = []string{
	"", "gradient-prism", "gradient-coral", "gradient-citrus", "gradient-coast",
	"gradient-sunset", "gradient-jade", "gradient-glacier", "gradient-orchid",
	"gradient-pearl", "gradient-rose", "gradient-ember", "gradient-dune",
	"gradient-meadow", "gradient-lagoon", "gradient-twilight", "gradient-iris",
	"white", "gray", "black", "red", "orange", "amber", "yellow", "lime",
	"green", "teal", "cyan", "blue", "indigo", "violet", "magenta", "pink",
}

func isValidAvatarColor(color string) bool {
	return slices.Contains(validAvatarColors, color)
}

func validateAvatarSource(src *model.AvatarSource) error {
	if src == nil {
		return nil
	}
	src.Value = strings.TrimSpace(src.Value)
	switch src.Kind {
	case "monogram":
		if len([]rune(src.Value)) > 2 {
			return invalid("Monogram must contain at most two characters")
		}
	case "lucide", "emoji":
		if src.Value == "" || len(src.Value) > 128 {
			return invalid("Select a valid avatar")
		}
	default:
		return invalid("Select a valid avatar")
	}
	if !isValidAvatarColor(src.Color) {
		return invalid("Select a valid avatar color")
	}
	return nil
}

func avatarImageType(data []byte) string {
	switch contentType := http.DetectContentType(data); contentType {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return contentType
	}
	return ""
}

func isAvatarImageID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func avatarUsesColor(kind string) bool {
	switch kind {
	case "monogram", "lucide", "emoji":
		return true
	}
	return false
}

func (a *App) SaveAvatarImage(data []byte) (model.Avatar, error) {
	var avatar model.Avatar
	if len(data) == 0 || len(data) > MaxAvatarBytes {
		return avatar, invalid("Select an image up to 5 MiB")
	}
	if avatarImageType(data) == "" {
		return avatar, invalid("Select a PNG, JPEG, WebP, or GIF image")
	}
	id := fmt.Sprintf("%x", sha256.Sum256(data))
	root, err := os.OpenRoot(a.Store.Dir)
	if err != nil {
		return avatar, err
	}
	defer root.Close()
	if err = root.MkdirAll("avatars", 0700); err != nil {
		return avatar, err
	}
	avatars, err := root.OpenRoot("avatars")
	if err != nil {
		return avatar, err
	}
	defer avatars.Close()
	if err := workspace.CreateFile(avatars, id, data); err != nil && !errors.Is(err, os.ErrExist) {
		return avatar, err
	}
	return model.Avatar{Kind: "image", Value: id}, nil
}

func (a *App) OpenAvatarImage(id string) (*os.File, string, error) {
	if !isAvatarImageID(id) {
		return nil, "", os.ErrNotExist
	}
	root, err := os.OpenRoot(a.Store.Dir)
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	avatars, err := root.OpenRoot("avatars")
	if err != nil {
		return nil, "", err
	}
	defer avatars.Close()
	f, err := avatars.Open(id)
	if err != nil {
		return nil, "", err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, "", os.ErrNotExist
	}
	var head [512]byte
	n, _ := f.ReadAt(head[:], 0)
	mediaType := avatarImageType(head[:n])
	if mediaType == "" {
		f.Close()
		return nil, "", os.ErrNotExist
	}
	return f, mediaType, nil
}

func (a *App) hasAvatarImage(id string) bool {
	f, _, err := a.OpenAvatarImage(id)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

// PruneUnusedAvatars removes unreferenced avatar files older than minAge so
// in-flight uploads for unsaved agent drafts are never deleted prematurely.
func (a *App) PruneUnusedAvatars(ctx context.Context, minAge time.Duration) error {
	root, err := os.OpenRoot(a.Store.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	avatars, err := root.OpenRoot("avatars")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer avatars.Close()
	dir, err := avatars.Open(".")
	if err != nil {
		return err
	}
	entries, err := dir.ReadDir(-1)
	_ = dir.Close()
	if err != nil || len(entries) == 0 {
		return err
	}
	rows, err := a.Store.DB.QueryContext(ctx, `SELECT DISTINCT json_extract(data, '$.avatar.value') FROM agents WHERE json_extract(data, '$.avatar.kind') = 'image'`)
	if err != nil {
		return err
	}
	referenced := map[string]bool{}
	for rows.Next() {
		var id string
		if scanErr := rows.Scan(&id); scanErr == nil && id != "" {
			referenced[id] = true
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	cutoff := time.Now().Add(-minAge)
	for _, entry := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := entry.Name()
		if !isAvatarImageID(name) || referenced[name] {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil || !info.Mode().IsRegular() || info.ModTime().After(cutoff) {
			continue
		}
		_ = avatars.Remove(name)
	}
	return nil
}
