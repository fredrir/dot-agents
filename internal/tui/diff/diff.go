package diff

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/fredrir/dot-agents/internal/textsafe"
)

type Kind int

const (
	Context Kind = iota
	Add
	Del
	Hunk
	Header
	Meta
)

func (k Kind) String() string {
	switch k {
	case Context:
		return "context"
	case Add:
		return "add"
	case Del:
		return "del"
	case Hunk:
		return "hunk"
	case Header:
		return "header"
	case Meta:
		return "meta"
	}
	return "unknown"
}

type Line struct {
	Kind           Kind
	Text           string
	OldNo, NewNo   int
	HasOld, HasNew bool
}

type File struct {
	Path           string
	Lines          []Line
	Added, Removed int
	Hunks          int
}

func Parse(text string) File { return ParseWithPath(text, "") }

func ParseWithPath(text, fallback string) File {
	p := &parser{}
	lines := splitLines(text)
	if len(lines) > 0 {
		if m := editedRe.FindStringSubmatch(lines[0]); m != nil {
			p.toolPath = strings.TrimSpace(m[1])
			lines = lines[1:]
		}
	}
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	p.parse(lines)
	p.file.Path = textsafe.Sanitize(p.path(textsafe.Sanitize(fallback)))
	return p.file
}

var (
	editedRe = regexp.MustCompile(`^edited (.+?)(?: \(\d+ replacements?\))?$`)
	hunkRe   = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)
)

type parser struct {
	file File

	toolPath         string
	oldPath, newPath string
	gitOld, gitNew   string
	gitStyle         bool
	oldNull, newNull bool
}

type scan struct {
	inHunk           bool
	oldLeft, newLeft int
	oldNo, newNo     int
}

func splitLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	for i := range lines {
		lines[i] = textsafe.Sanitize(lines[i])
	}
	return lines
}

func (p *parser) parse(lines []string) {
	st := scan{}
	for _, line := range lines {
		if st.inHunk && st.oldLeft == 0 && st.newLeft == 0 {
			st.inHunk = false
		}
		if st.inHunk && p.hunkLine(line, &st) {
			continue
		}
		st.inHunk = false
		p.headerLine(line, &st)
	}
}

