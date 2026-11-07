//go:build windows

package paths

// secureDir is a no-op on Windows. Go's permission bits do not map to NTFS
// ACLs: os.Chmod only toggles the read-only attribute, and a directory created
// under the user profile inherits that profile's ACL, which already excludes
// other standard users. There is nothing stronger to do without replacing the
// inherited ACL wholesale.
func secureDir(string) error { return nil }
