package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Assets are streamed, including range requests, rather than copied into the
// text editor's JSON response. Keep the same root/symlink boundary as Read.
func OpenAsset(root, path string) (*os.File, string, error) {
	f, err := open(root, path)
	if err != nil {
		return nil, "", err
	}
	return assetFromFile(f, path)
}

func assetFromFile(f *os.File, path string) (*os.File, string, error) {
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, "", err
	}
	if info.IsDir() {
		f.Close()
		return nil, "", ErrDirectory
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, "", fmt.Errorf("%w: only regular files can be previewed", ErrInvalidFile)
	}
	mediaType := assetTypes[strings.ToLower(filepath.Ext(path))]
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	return f, mediaType, nil
}

// Explicit MIME types avoid OS-dependent MIME databases and content sniffing.
var assetTypes = map[string]string{
	".avif": "image/avif", ".bmp": "image/bmp", ".gif": "image/gif",
	".ico": "image/x-icon", ".heic": "image/heic", ".heif": "image/heif",
	".jpeg": "image/jpeg", ".jpg": "image/jpeg", ".png": "image/png",
	".svg": "image/svg+xml", ".tif": "image/tiff", ".tiff": "image/tiff", ".webp": "image/webp",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg", ".oga": "audio/ogg",
	".flac": "audio/flac", ".aac": "audio/aac", ".m4a": "audio/mp4", ".opus": "audio/ogg",
	".aiff": "audio/aiff", ".weba": "audio/webm", ".webm-audio": "audio/webm",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm",
	".ogv": "video/ogg", ".avi": "video/x-msvideo", ".mkv": "video/x-matroska",
	".pdf": "application/pdf", ".html": "text/html", ".htm": "text/html",
	".ttf": "font/ttf", ".otf": "font/otf", ".woff": "font/woff", ".woff2": "font/woff2",
}

var previewWebAssetTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".htm":         "text/html; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".cjs":         "text/javascript; charset=utf-8",
	".json":        "application/json; charset=utf-8",
	".map":         "application/json; charset=utf-8",
	".webmanifest": "application/manifest+json; charset=utf-8",
	".wasm":        "application/wasm",
	".txt":         "text/plain; charset=utf-8",
	".log":         "text/plain; charset=utf-8",
	".md":          "text/markdown; charset=utf-8",
	".markdown":    "text/markdown; charset=utf-8",
	".xml":         "application/xml; charset=utf-8",
	".csv":         "text/csv; charset=utf-8",
	".yaml":        "text/yaml; charset=utf-8",
	".yml":         "text/yaml; charset=utf-8",
}

// PreviewMediaType returns the browser-compatible Content-Type for static HTML
// preview assets (HTML, CSS, JS, JSON, fonts, media, etc.).
func PreviewMediaType(name, fallback string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if mt := previewWebAssetTypes[ext]; mt != "" {
		return mt
	}
	if mt := assetTypes[ext]; mt != "" {
		return mt
	}
	if fallback != "" {
		return fallback
	}
	return "application/octet-stream"
}
