// Package diff parses unified diffs and renders them for the transcript and
// output viewer.
//
// The parser understands plain unified diffs ("--- path", "+++ path", "@@"
// hunks), git-style headers ("diff --git", "index", mode/rename metadata) and
// the output of the edit tool, which starts with "edited <path>" followed by a
// blank line and a unified diff.
package diff

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/fredrir/dot-agents/internal/textsafe"
)

// Kind classifies a line of a diff.
type Kind int

const (
	// Context is an unchanged line inside a hunk.
	Context Kind = iota
	// Add is a line added by the change.
	Add
	// Del is a line removed by the change.
	Del
	// Hunk is an "@@ -a,b +c,d @@" header.
	Hunk
	// Header is file-level metadata: "diff --git", "index", "---", "+++", mode
	// changes and rename/copy information.
	Header
	// Meta is a non-diff note such as "\ No newline at end of file".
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

// Line is one parsed line. OldNo/NewNo are the old and new file line numbers;
// HasOld/HasNew report whether the corresponding number applies (deletions
// have no new number, additions have no old number).
type Line struct {
	Kind           Kind
	Text           string
	OldNo, NewNo   int
	HasOld, HasNew bool
}

// File is a single-file diff.
type File struct {
	Path           string
	Lines          []Line
	Added, Removed int
	Hunks          int
}

// Parse parses a diff with no fallback path.
func Parse(text string) File { return ParseWithPath(text, "") }

// ParseWithPath parses a diff. fallback is used as the path when the diff
// itself carries no usable path (for example a bare "@@" hunk).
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
	// p.path may unquote a git-style quoted path, which can turn a literal
	// "\x1b" back into an ESC byte. Sanitize the final path, not just the
	// fallback, so File.Path is always terminal-safe.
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
	// Escape sequences are removed before classification, so an injected CSI
	// cannot hide a leading "+", "-" or "+++" or leak into Line.Text. Newlines
	// were already split, so the number of lines is preserved.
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

// hunkLine consumes one line of a hunk body. It reports false when the line no
// longer belongs to the hunk, in which case the caller parses it as structure.
func (p *parser) hunkLine(line string, st *scan) bool {
	switch {
	case strings.HasPrefix(line, `\`):
		// "\ No newline at end of file" never counts towards hunk line counts.
		p.file.Lines = append(p.file.Lines, Line{Kind: Meta, Text: line})
		return true
	case line == "":
		// Some tools strip the leading space from blank context lines.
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
		// Blank separators between files carry no information.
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

// cleanHeaderPath removes a diff timestamp and unquotes git's quoted paths.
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

// splitGitPaths splits "a/foo b/foo" while respecting quoted paths.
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

// path picks the most useful name: the edit tool's own path, then the new file
// header, the old file header, the git header, and finally the fallback.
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
