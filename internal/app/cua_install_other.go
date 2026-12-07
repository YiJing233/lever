//go:build !unix

package app

func isDirWritable(string) bool {
	return true
}
