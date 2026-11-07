package paths

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
)

func ExpandHome(path string) (string, error) {
	if !strings.HasPrefix(path, "~") {
		return path, nil
	}
	rest := path[1:]
	if rest == "" || isPathSep(rest[0]) {
		home, err := os.UserHomeDir()
		if err != nil {
			return path, err
		}
		if rest == "" {
			return home, nil
		}
		return filepath.Join(home, fromSlash(rest[1:])), nil
	}
	name, tail := rest, ""
	if index := strings.IndexAny(rest, `/\`); index >= 0 {
		name, tail = rest[:index], rest[index+1:]
	}
	account, err := user.Lookup(name)
	if err != nil || account.HomeDir == "" {
		return path, nil //nolint:nilerr // unknown users keep their literal path
	}
	return filepath.Join(account.HomeDir, fromSlash(tail)), nil
}

func fromSlash(path string) string {
	return filepath.FromSlash(strings.ReplaceAll(path, `\`, "/"))
}

func isPathSep(b byte) bool {
	return b == '/' || b == '\\'
}
