package input

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	completionLimit = 8
	// completionScanLimit bounds how many directory entries are inspected for
	// one completion request. Huge directories never block typing.
	completionScanLimit = 512
)

// Completion is one file-path completion candidate.
//
// Path is the text inserted in place of the token (including any '@' or '~/'
// prefix). Name is the display name; directories end in '/'. IsDir reports
// whether the candidate is a directory.
type Completion struct {
	Path  string
	Name  string
	IsDir bool
}

type completionState struct {
	open       bool
	tokenStart int
	token      string
	matches    []Completion
	cycle      int
	cycling    bool
	appliedEnd int
}

// SetCwd sets the base directory used for relative path completion.
func (m *Model) SetCwd(dir string) { m.cwd = dir }

// Cwd reports the completion base directory.
func (m *Model) Cwd() string { return m.cwd }

// Completions returns up to eight candidates for the token before the cursor.
// Candidates are files and directories whose name starts with the token's
// basename. Hidden entries are only offered when the basename starts with '.'.
func (m *Model) Completions() []Completion {
	if m.comp.open {
		return copyCompletions(m.comp.matches)
	}
	_, _, matches, ok := m.computeCompletion()
	if !ok {
		return nil
	}
	return matches
}

// CompletionOpen reports whether path completion is active. It opens while
// editing a path-like token and closes on space, newline, escape or a
// non-path edit.
func (m *Model) CompletionOpen() bool { return m.comp.open }

// CloseCompletion dismisses the completion state.
func (m *Model) CloseCompletion() { m.comp = completionState{} }

// AcceptCompletion inserts Completions()[index]. Directory candidates stay
// open at the next level; file candidates close the state. It reports whether
// index was valid.
func (m *Model) AcceptCompletion(index int) bool {
	start, end, matches := m.completionSelection()
	if index < 0 || index >= len(matches) {
		return false
	}
	candidate := matches[index]
	m.replaceToken(start, end, candidate.Path)
	if candidate.IsDir {
		m.refreshCompletion()
		m.comp.open = true
	} else {
		m.comp = completionState{}
	}
	return true
}

// Complete applies the longest common prefix of the current candidates. When
// no further prefix can be added and several candidates share the token, it
// applies them one at a time, cycling on repeated tab presses.
func (m *Model) Complete() bool {
	if m.comp.open && m.comp.cycling && len(m.comp.matches) > 0 &&
		m.cursorOffset() == m.comp.appliedEnd {
		return m.cycleCompletion()
	}

	start, token, matches, ok := m.computeCompletion()
	if !ok {
		m.comp = completionState{}
		return false
	}
	m.comp = completionState{open: true, tokenStart: start, token: token, matches: matches}
	if len(matches) == 0 {
		return false
	}

	common := longestCommonPrefix(matches)
	if utf8.RuneCountInString(common) > utf8.RuneCountInString(token) {
		m.replaceToken(start, m.cursorOffset(), common)
		if len(matches) == 1 && common == matches[0].Path {
			return m.finishSingle(matches[0])
		}
		m.refreshCompletion()
		m.comp.open = true
		return true
	}
	if len(matches) == 1 {
		return m.acceptAt(start, m.cursorOffset(), matches[0])
	}

	first := matches[0]
	m.replaceToken(start, m.cursorOffset(), first.Path)
	m.comp = completionState{
		open: true, tokenStart: start, token: token, matches: matches,
		cycling: true, cycle: 1, appliedEnd: start + utf8.RuneCountInString(first.Path),
	}
	return true
}

func (m *Model) cycleCompletion() bool {
	n := len(m.comp.matches)
	if n == 0 {
		return false
	}
	next := m.comp.cycle % n
	candidate := m.comp.matches[next]
	m.replaceToken(m.comp.tokenStart, m.comp.appliedEnd, candidate.Path)
	m.comp.open = true
	m.comp.cycling = true
	m.comp.appliedEnd = m.comp.tokenStart + utf8.RuneCountInString(candidate.Path)
	m.comp.cycle = (next + 1) % n
	return true
}

func (m *Model) acceptAt(start, end int, candidate Completion) bool {
	m.replaceToken(start, end, candidate.Path)
	return m.finishSingle(candidate)
}

// finishSingle leaves directories open for the next path segment and closes
// file completions.
func (m *Model) finishSingle(candidate Completion) bool {
	if candidate.IsDir {
		m.refreshCompletion()
		m.comp.open = true
	} else {
		m.comp = completionState{}
	}
	return true
}

// completionSelection returns the range to replace and the candidate list for
// the current state, falling back to a fresh scan.
func (m *Model) completionSelection() (start, end int, matches []Completion) {
	if m.comp.open {
		start = m.comp.tokenStart
		end = m.cursorOffset()
		if m.comp.cycling {
			end = m.comp.appliedEnd
		}
		if len(m.comp.matches) > 0 {
			return start, end, m.comp.matches
		}
	}
	start, _, matches, ok := m.computeCompletion()
	if !ok {
		return 0, 0, nil
	}
	return start, m.cursorOffset(), matches
}

