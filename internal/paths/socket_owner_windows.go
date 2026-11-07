//go:build windows

package paths

import (
	"os"
	"strings"
)

// socketOwner names the per-user short socket directory. Windows has no
// numeric uid and its %TEMP% is already per-user, but keeping the account name
// separates users who share a TEMP.
func socketOwner() string {
	name := strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		}
		if r < 0x20 {
			return '_'
		}
		return r
	}, os.Getenv("USERNAME"))
	name = strings.Trim(name, " .")
	if name == "" {
		return "user"
	}
	return name
}
