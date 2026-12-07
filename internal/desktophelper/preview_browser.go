package desktophelper

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// OpenPreviewInBrowser validates that path points to a local HTML file and opens
// it in the OS default web browser while preserving any #fragment identifier.
func OpenPreviewInBrowser(path, fragment string) error {
	link, err := HTMLFileURL(path, fragment)
	if err != nil {
		return err
	}
	return openInSystemBrowser(link)
}

func HTMLFileURL(path, fragment string) (string, error) {
	ext := strings.ToLower(filepath.Ext(path))
	local := filepath.ToSlash(path)
	if !filepath.IsAbs(path) || strings.HasPrefix(local, "//") || (ext != ".html" && ext != ".htm") {
		return "", errors.New("expected a local HTML file")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("expected a regular HTML file")
	}
	link, err := url.Parse(fragment)
	if err != nil || (fragment != "" && !strings.HasPrefix(fragment, "#")) {
		return "", errors.New("invalid HTML fragment")
	}
	link.Scheme, link.Path = "file", "/"+strings.TrimPrefix(local, "/")
	return link.String(), nil
}
