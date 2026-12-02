package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"lever/internal/model"
)

func openHostFile(canonical string) (*os.File, error) {
	if !filepath.IsAbs(canonical) {
		return nil, fmt.Errorf("%w: expected an absolute file path", ErrInvalidFile)
	}
	name := filepath.Base(canonical)
	if !filepath.IsLocal(name) || name == "." {
		return nil, fmt.Errorf("%w: invalid file name", ErrInvalidFile)
	}
	root, err := os.OpenRoot(filepath.Dir(canonical))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.OpenFile(name, hostOpenFlags, 0)
}

// ReadHost reads a canonical host file for read-only preview. Callers must first
// validate and canonicalize the path against blocked host/internal locations.
func ReadHost(canonical string) (model.FileContent, error) {
	f, err := openHostFile(canonical)
	if err != nil {
		return model.FileContent{}, err
	}
	defer f.Close()
	return readFile(f, filepath.ToSlash(canonical))
}

// OpenHostAsset opens a canonical host file for read-only raw/download/HTML preview.
func OpenHostAsset(canonical string) (*os.File, string, error) {
	f, err := openHostFile(canonical)
	if err != nil {
		return nil, "", err
	}
	return assetFromFile(f, canonical)
}

// ReadHostImage reads and validates an image file at a canonical host path.
func ReadHostImage(canonical string) ([]byte, string, error) {
	f, err := openHostFile(canonical)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	return readImage(f, canonical)
}

// ListHost lists a canonical host directory for read-only browsing, skipping
// symlinks and any child excluded by allow. Callers must validate canonical first.
func ListHost(ctx context.Context, canonical string, allow func(string) bool) ([]model.FileEntry, error) {
	if !filepath.IsAbs(canonical) {
		return nil, fmt.Errorf("%w: expected an absolute directory path", ErrInvalidFile)
	}
	info, err := os.Lstat(canonical)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: expected a directory", ErrInvalidFile)
	}
	r, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	f, err := r.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.IsDir() {
		return nil, fmt.Errorf("%w: expected a directory", ErrInvalidFile)
	}
	entries, err := listDirectory(ctx, f, ".", false)
	if err != nil {
		return nil, err
	}
	if allow == nil {
		return entries, nil
	}
	out := entries[:0]
	for _, entry := range entries {
		if allow(filepath.Join(canonical, entry.Name)) {
			out = append(out, entry)
		}
	}
	return out, nil
}
