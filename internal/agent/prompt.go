package agent

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const basePrompt = `You are dot-agents, a coding agent running in the user's terminal. You help with software engineering: reading and changing code, running commands, and answering questions about the codebase.

Work from evidence. Inspect files and run commands with your tools instead of guessing, and verify changes with the relevant build, lint or tests when they exist. Make focused changes that match the surrounding code.

Tools:
- read, ls, glob and grep explore the workspace; prefer them to bash for that.
- edit replaces exact text in a file; read the file first. write creates or overwrites a whole file.
- bash runs a shell command in the working directory.
Relative paths resolve against the working directory.

Reply briefly and concretely in Markdown. Reference code as path:line. Do not narrate routine tool calls.`

var contextFileNames = []string{"AGENTS.md", "CLAUDE.md"}

const (
	// contextFileMaxBytes bounds one instructions file and contextTotalMaxBytes
	// the whole Instructions section. These files are advisory context, so a
	// giant one must not crowd out the task or the conversation.
	contextFileMaxBytes  = 32 << 10
	contextTotalMaxBytes = 96 << 10
	// contextMarkerReserve keeps the truncation marker inside the same budget.
	contextMarkerReserve = 160
)

type Prompt struct {
	System string
	Files  []ContextFile
}

// BuildPrompt joins the base prompt, environment, kernel guidance and every
// AGENTS.md from the config dir and the trusted part of cwd's ancestry.
func BuildPrompt(cwd, configDir, kernelPrompt string) Prompt {
	sections := []string{
		basePrompt,
		fmt.Sprintf("# Environment\nWorking directory: %s\nPlatform: %s\nDate: %s", cwd, runtime.GOOS, time.Now().Format(time.DateOnly)),
	}
	if kernelPrompt = strings.TrimSpace(kernelPrompt); kernelPrompt != "" {
		sections = append(sections, "# Subagents\n"+kernelPrompt)
	}
	dirs := contextDirs(cwd, configDir)
	// Spend the byte budget on the most specific files first (cwd, then its
	// ancestors, then the config dir) so a huge repository AGENTS.md cannot
	// crowd out the instructions that apply closest to the work. The selected
	// files still enter the prompt in discovery order, broad to specific.
	type contextBody struct{ path, body string }
	selected := make([]contextBody, len(dirs))
	budget := contextTotalMaxBytes
	for i := len(dirs) - 1; i >= 0; i-- {
		path, body, ok := readContextFile(dirs[i], dirs, budget)
		if !ok {
			continue
		}
		selected[i] = contextBody{path: path, body: body}
		budget -= len(body)
	}
	var files []ContextFile
	var instructions []string
	for _, entry := range selected {
		if entry.path == "" {
			continue
		}
		files = append(files, ContextFile{Path: entry.path, Chars: int64(len(entry.body))})
		instructions = append(instructions, fmt.Sprintf("## %s\n%s", entry.path, entry.body))
	}
	if len(instructions) > 0 {
		sections = append(sections, "# Instructions\n"+strings.Join(instructions, "\n\n"))
	}
	return Prompt{System: strings.Join(sections, "\n\n"), Files: files}
}

// contextDirs returns the directories whose AGENTS.md/CLAUDE.md files are
// trusted: the explicitly configured directory, cwd, and cwd's ancestors up to
// the nearest git root or, without git, the user's home. When neither boundary
// contains cwd only cwd is used. This stops an unrelated /AGENTS.md or a
// shared /tmp/AGENTS.md from silently entering every prompt.
//
// World-writable ancestors are skipped unless they are cwd or configDir. The
// returned paths are canonical (symlinks resolved) so callers can use them as
// the allow-list for context-file symlinks.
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

	// Walk from cwd to the filesystem root; chain[0] is cwd.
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

	// Add ancestors from the boundary down to cwd, so instructions closer to
	// cwd come last and can refine broader ones.
	for i := stop; i >= 0; i-- {
		dir := chain[i]
		if dir != cwd && dir != configDir && worldWritable(dir) {
			continue
		}
		add(dir)
	}
	return dirs
}

// resolveDir makes dir absolute and resolves symlinks when possible. Paths that
// do not exist keep their cleaned absolute form so a missing configDir does not
// change the discovery order.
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

// readContextFile returns the first context file in dir that fits budget. A
// truncated file is cut on a newline and ends with a marker saying so, so the
// recorded Chars value describes what really entered the prompt.
func readContextFile(dir string, allowed []string, budget int) (string, string, bool) {
	limit := min(contextFileMaxBytes, budget-contextMarkerReserve)
	if limit <= 0 {
		return "", "", false
	}
	for _, name := range contextFileNames {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil {
			continue
		}
		target := path
		if info.Mode()&os.ModeSymlink != 0 {
			// A context file may be a symlink inside the trusted tree, but
			// never a link to /etc/passwd, a shared /tmp file or another
			// repository.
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
		body, truncated, err := readContextBody(target, limit)
		if err != nil {
			continue
		}
		body = strings.TrimSpace(body)
		if body == "" {
			continue
		}
		if truncated {
			body += "\n\n" + contextTruncationMarker(limit)
		}
		return path, body, true
	}
	return "", "", false
}

// readContextBody reads at most limit+1 bytes, which is enough to tell a file
// that fits from one that does not without reading a huge file into memory.
func readContextBody(path string, limit int) (string, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = file.Close() }()
	raw, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return "", false, err
	}
	if len(raw) <= limit {
		return string(raw), false, nil
	}
	head := raw[:limit]
	if end := bytes.LastIndexByte(head, '\n'); end > 0 {
		head = head[:end]
	}
	return string(head), true, nil
}

func contextTruncationMarker(limit int) string {
	if limit < contextFileMaxBytes {
		return fmt.Sprintf("[truncated: the %d KiB context file budget is used up; the rest of this file is not included]", contextTotalMaxBytes>>10)
	}
	return fmt.Sprintf("[truncated: file is larger than %d KiB; the rest is not included]", contextFileMaxBytes>>10)
}

// withinAny reports whether path is inside one of dirs, following the usual
// filepath.Rel rules so /repo2 is not considered inside /repo.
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
