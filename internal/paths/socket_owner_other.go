//go:build !unix && !windows

package paths

// socketOwner names the per-user short socket directory on platforms without
// a uid or Windows account name (plan9, js, wasip1). Those platforms either do
// not support AF_UNIX or keep their own isolation, so one shared name is
// enough.
func socketOwner() string { return "user" }
