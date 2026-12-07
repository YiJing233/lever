//go:build unix

package app

import "golang.org/x/sys/unix"

func isDirWritable(path string) bool {
	return unix.Access(path, unix.W_OK) == nil
}
