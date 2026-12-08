//go:build !darwin && !windows

package workspace

import "os"

func platformIsCloudOnly(os.FileInfo) bool {
	return false
}

func platformMayHaveCloudOnlyFiles(string) bool {
	return false
}
