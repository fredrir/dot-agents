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

type shellCache struct {
	once sync.Once
	path string
	err  error
}

func (ws *Workspace) shell() (string, error) {
	if ws.shellCache == nil {
		ws.shellCache = &shellCache{}
	}
	ws.shellCache.once.Do(func() {
		ws.shellCache.path, ws.shellCache.err = resolveShell()
	})
	return ws.shellCache.path, ws.shellCache.err
}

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

func shellCandidates() []string {
	if runtime.GOOS == "windows" {
		return []string{
			filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe"),
			filepath.Join(os.Getenv("ProgramFiles"), "Git", "usr", "bin", "bash.exe"),
			filepath.Join(os.Getenv("SystemRoot"), "System32", "bash.exe"),
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Git", "bin", "bash.exe"),
		}
	}
	return []string{"/bin/bash", "/usr/bin/bash", "/usr/local/bin/bash", "/opt/homebrew/bin/bash", "/run/current-system/sw/bin/bash"}
}

func isBash(path string) bool {
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(path)), ".exe")
	return name == "bash" || strings.HasPrefix(name, "bash") && !strings.ContainsAny(name, ".-")
}
