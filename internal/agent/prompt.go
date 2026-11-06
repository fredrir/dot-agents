package agent

import (
	"fmt"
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

type Prompt struct {
	System string
	Files  []ContextFile
}

// BuildPrompt joins the base prompt, environment, kernel guidance and every AGENTS.md from the config dir and cwd's ancestry.
func BuildPrompt(cwd, configDir, kernelPrompt string) Prompt {
	sections := []string{
		basePrompt,
		fmt.Sprintf("# Environment\nWorking directory: %s\nPlatform: %s\nDate: %s", cwd, runtime.GOOS, time.Now().Format(time.DateOnly)),
	}
	if kernelPrompt = strings.TrimSpace(kernelPrompt); kernelPrompt != "" {
		sections = append(sections, "# Subagents\n"+kernelPrompt)
	}
	var files []ContextFile
	var instructions []string
	for _, dir := range contextDirs(cwd, configDir) {
		path, body, ok := readContextFile(dir)
		if !ok {
			continue
		}
		files = append(files, ContextFile{Path: path, Chars: int64(len(body))})
		instructions = append(instructions, fmt.Sprintf("## %s\n%s", path, body))
	}
	if len(instructions) > 0 {
		sections = append(sections, "# Instructions\n"+strings.Join(instructions, "\n\n"))
	}
	return Prompt{System: strings.Join(sections, "\n\n"), Files: files}
}

func contextDirs(cwd, configDir string) []string {
	var ancestry []string
	for dir := filepath.Clean(cwd); ; dir = filepath.Dir(dir) {
		ancestry = append([]string{dir}, ancestry...)
		if parent := filepath.Dir(dir); parent == dir {
			break
		}
	}
	if configDir != "" {
		ancestry = append([]string{configDir}, ancestry...)
	}
	return ancestry
}

func readContextFile(dir string) (string, string, bool) {
	for _, name := range contextFileNames {
		path := filepath.Join(dir, name)
		body, err := os.ReadFile(path)
		if err == nil && strings.TrimSpace(string(body)) != "" {
			return path, strings.TrimSpace(string(body)), true
		}
	}
	return "", "", false
}
