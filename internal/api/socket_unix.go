//go:build unix

package api

import "os"

func protectSocket(path string) error {
	return os.Chmod(path, socketMode)
}
