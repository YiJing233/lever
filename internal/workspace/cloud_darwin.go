package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// sfDataless is SF_DATALESS from macOS <sys/stat.h>. Opening a dataless file
// triggers synchronous hydration through FileProvider / iCloud Drive.
const sfDataless = 0x40000000

const fileProviderDomainXattr = "com.apple.file-provider-domain-id"

func platformIsCloudOnly(info os.FileInfo) bool {
	if info == nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Flags&sfDataless != 0
}

func platformMayHaveCloudOnlyFiles(dir string) bool {
	if dir == "" {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	clean := filepath.Clean(dir)
	if hasCloudStorageSegment(strings.ToLower(filepath.ToSlash(clean))) {
		return true
	}
	for cur := clean; ; {
		if _, err := unix.Lgetxattr(cur, fileProviderDomainXattr, nil); err == nil || errors.Is(err, unix.ERANGE) {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

func hasCloudStorageSegment(foldedSlashPath string) bool {
	for _, marker := range []string{"/library/mobile documents", "/library/cloudstorage"} {
		if strings.HasSuffix(foldedSlashPath, marker) || strings.Contains(foldedSlashPath, marker+"/") {
			return true
		}
	}
	return false
}
