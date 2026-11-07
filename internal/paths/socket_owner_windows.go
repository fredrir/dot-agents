//go:build windows

package paths

import (
	"os"
	"strings"
)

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
