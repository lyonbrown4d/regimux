//go:build !windows

package object

import "os"

func openLocalObject(path string) (*os.File, error) {
	return os.Open(path)
}