func (p *parser) hunkLine(line string, st *scan) bool {
	switch {
	case strings.HasPrefix(line, `\`):
		p.file.Lines = append(p.file.Lines, Line{Kind: Meta, Text: line})
		return true
	case line == "":
		if st.oldLeft <= 0 || st.newLeft <= 0 {
			return false
		}
		p.context("", st)
		return true
	case line[0] == ' ':
		if st.oldLeft <= 0 || st.newLeft <= 0 {
			return false
		}
		p.context(line[1:], st)
		return true
	case line[0] == '+':
		if st.newLeft <= 0 {
			return false
		}
		p.file.Added++
		p.file.Lines = append(p.file.Lines, Line{Kind: Add, Text: line[1:], NewNo: st.newNo, HasNew: true})
		st.newNo++
		st.newLeft--
		return true
	case line[0] == '-':
		if st.oldLeft <= 0 {
			return false
		}
		p.file.Removed++
		p.file.Lines = append(p.file.Lines, Line{Kind: Del, Text: line[1:], OldNo: st.oldNo, HasOld: true})
		st.oldNo++
		st.oldLeft--
		return true
	}
	return false
}

func (p *parser) context(text string, st *scan) {
	p.file.Lines = append(p.file.Lines, Line{
		Kind: Context, Text: text,
		OldNo: st.oldNo, NewNo: st.newNo, HasOld: true, HasNew: true,
	})
	st.oldNo++
	st.newNo++
	st.oldLeft--
	st.newLeft--
}

func (p *parser) headerLine(line string, st *scan) {
	switch {
	case strings.HasPrefix(line, "diff --git "):
		p.gitStyle = true
		if oldPath, newPath, ok := splitGitPaths(strings.TrimPrefix(line, "diff --git ")); ok {
			p.gitOld, p.gitNew = oldPath, newPath
		}
		p.header(line)
	case strings.HasPrefix(line, "diff --cc "), strings.HasPrefix(line, "diff --combined "):
		p.gitStyle = true
		p.header(line)
	case hasPrefix(line, "index ", "new file mode ", "deleted file mode ", "old mode ", "new mode ",
		"similarity index ", "dissimilarity index ", "GIT binary patch"):
		p.gitStyle = true
		p.header(line)
	case strings.HasPrefix(line, "rename from "), strings.HasPrefix(line, "copy from "):
		p.gitStyle = true
		p.header(line)
	case strings.HasPrefix(line, "rename to "):
		p.gitStyle = true
		p.newPath = cleanHeaderPath(strings.TrimPrefix(line, "rename to "))
		p.header(line)
	case strings.HasPrefix(line, "copy to "):
		p.gitStyle = true
		p.newPath = cleanHeaderPath(strings.TrimPrefix(line, "copy to "))
		p.header(line)
	case strings.HasPrefix(line, "Binary files "), strings.HasPrefix(line, "Binary file "):
		p.header(line)
	case strings.HasPrefix(line, "--- "):
		path := cleanHeaderPath(strings.TrimPrefix(line, "--- "))
		p.oldNull = path == "/dev/null"
		if !p.oldNull {
			p.oldPath = path
		}
		p.header(line)
	case strings.HasPrefix(line, "+++ "):
		path := cleanHeaderPath(strings.TrimPrefix(line, "+++ "))
		p.newNull = path == "/dev/null"
		if !p.newNull {
			p.newPath = path
		}
		p.header(line)
	case strings.HasPrefix(line, "@@"):
		if p.hunkHeader(line, st) {
			return
		}
		p.meta(line)
	case strings.HasPrefix(line, `\ `):
		p.meta(line)
	case strings.TrimSpace(line) == "":
	default:
		p.meta(line)
	}
}

func hasPrefix(line string, prefixes ...string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

func (p *parser) header(line string) {
	p.file.Lines = append(p.file.Lines, Line{Kind: Header, Text: line})
}

func (p *parser) meta(line string) {
	p.file.Lines = append(p.file.Lines, Line{Kind: Meta, Text: line})
}

func (p *parser) hunkHeader(line string, st *scan) bool {
	m := hunkRe.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	oldNo, _ := strconv.Atoi(m[1])
	newNo, _ := strconv.Atoi(m[3])
	oldCount, newCount := 1, 1
	if m[2] != "" {
		oldCount, _ = strconv.Atoi(m[2])
	}
	if m[4] != "" {
		newCount, _ = strconv.Atoi(m[4])
	}
	p.file.Hunks++
	p.file.Lines = append(p.file.Lines, Line{Kind: Hunk, Text: line})
	st.inHunk = true
	st.oldNo, st.newNo = oldNo, newNo
	st.oldLeft, st.newLeft = oldCount, newCount
	return true
}

func cleanHeaderPath(raw string) string {
	path := strings.TrimSpace(raw)
	if i := strings.IndexByte(path, '\t'); i >= 0 {
		path = strings.TrimSpace(path[:i])
	}
	if strings.HasPrefix(path, `"`) {
		if unquoted, err := strconv.Unquote(path); err == nil {
			path = unquoted
		}
	}
	return strings.TrimSpace(path)
}

func splitGitPaths(raw string) (string, string, bool) {
	oldPath, rest, ok := firstPath(strings.TrimSpace(raw))
	if !ok {
		return "", "", false
	}
	newPath, _, ok := firstPath(strings.TrimSpace(rest))
	if !ok {
		return "", "", false
	}
	return cleanHeaderPath(oldPath), cleanHeaderPath(newPath), true
}

func firstPath(s string) (path, rest string, ok bool) {
	if s == "" {
		return "", "", false
	}
	if s[0] != '"' {
		if i := strings.IndexByte(s, ' '); i >= 0 {
			return s[:i], s[i+1:], true
		}
		return s, "", true
	}
	escaped := false
	for i := 1; i < len(s); i++ {
		switch {
		case escaped:
			escaped = false
		case s[i] == '\\':
			escaped = true
		case s[i] == '"':
			return s[:i+1], s[i+1:], true
		}
	}
	return "", "", false
}

func (p *parser) path(fallback string) string {
	if p.toolPath != "" {
		return p.toolPath
	}
	if p.newPath != "" {
		return p.cleanPath(p.newPath, p.oldPath)
	}
	if p.oldPath != "" {
		return p.cleanPath(p.oldPath, p.newPath)
	}
	if p.gitNew != "" {
		return p.cleanPath(p.gitNew, p.gitOld)
	}
	if p.gitOld != "" {
		return p.cleanPath(p.gitOld, "")
	}
	return fallback
}

func (p *parser) cleanPath(path, other string) string {
	if path == "" || path == "/dev/null" {
		return ""
	}
	if p.gitStyle {
		return stripABPrefix(path)
	}
	if p.oldNull || p.newNull {
		return stripABPrefix(path)
	}
	if other != "" && stripABPrefix(other) == stripABPrefix(path) &&
		(hasABPrefix(path) || hasABPrefix(other)) {
		return stripABPrefix(path)
	}
	return path
}

func hasABPrefix(path string) bool {
	return strings.HasPrefix(path, "a/") || strings.HasPrefix(path, "b/")
}

func stripABPrefix(path string) string {
	if hasABPrefix(path) {
		return path[2:]
	}
	return path
}
