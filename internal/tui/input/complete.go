package input

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	completionLimit = 8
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

// SetCwd sets the base directory used for relative path completion and drops
// cached listings, so setting the same directory again forces a fresh read.
func (m *Model) SetCwd(dir string) {
	if dir != m.cwd {
		m.comp = completionState{}
	}
	m.cwd = dir
	if m.compCache != nil {
		m.compCache.clear()
	}
}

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
	return copyCompletions(matches)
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
//
// Nothing here touches the filesystem when the token and cwd are unchanged:
// the last query is memoized, and directory listings are served from a
// bounded TTL cache. Only a token that needs a new directory or an expired
// entry reads from disk, and only symlinks matching the prefix are stat'ed.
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

	cwd := m.workingDir()
	cache := m.completionCache()
	if cached, pathLike, hit := cache.memoize(cwd, token); hit {
		return start, token, cached, pathLike
	}
	scanned, pathLike := m.scanCompletion(cwd, token)
	cache.remember(cwd, token, scanned, pathLike)
	return start, token, scanned, pathLike
}

// scanCompletion resolves the token's directory and ranks the matching entries.
func (m *Model) scanCompletion(cwd, token string) ([]Completion, bool) {
	raw := token
	at := strings.HasPrefix(raw, "@")
	if at {
		raw = raw[1:]
	}
	dirPart, base := "", raw
	if index := strings.LastIndex(raw, "/"); index >= 0 {
		dirPart, base = raw[:index+1], raw[index+1:]
	}

	scanDir := cwd
	switch {
	case dirPart == "":
	case strings.HasPrefix(dirPart, "~/"):
		home := m.homeDir()
		if home == "" {
			return nil, true
		}
		scanDir = filepath.Join(home, dirPart[2:])
	case filepath.IsAbs(dirPart):
		scanDir = dirPart
	default:
		scanDir = filepath.Join(cwd, dirPart)
	}

	entries, err := m.completionCache().entries(filepath.Clean(scanDir))
	if err != nil {
		return nil, true
	}
	showHidden := strings.HasPrefix(base, ".")
	ranked := make([]rankedCompletion, 0, completionLimit)
	for index := range entries {
		entry := &entries[index]
		name := entry.name
		if strings.HasPrefix(name, ".") && !showHidden {
			continue
		}
		if !strings.HasPrefix(name, base) {
			continue
		}
		isDir := entry.dir(scanDir)
		ranked = insertCompletion(ranked, name, isDir)
	}
	if len(ranked) == 0 {
		return nil, true
	}
	matches := make([]Completion, len(ranked))
	for i, item := range ranked {
		path := dirPart + strings.TrimSuffix(item.display, "/")
		if item.isDir {
			path += "/"
		}
		if at {
			path = "@" + path
		}
		matches[i] = Completion{Path: path, Name: item.display, IsDir: item.isDir}
	}
	return matches, true
}

// rankedCompletion carries the sort key of a candidate while the best eight
// are collected, so no full listing is sorted and no path string is built per
// entry.
type rankedCompletion struct {
	lower   string
	display string
	isDir   bool
}

// insertCompletion keeps ranked ordered case-insensitively by display name and
// bounded to completionLimit entries.
func insertCompletion(ranked []rankedCompletion, name string, isDir bool) []rankedCompletion {
	display := name
	if isDir {
		display += "/"
	}
	lower := strings.ToLower(display)
	index := len(ranked)
	for i := range ranked {
		if lower < ranked[i].lower || (lower == ranked[i].lower && display < ranked[i].display) {
			index = i
			break
		}
	}
	if index >= completionLimit {
		return ranked
	}
	if len(ranked) < completionLimit {
		ranked = append(ranked, rankedCompletion{})
	}
	copy(ranked[index+1:], ranked[index:])
	ranked[index] = rankedCompletion{lower: lower, display: display, isDir: isDir}
	return ranked
}

// workingDir returns the completion base directory, resolving and caching the
// process cwd for models that were not created by New.
func (m *Model) workingDir() string {
	if m.cwd == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return ""
		}
		m.cwd = cwd
	}
	return m.cwd
}

// homeDir resolves the home directory on first use and caches it. A failure is
// not cached, so a later attempt can still succeed.
func (m *Model) homeDir() string {
	if !m.homeSet {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		m.home, m.homeSet = home, true
	}
	return m.home
}

// completionCache returns the model's directory cache, creating it for models
// that were not built by New.
func (m *Model) completionCache() *dirCache {
	if m.compCache == nil {
		m.compCache = newDirCache()
	}
	return m.compCache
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
