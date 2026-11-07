package paths

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
)

// ExpandHome expands a leading tilde in path. "~", "~/..." and "~\..." (the
// Windows spelling) use the current user's home directory; "~user/..."
// resolves the named user. Paths that do not start with a tilde, and "~name"
// that names no known user, are returned unchanged so the caller reports the
// original path instead of inventing one.
//
// The result uses the platform separator, so a config written on Windows with
// "~\docs" works on Unix as "~/docs". A failure to resolve the current user's
// home is returned together with the unchanged path.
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
		// An unknown user leaves the tilde path untouched: expansion is
		// best effort and the caller decides what to do with it.
		return path, nil //nolint:nilerr // unknown users keep their literal path
	}
	return filepath.Join(account.HomeDir, fromSlash(tail)), nil
}

// fromSlash normalizes both slash kinds for filepath.Join. It treats "\" as a
// separator on every platform: a tilde path is user configuration, and a
// Windows-style "~\file" should not create a file with a backslash in its
// name on Unix.
func fromSlash(path string) string {
	return filepath.FromSlash(strings.ReplaceAll(path, `\`, "/"))
}

func isPathSep(b byte) bool {
	return b == '/' || b == '\\'
}
