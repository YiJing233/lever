//go:build !darwin && !windows && !linux

package desktophelper

import "errors"

func openInSystemBrowser(string) error {
	return errors.New("opening local HTML previews in the system browser is unsupported on this platform")
}
