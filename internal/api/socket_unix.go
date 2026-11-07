//go:build unix

package api

import "os"

// protectSocket restricts the socket to its owner. On Unix an AF_UNIX socket
// is a filesystem object, so the mode is enforced by the kernel.
func protectSocket(path string) error {
	return os.Chmod(path, socketMode)
}
