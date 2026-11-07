//go:build unix

package paths

import (
	"os"
	"strconv"
)

// socketOwner names the per-user short socket directory. On Unix the numeric
// uid is stable across renames and short, so "/tmp/dot-agents-1000" avoids
// both collisions and leaking the account name.
func socketOwner() string { return strconv.Itoa(os.Getuid()) }