// refreshCompletion recomputes the state after an edit or cursor movement.
func (m *Model) refreshCompletion() {
	start, token, matches, ok := m.computeCompletion()
	if !ok {
		m.comp = completionState{}
		return
	}
	if m.comp.open && m.comp.token == token && m.comp.tokenStart == start {
		m.comp.matches = matches
		return
	}
	m.comp = completionState{open: true, tokenStart: start, token: token, matches: matches}
}

// computeCompletion parses the token before the cursor. ok reports whether the
// token is path-like, even when the directory has no matches or cannot be read.
func (m *Model) computeCompletion() (start int, token string, matches []Completion, ok bool) {
	runes := []rune(m.area.Value())
	offset := clamp(m.cursorOffset(), 0, len(runes))
	start = offset
	for start > 0 && !unicode.IsSpace(runes[start-1]) {
		start--
	}
	token = string(runes[start:offset])
	if token == "" || (!strings.HasPrefix(token, "@") && !strings.Contains(token, "/")) {
		return 0, "", nil, false
	}

	raw := token
	at := strings.HasPrefix(raw, "@")
	if at {
		raw = raw[1:]
	}
	dirPart, base := "", raw
	if index := strings.LastIndex(raw, "/"); index >= 0 {
		dirPart, base = raw[:index+1], raw[index+1:]
	}

	cwd := m.cwd
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	scanDir := cwd
	switch {
	case dirPart == "":
		scanDir = cwd
	case strings.HasPrefix(dirPart, "~/"):
		home, err := os.UserHomeDir()
		if err != nil {
			return start, token, nil, true
		}
		scanDir = filepath.Join(home, dirPart[2:])
	case filepath.IsAbs(dirPart):
		scanDir = dirPart
	default:
		scanDir = filepath.Join(cwd, dirPart)
	}

	entries, err := readDirLimited(scanDir, completionScanLimit)
	if err != nil {
		return start, token, nil, true
	}
	showHidden := strings.HasPrefix(base, ".")
	for _, entry := range entries {
		name := entry.Name()
		if name == ".git" || name == "node_modules" {
			continue
		}
		if strings.HasPrefix(name, ".") && !showHidden {
			continue
		}
		if !strings.HasPrefix(name, base) {
			continue
		}
		isDir := entry.IsDir()
		if !isDir && entry.Type()&os.ModeSymlink != 0 {
			if info, statErr := os.Stat(filepath.Join(scanDir, name)); statErr == nil {
				isDir = info.IsDir()
			}
		}
		path := dirPart + name
		display := name
		if isDir {
			path += "/"
			display += "/"
		}
		if at {
			path = "@" + path
		}
		matches = append(matches, Completion{Path: path, Name: display, IsDir: isDir})
	}

	sort.SliceStable(matches, func(i, j int) bool {
		li, lj := strings.ToLower(matches[i].Name), strings.ToLower(matches[j].Name)
		if li != lj {
			return li < lj
		}
		return matches[i].Name < matches[j].Name
	})
	if len(matches) > completionLimit {
		matches = matches[:completionLimit]
	}
	return start, token, matches, true
}

// readDirLimited reads at most limit entries without materializing all of a
// huge directory.
func readDirLimited(dir string, limit int) ([]os.DirEntry, error) {
	file, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	entries := make([]os.DirEntry, 0, min(limit, 128))
	for len(entries) < limit {
		batch, readErr := file.ReadDir(min(128, limit-len(entries)))
		entries = append(entries, batch...)
		if readErr != nil {
			if errors.Is(readErr, io.EOF) || len(entries) > 0 {
				break
			}
			return nil, readErr
		}
		if len(batch) == 0 {
			break
		}
	}
	return entries, nil
}

func copyCompletions(items []Completion) []Completion {
	out := make([]Completion, len(items))
	copy(out, items)
	return out
}

func longestCommonPrefix(matches []Completion) string {
	if len(matches) == 0 {
		return ""
	}
	prefix := matches[0].Path
	for _, match := range matches[1:] {
		for !strings.HasPrefix(match.Path, prefix) {
			if prefix == "" {
				return ""
			}
			prefix = prefix[:len(prefix)-1]
		}
	}
	return prefix
}

// replaceToken replaces the rune range [start,end) as one undoable edit and
// places the cursor after the replacement.
func (m *Model) replaceToken(start, end int, replacement string) {
	runes := []rune(m.area.Value())
	start = clamp(start, 0, len(runes))
	end = clamp(end, start, len(runes))
	before := m.snapshot()
	next := string(runes[:start]) + replacement + string(runes[end:])
	m.setAreaValue(next)
	m.area.MoveToEnd()
	m.setCursorOffset(start + utf8.RuneCountInString(replacement))
	m.pushUndo(before)
	m.redo = nil
	m.lastKind = editNone
	m.recall, m.draft = -1, ""
}
