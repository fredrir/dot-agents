package spill

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fredrir/dot-agents/instructions"
)

const (
	DefaultMaxBytes = 50 * 1024
	DefaultMaxLines = 2000

	maxLabelRunes = 48
)

type Spiller struct {
	dir      string
	maxBytes int
	maxLines int
}

type Result struct {
	Text      string
	Truncated bool
	Path      string
}

func New(dir string, maxBytes, maxLines int) *Spiller {
	return &Spiller{dir: dir, maxBytes: maxBytes, maxLines: maxLines}
}

func (s *Spiller) Cap(label, text string) (Result, error) {
	head, keptLines, totalLines := s.head(text)
	if len(head) == len(text) {
		return Result{Text: text}, nil
	}
	path, err := s.write(label, text)
	if err != nil {
		return Result{}, err
	}
	notice := instructions.Render("tool.spill.truncated", map[string]any{
		"KeptLines":  keptLines,
		"TotalLines": totalLines,
		"KeptBytes":  len(head),
		"TotalBytes": len(text),
		"Path":       path,
	})
	return Result{Text: head + "\n\n" + notice, Truncated: true, Path: path}, nil
}

func (s *Spiller) head(text string) (string, int, int) {
	totalLines := strings.Count(text, "\n") + 1
	end, lines := 0, 0
	for end < len(text) && lines < s.maxLines {
		next := strings.IndexByte(text[end:], '\n')
		lineEnd := len(text)
		if next >= 0 {
			lineEnd = end + next + 1
		}
		if lineEnd > s.maxBytes {
			end = truncateRunes(text, s.maxBytes)
			lines++
			break
		}
		end = lineEnd
		lines++
	}
	return strings.TrimRight(text[:end], "\n"), lines, totalLines
}

func truncateRunes(text string, limit int) int {
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return limit
}

func (s *Spiller) write(label, text string) (string, error) {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return "", fmt.Errorf("create spill dir: %w", err)
	}
	file, err := os.CreateTemp(s.dir, sanitize(label)+"-*.md")
	if err != nil {
		return "", fmt.Errorf("create spill file: %w", err)
	}
	_, writeErr := file.WriteString(text)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		return "", fmt.Errorf("write spill file: %w", errors.Join(writeErr, closeErr))
	}
	return file.Name(), nil
}

func sanitize(label string) string {
	var b strings.Builder
	underscore := false
	runes := 0
	for _, r := range label {
		if runes >= maxLabelRunes {
			break
		}
		switch {
		case r < 0x20 || r == 0x7f || unicode.IsSpace(r):
		case strings.ContainsRune(`/\:*?"<>|`, r):
		case !utf8.ValidRune(r):
		default:
			b.WriteRune(r)
			underscore = false
			runes++
			continue
		}
		if !underscore {
			b.WriteByte('_')
			underscore = true
			runes++
		}
	}
	name := strings.Trim(b.String(), "._")
	if name == "" {
		return "output"
	}
	return name
}
