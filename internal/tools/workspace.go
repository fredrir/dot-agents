package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/boyter/gocodewalker"

	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/spill"
)

const (
	maxLineRunes = 2000
	// defaultModelMaxBytes and defaultModelMaxLines bound one model-facing tool
	// result. Output beyond the cap is kept in the spill file when the
	// workspace has one, so the model can follow the path instead of losing it.
	defaultModelMaxBytes = 32 << 10
	defaultModelMaxLines = 1000
)

// resolve makes path absolute against the workspace cwd. A leading "~" (with
// "/" or the Windows "\") and a leading "~user" expand to the matching home
// directory; anything else is taken as written, so a missing file is reported
// with the path the caller typed.
func (ws Workspace) resolve(path string) string {
	if path == "" {
		path = "."
	}
	if expanded, err := paths.ExpandHome(path); err == nil {
		path = expanded
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(ws.Cwd, path)
	}
	return filepath.Clean(path)
}

func (ws Workspace) capOutput(label, text string) string {
	return ws.capOutputAt(label, text, defaultModelMaxBytes, defaultModelMaxLines)
}

// capOutputAt caps with explicit limits. The read tool keeps its documented
// 2000-line range while sharing the byte cap with the other tools.
func (ws Workspace) capOutputAt(label, text string, maxBytes, maxLines int) string {
	if ws.Spill != "" {
		capped, err := spill.New(ws.Spill, maxBytes, maxLines).Cap(label, text)
		if err == nil {
			return capped.Text
		}
	}
	return truncateAt(text, maxBytes, maxLines)
}

func truncateAt(text string, maxBytes, maxLines int) string {
	head := text
	if len(head) > maxBytes {
		head = strings.ToValidUTF8(head[:maxBytes], "")
	}
	if lines := strings.SplitAfterN(head, "\n", maxLines+1); len(lines) > maxLines {
		head = strings.Join(lines[:maxLines], "")
	}
	if len(head) == len(text) {
		return text
	}
	head = strings.TrimRight(head, "\n")
	return fmt.Sprintf("%s\n\n[truncated: %d of %d lines, %d of %d bytes]",
		head, lineCount(head), lineCount(text), len(head), len(text))
}

func truncateLine(line string) string { return truncateLineAt(line, maxLineRunes) }

// truncateLineAt bounds one output line at limit runes. Read lines keep the
// documented 2000-rune limit; grep matches use a much smaller pointer-sized one.
func truncateLineAt(line string, limit int) string {
	if utf8.RuneCountInString(line) <= limit {
		return line
	}
	return string([]rune(line)[:limit]) + "..."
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
