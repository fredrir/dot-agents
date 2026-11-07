package tools

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// shellCache resolves the POSIX shell once. The bash tool runs a fresh shell
// per call, so without the cache every command would repeat the same stat and
// PATH lookups.
type shellCache struct {
	once sync.Once
	path string
	err  error
}

// shell returns the shell used to run commands, resolving it on first use.
func (ws *Workspace) shell() (string, error) {
	if ws.shellCache == nil {
		ws.shellCache = &shellCache{}
	}
	ws.shellCache.once.Do(func() {
		ws.shellCache.path, ws.shellCache.err = resolveShell()
	})
	return ws.shellCache.path, ws.shellCache.err
}

// resolveShell finds a POSIX shell, in order:
//
//  1. DOT_AGENTS_BASH, the explicit override (also used by the native agent
//     runtime, so users have one knob);
//  2. bash on PATH — the Nix, Homebrew, MacPorts and Git Bash layout;
//  3. the conventional absolute locations (/bin/bash first, then
//     /usr/bin/bash and /usr/local/bin/bash, which covers NixOS and BSD);
//  4. $SHELL when it is bash, for login environments that point elsewhere.
//
// The last step delegates to the platform defaultShell so the failure is
// actionable per platform (Git Bash or WSL on Windows, a package hint on
// Unix). /bin/sh is never used: the tool documents bash syntax and dash would
// reject it at runtime.
func resolveShell() (string, error) {
	if override := strings.TrimSpace(os.Getenv("DOT_AGENTS_BASH")); override != "" {
		path, err := exec.LookPath(override)
		if err != nil {
			return "", fmt.Errorf("DOT_AGENTS_BASH=%q is not an executable: %w", override, err)
		}
		return path, nil
	}
	if path, err := exec.LookPath("bash"); err == nil {
		return path, nil
	}
	for _, candidate := range shellCandidates() {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	if shell := strings.TrimSpace(os.Getenv("SHELL")); shell != "" && isBash(shell) {
		if path, err := exec.LookPath(shell); err == nil {
			return path, nil
		}
	}
	return defaultShell()
}

// shellCandidates are the well-known install locations to try when bash is not
// on PATH. They are checked only after PATH, so a user-installed bash wins.
func shellCandidates() []string {
	if runtime.GOOS == "windows" {
		// exec.LookPath("bash") already finds bash.exe; these cover Git and
		// WSL installs whose bin directories are not on PATH.
		return []string{
			filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe"),
			filepath.Join(os.Getenv("ProgramFiles"), "Git", "usr", "bin", "bash.exe"),
			filepath.Join(os.Getenv("SystemRoot"), "System32", "bash.exe"),
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Git", "bin", "bash.exe"),
		}
	}
	return []string{"/bin/bash", "/usr/bin/bash", "/usr/local/bin/bash", "/opt/homebrew/bin/bash", "/run/current-system/sw/bin/bash"}
}

// isBash reports whether path's file name is bash (ignoring an .exe suffix and
// a version suffix such as bash5).
func isBash(path string) bool {
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(path)), ".exe")
	return name == "bash" || strings.HasPrefix(name, "bash") && !strings.ContainsAny(name, ".-")
}
