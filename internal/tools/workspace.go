package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/boyter/gocodewalker"

	"github.com/fredrir/dot-agents/internal/spill"
)

const maxLineRunes = 2000

func (ws Workspace) resolve(path string) string {
	switch {
	case path == "":
		path = "."
	case path == "~":
		path = home()
	case strings.HasPrefix(path, "~/"):
		path = filepath.Join(home(), path[2:])
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(ws.Cwd, path)
	}
	return filepath.Clean(path)
}

func home() string {
	dir, err := os.UserHomeDir()
	if err != nil {
		return "~"
	}
	return dir
}

func (ws Workspace) capOutput(label, text string) string {
	if ws.Spill != "" {
		capped, err := spill.New(ws.Spill, spill.DefaultMaxBytes, spill.DefaultMaxLines).Cap(label, text)
		if err == nil {
			return capped.Text
		}
	}
	return truncate(text)
}

func truncate(text string) string {
	head := text
	if len(head) > spill.DefaultMaxBytes {
		head = strings.ToValidUTF8(head[:spill.DefaultMaxBytes], "")
	}
	if lines := strings.SplitAfterN(head, "\n", spill.DefaultMaxLines+1); len(lines) > spill.DefaultMaxLines {
		head = strings.Join(lines[:spill.DefaultMaxLines], "")
	}
	if len(head) == len(text) {
		return text
	}
	head = strings.TrimRight(head, "\n")
	return fmt.Sprintf("%s\n\n[truncated: %d of %d lines, %d of %d bytes]",
		head, lineCount(head), lineCount(text), len(head), len(text))
}

func truncateLine(line string) string {
	if utf8.RuneCountInString(line) <= maxLineRunes {
		return line
	}
	return string([]rune(line)[:maxLineRunes]) + "..."
}

func pathFailure(err error, noun, path string) Result {
	var nonRegular *nonRegularError
	var tooLarge *fileTooLargeError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Failure("%s not found: %s", noun, path)
	case errors.Is(err, fs.ErrPermission):
		return Failure("permission denied: %s", path)
	case errors.As(err, &nonRegular):
		if nonRegular.kind == "directory" {
			return Failure("is a directory: %s", path)
		}
		return Failure("not a regular file: %s (%s)", path, nonRegular.kind)
	case errors.As(err, &tooLarge):
		return Failure("file too large: %s (%d bytes; limit %d bytes)", path, tooLarge.size, tooLarge.max)
	case errors.Is(err, syscall.EISDIR):
		return Failure("is a directory: %s", path)
	case errors.Is(err, syscall.ENOTDIR):
		return Failure("not a directory: %s", path)
	default:
		return Failure("%v", err)
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func lineCount(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(strings.TrimSuffix(text, "\n"), "\n") + 1
}

func isBinary(head []byte) bool {
	return bytes.IndexByte(head, 0) >= 0
}

func walkFiles(ctx context.Context, root string) ([]string, error) {
	files := make(chan *gocodewalker.File, 256)
	walk := gocodewalker.NewFileWalker(root, files)
	walk.IncludeHidden = true
	walk.ExcludeDirectory = []string{".git"}
	done := make(chan error, 1)
	go func() { done <- walk.Start() }()
	var paths []string
	for file := range files {
		if ctx.Err() != nil {
			walk.Terminate()
			continue
		}
		paths = append(paths, file.Location)
	}
	err := <-done
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil && !errors.Is(err, gocodewalker.ErrTerminateWalk) {
		return nil, err
	}
	slices.Sort(paths)
	return paths, nil
}

func relative(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

func subject(pattern, path string) string {
	if path == "" {
		return pattern
	}
	return pattern + " in " + path
}

func displayPath(path string) string {
	if path == "" {
		return "."
	}
	return path
}

func capped(items []string, limit int, empty, one, many string) Result {
	total := len(items)
	if total == 0 {
		return Result{Text: empty, Summary: plural(0, one, many)}
	}
	text := strings.Join(items[:min(total, limit)], "\n")
	if total > limit {
		text += fmt.Sprintf("\n\n[truncated: %d of %d %s]", limit, total, many)
	}
	return Result{Text: text, Summary: plural(total, one, many)}
}
