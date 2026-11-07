//go:build unix

package paths

import (
	"os"
	"strconv"
)

func socketOwner() string { return strconv.Itoa(os.Getuid()) }
