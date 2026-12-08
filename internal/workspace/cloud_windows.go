package workspace

import (
	"os"
	"path/filepath"
	"syscall"
)

const (
	fileAttrOffline            = 0x00001000
	fileAttrRecallOnOpen       = 0x00040000
	fileAttrRecallOnDataAccess = 0x00400000
)

func platformIsCloudOnly(info os.FileInfo) bool {
	if info == nil {
		return false
	}
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&(fileAttrOffline|fileAttrRecallOnOpen|fileAttrRecallOnDataAccess) != 0
}

func platformMayHaveCloudOnlyFiles(dir string) bool {
	if dir == "" {
		return false
	}
	clean := filepath.Clean(dir)
	for _, key := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"} {
		if root := os.Getenv(key); root != "" && Contains(root, clean) {
			return true
		}
	}
	return false
}
