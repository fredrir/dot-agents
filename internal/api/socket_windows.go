//go:build windows

package api

// protectSocket is a no-op on Windows. AF_UNIX sockets live in the kernel's
// socket namespace, not on disk, so there is no file to chmod; access is
// controlled by the ACL of the directory created under the state home. Callers
// that enable AF_UNIX on Windows need Windows 10 1803 or newer.
func protectSocket(string) error { return nil }
