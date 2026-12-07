//go:build linux

package desktophelper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// openInSystemBrowser resolves the default HTTPS browser desktop entry and
// launches it via gtk-launch (g_app_info_launch_uris) so file:// HTML previews
// open in the web browser with #fragment preserved rather than a code editor.
func openInSystemBrowser(fileURL string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if gtkLaunch, err := exec.LookPath("gtk-launch"); err == nil {
		if desktopID := defaultHTTPSBrowserDesktopID(ctx); desktopID != "" {
			if runErr := exec.CommandContext(ctx, gtkLaunch, desktopID, fileURL).Run(); runErr == nil {
				return nil
			}
		}
	}
	if gio, err := exec.LookPath("gio"); err == nil {
		if runErr := exec.CommandContext(ctx, gio, "open", fileURL).Run(); runErr != nil {
			return fmt.Errorf("open preview in browser: %w", runErr)
		}
		return nil
	}
	if xdg, err := exec.LookPath("xdg-open"); err == nil {
		if runErr := exec.CommandContext(ctx, xdg, fileURL).Run(); runErr != nil {
			return fmt.Errorf("open preview in browser: %w", runErr)
		}
		return nil
	}
	return errors.New("no system browser launcher (gtk-launch/gio/xdg-open) found")
}

func defaultHTTPSBrowserDesktopID(ctx context.Context) string {
	if xdgSettings, err := exec.LookPath("xdg-settings"); err == nil {
		out, err := exec.CommandContext(ctx, xdgSettings, "get", "default-web-browser").Output()
		if err == nil {
			if id := strings.TrimSpace(string(out)); strings.HasSuffix(id, ".desktop") && !strings.ContainsAny(id, "/ \t\r\n") {
				return id
			}
		}
	}
	if gio, err := exec.LookPath("gio"); err == nil {
		cmd := exec.CommandContext(ctx, gio, "mime", "x-scheme-handler/https")
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		out, err := cmd.Output()
		if err == nil {
			firstLine, _, _ := strings.Cut(string(out), "\n")
			if _, after, ok := strings.Cut(firstLine, ":"); ok {
				if id := strings.TrimSpace(after); strings.HasSuffix(id, ".desktop") && !strings.ContainsAny(id, "/ \t\r\n") {
					return id
				}
			}
		}
	}
	return ""
}
