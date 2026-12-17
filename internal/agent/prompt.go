package agent

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/instructions"
)

var contextFileNames = []string{"AGENTS.md", "CLAUDE.md"}

type Prompt struct {
	System string
	Files  []ContextFile
}

func BuildPrompt(cwd, configDir, kernelPrompt string) Prompt {
	sections := []string{
		instructions.Render("prompt.environment", map[string]any{
			"Cwd":      cwd,
			"Platform": runtime.GOOS,
			"Date":     time.Now().Format(time.DateOnly),
		}),
	}
	if kernelPrompt = strings.TrimSpace(kernelPrompt); kernelPrompt != "" {
		sections = append(sections, instructions.Render("prompt.section.subagents", map[string]any{"Body": kernelPrompt}))
	}
	dirs := contextDirs(cwd, configDir)
	type contextBody struct{ path, body string }
	selected := make([]contextBody, len(dirs))
	for i := len(dirs) - 1; i >= 0; i-- {
		path, body, ok := readContextFile(dirs[i], dirs)
		if !ok {
			continue
		}
		selected[i] = contextBody{path: path, body: body}
	}
	var files []ContextFile
	var entries []string
	for _, entry := range selected {
		if entry.path == "" {
			continue
		}
		files = append(files, ContextFile{Path: entry.path, Chars: int64(len(entry.body))})
		entries = append(entries, instructions.Render("prompt.context_file", map[string]any{
			"Path": entry.path,
			"Body": entry.body,
		}))
	}
	if len(entries) > 0 {
		sections = append(sections, instructions.Render("prompt.section.instructions", map[string]any{
			"Body": strings.Join(entries, "\n\n"),
		}))
	}
	return Prompt{System: strings.Join(sections, "\n\n"), Files: files}
}

func contextDirs(cwd, configDir string) []string {
	var dirs []string
	seen := make(map[string]bool)
	add := func(dir string) {
		if dir == "" || seen[dir] {
			return
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}

	configDir = resolveDir(configDir)
	if configDir != "" {
		add(configDir)
	}
	cwd = resolveDir(cwd)
	if cwd == "" {
		return dirs
	}

	var chain []string
	for dir := cwd; ; dir = filepath.Dir(dir) {
		chain = append(chain, dir)
		if filepath.Dir(dir) == dir {
			break
		}
	}

	stop := -1
	for i, dir := range chain {
		if hasGitRoot(dir) {
			stop = i
			break
		}
	}
	if stop < 0 {
		if home, err := os.UserHomeDir(); err == nil {
			home = resolveDir(home)
			for i, dir := range chain {
				if dir == home {
					stop = i
					break
				}
			}
		}
	}
	if stop < 0 {
		stop = 0
	}

	for i := stop; i >= 0; i-- {
		dir := chain[i]
		if dir != cwd && dir != configDir && worldWritable(dir) {
			continue
		}
		add(dir)
	}
	return dirs
}

func resolveDir(dir string) string {
	if dir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return filepath.Clean(dir)
}

func hasGitRoot(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

func worldWritable(dir string) bool {
	info, err := os.Stat(dir)
	return err == nil && info.Mode().Perm()&0o002 != 0
}

func readContextFile(dir string, allowed []string) (string, string, bool) {
	for _, name := range contextFileNames {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil {
			continue
		}
		target := path
		if info.Mode()&os.ModeSymlink != 0 {
			real, err := filepath.EvalSymlinks(path)
			if err != nil || !withinAny(real, allowed) {
				continue
			}
			target = real
			if info, err = os.Stat(target); err != nil {
				continue
			}
		}
		if !info.Mode().IsRegular() {
			continue
		}
		body, err := readContextBody(target)
		if err != nil {
			continue
		}
		body = strings.TrimSpace(body)
		if body == "" {
			continue
		}

		return path, body, true
	}
	return "", "", false
}

func readContextBody(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	raw, err := io.ReadAll(file)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func withinAny(path string, dirs []string) bool {
	for _, dir := range dirs {
		rel, err := filepath.Rel(dir, path)
		if err != nil || filepath.IsAbs(rel) {
			continue
		}
		if rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
