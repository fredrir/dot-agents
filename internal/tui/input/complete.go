package input

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fredrir/dot-agents/internal/paths"
)

const (
	// completionLimit is the number of candidates offered at a time.
	completionLimit = 8
	// completionMatchLimit bounds how many directory matches one scan
	// collects before ranking them. A scan of a huge directory can therefore
	// stop early while still choosing the best eight names it has seen.
	completionMatchLimit = 32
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

// completionState remembers the token under the cursor and its candidates.
// Offsets are byte offsets into the composer value; the token may extend past
// the cursor, and accepting a candidate replaces all of it.
type completionState struct {
	open       bool
	tokenStart int
	tokenEnd   int
	token      string
	matches    []Completion
	cycle      int
	cycling    bool
	appliedEnd int
}

// lineIndex caches the composer value and the byte bounds of the logical line
// the cursor was last on. Completion therefore costs O(current line) per
// cursor movement instead of converting the whole value to runes and splitting
// it into lines.
//
// The value is only refreshed by mutation paths that already materialize it
// (key edits, paste, SetValue), so completion adds no full reads. The line
// bounds survive within-line edits and cursor moves on the same line; a row
// change or a programmatic replacement drops them, and the next query rescans
// from the start of the value without allocating.
type lineIndex struct {
	value   string
	valid   bool
	bounded bool
	row     int
	start   int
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

// Completions returns up to eight candidates for the token under the cursor.
// Candidates are files and directories whose name starts with the token's
// basename. Hidden entries are only offered when the basename starts with '.',
// and non-path tokens (bare words, URLs, user@host addresses) have none.
func (m *Model) Completions() []Completion {
	if m.comp.open {
		return copyCompletions(m.comp.matches)
	}
	_, _, _, matches, ok := m.computeCompletion()
	if !ok {
		return nil
	}
	return copyCompletions(matches)
}

// CompletionOpen reports whether path completion is active. It opens while
// editing a path-like token that has candidates, and closes on space, newline,
// escape, a non-path edit or when nothing matches.
func (m *Model) CompletionOpen() bool { return m.comp.open }

// CloseCompletion dismisses the completion state.
func (m *Model) CloseCompletion() { m.comp = completionState{} }

// AcceptCompletion replaces the token under the cursor with
// Completions()[index]. A directory candidate stays open at the next level; a
// file candidate closes the state. It reports whether index was valid.
func (m *Model) AcceptCompletion(index int) bool {
	start, end, matches := m.completionSelection()
	if index < 0 || index >= len(matches) {
		return false
	}
	candidate := matches[index]
	m.replaceToken(start, end, candidate.Path)
	return m.finishSingle(candidate)
}

// Complete applies the longest common prefix of the current candidates. When
// no further prefix can be added and several candidates share the token, it
// applies them one at a time, cycling on repeated tab presses.
//
// The whole token under the cursor is replaced, not just the part before it,
// so completing in the middle of a token never leaves a duplicate suffix.
func (m *Model) Complete() bool {
	if m.comp.open && m.comp.cycling && len(m.comp.matches) > 0 {
		if offset, ok := m.cursorByte(); ok && offset == m.comp.appliedEnd {
			return m.cycleCompletion()
		}
	}

	start, end, token, matches, ok := m.computeCompletion()
	if !ok || len(matches) == 0 {
		m.comp = completionState{}
		return false
	}
	m.comp = completionState{open: true, tokenStart: start, tokenEnd: end, token: token, matches: matches}

	common := longestCommonPrefix(matches)
	if utf8.RuneCountInString(common) > utf8.RuneCountInString(token) {
		m.replaceToken(start, end, common)
		if len(matches) == 1 && common == matches[0].Path {
			return m.finishSingle(matches[0])
		}
		m.refreshCompletion()
		return true
	}
	if len(matches) == 1 {
		m.replaceToken(start, end, matches[0].Path)
		return m.finishSingle(matches[0])
	}

	first := matches[0]
	m.replaceToken(start, end, first.Path)
	applied := start + len(first.Path)
	m.comp = completionState{
		open: true, tokenStart: start, tokenEnd: applied, token: first.Path, matches: matches,
		cycling: true, cycle: 1, appliedEnd: applied,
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
	m.comp.appliedEnd = m.comp.tokenStart + len(candidate.Path)
	m.comp.tokenEnd = m.comp.appliedEnd
	m.comp.cycle = (next + 1) % n
	return true
}

// finishSingle leaves directories open for the next path segment and closes
// file completions.
func (m *Model) finishSingle(candidate Completion) bool {
	if candidate.IsDir {
		m.refreshCompletion()
	} else {
		m.comp = completionState{}
	}
	return true
}

// completionSelection returns the range to replace and the candidate list for
// the current state, falling back to a fresh scan.
func (m *Model) completionSelection() (start, end int, matches []Completion) {
	if m.comp.open && len(m.comp.matches) > 0 {
		end := m.comp.tokenEnd
		if m.comp.cycling {
			end = m.comp.appliedEnd
		}
		return m.comp.tokenStart, end, m.comp.matches
	}
	start, end, _, matches, ok := m.computeCompletion()
	if !ok || len(matches) == 0 {
		return 0, 0, nil
	}
	return start, end, matches
}

// refreshCompletion recomputes the state after an edit or cursor movement.
func (m *Model) refreshCompletion() {
	start, end, token, matches, ok := m.computeCompletion()
	if !ok || len(matches) == 0 {
		m.comp = completionState{}
		return
	}
	if m.comp.open && m.comp.token == token && m.comp.tokenStart == start {
		m.comp.tokenEnd = end
		m.comp.matches = matches
		return
	}
	m.comp = completionState{open: true, tokenStart: start, tokenEnd: end, token: token, matches: matches}
}

// computeCompletion parses the token under the cursor. start and end are byte
// offsets of the whole token in the composer value: the token can continue
// past the cursor, and accepting a candidate replaces all of it. ok reports
// whether the token is path-like, even when the directory has no matches or
// cannot be read.
//
// Token extraction only touches the current line, using the cached line bounds
// (see lineIndex). Nothing here touches the filesystem until the token and cwd
// differ from the memoized query; directory listings are then served from a
// bounded TTL cache. Only a token that needs a new directory or an expired
// entry reads from disk, and only symlinks matching the prefix are stat'ed.
func (m *Model) computeCompletion() (start, end int, token string, matches []Completion, ok bool) {
	_, lineStart, lineEnd, valid := m.cursorLine()
	if !valid {
		return 0, 0, "", nil, false
	}
	line := m.line.value[lineStart:lineEnd]
	cursor := runeColumnByte(line, m.area.Column())

	tokenStart, tokenEnd := cursor, cursor
	for tokenStart > 0 {
		r, size := utf8.DecodeLastRuneInString(line[:tokenStart])
		if unicode.IsSpace(r) {
			break
		}
		tokenStart -= size
	}
	for tokenEnd < len(line) {
		r, size := utf8.DecodeRuneInString(line[tokenEnd:])
		if unicode.IsSpace(r) {
			break
		}
		tokenEnd += size
	}
	token = line[tokenStart:cursor]
	if !pathToken(token) {
		return 0, 0, "", nil, false
	}

	start, end = lineStart+tokenStart, lineStart+tokenEnd
	cwd := m.workingDir()
	cache := m.completionCache()
	if cached, pathLike, hit := cache.memoize(cwd, token); hit {
		return start, end, token, cached, pathLike
	}
	scanned := m.scanCompletion(cwd, token)
	cache.remember(cwd, token, scanned, true)
	return start, end, token, scanned, true
}

// pathToken reports whether a token should be completed as a filesystem path.
// A leading '@' opts in explicitly and is kept in the inserted text; other
// tokens must look like paths: a slash (including "./", "../" and absolute
// paths) or a bare "~". Bare words are left alone, and URLs plus user@host
// forms are rejected so typing an address never opens completion.
func pathToken(token string) bool {
	if token == "" || strings.Contains(token, "://") {
		return false
	}
	if strings.HasPrefix(token, "@") {
		return true
	}
	slash := strings.IndexByte(token, '/')
	if os.PathSeparator == '\\' {
		slash = strings.IndexAny(token, `/\`)
	}
	if at := strings.IndexByte(token, '@'); at >= 0 && (slash < 0 || at < slash) {
		return false
	}
	return slash >= 0 || token == "~" || strings.HasPrefix(token, `~\`) || strings.HasPrefix(token, `~\`)
}

// scanCompletion resolves the token's directory and ranks the matching
// entries. The token is already known to be path-like, so a failure to read
// the directory is simply an empty candidate list.
func (m *Model) scanCompletion(cwd, token string) []Completion {
	raw := token
	at := strings.HasPrefix(raw, "@")
	if at {
		raw = raw[1:]
	}

	scanDir, displayDir, base := cwd, "", raw
	switch {
	case raw == "~":
		home := m.homeDir()
		if home == "" {
			return nil
		}
		scanDir, displayDir, base = home, "~/", ""
	case strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`):
		home := m.homeDir()
		if home == "" {
			return nil
		}
		rest := raw[2:]
		if index := strings.LastIndexAny(rest, `/\`); index >= 0 {
			displayDir, base = "~/"+rest[:index+1], rest[index+1:]
			scanDir = filepath.Join(home, fromSlash(rest[:index+1]))
		} else {
			displayDir, base = "~/", rest
			scanDir = home
		}
	case strings.HasPrefix(raw, "~"):
		// ~user[/...]: complete below the named user's home directory.
		separator := strings.IndexAny(raw, `/\`)
		if separator < 0 {
			return nil
		}
		home, err := paths.ExpandHome(raw[:separator])
		if err != nil || home == raw[:separator] {
			return nil
		}
		rest := raw[separator+1:]
		displayDir, base = raw[:separator+1], rest
		if index := strings.LastIndexAny(rest, `/\`); index >= 0 {
			displayDir, base = raw[:separator+1]+rest[:index+1], rest[index+1:]
			rest = rest[:index+1]
		}
		scanDir = filepath.Join(home, fromSlash(rest))
	default:
		if index := strings.LastIndexByte(raw, '/'); index >= 0 {
			displayDir, base = raw[:index+1], raw[index+1:]
			if filepath.IsAbs(displayDir) {
				scanDir = displayDir
			} else {
				scanDir = filepath.Join(cwd, displayDir)
			}
		}
	}

	showHidden := strings.HasPrefix(base, ".")
	entries, err := m.completionCache().match(filepath.Clean(scanDir), base, showHidden, completionMatchLimit)
	if err != nil || len(entries) == 0 {
		return nil
	}
	ranked := make([]rankedCompletion, 0, min(len(entries), completionLimit))
	for _, entry := range entries {
		ranked = insertCompletion(ranked, entry.name, entry.dir(scanDir))
	}
	matches := make([]Completion, len(ranked))
	for i, item := range ranked {
		path := displayDir + strings.TrimSuffix(item.display, "/")
		if item.isDir {
			path += "/"
		}
		if at {
			path = "@" + path
		}
		matches[i] = Completion{Path: path, Name: item.display, IsDir: item.isDir}
	}
	return matches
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

// fromSlash normalizes both slash kinds for filepath.Join: a tilde path is
// typed by the user, and Windows accepts "\\" while Unix configs commonly use
// "/". It must stay separate from filepath.FromSlash, which only maps "/" to
// the platform separator.
func fromSlash(path string) string {
	return filepath.FromSlash(strings.ReplaceAll(path, `\`, "/"))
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

// replaceToken replaces the byte range [start,end) of the composer value as
// one undoable edit and places the cursor after the replacement. Accepting a
// completion therefore costs one SetValue instead of rebuilding the whole
// value twice around a rune conversion.
func (m *Model) replaceToken(start, end int, replacement string) {
	row, lineStart, _, ok := m.cursorLine()
	value := m.line.value
	start = clamp(start, 0, len(value))
	end = clamp(end, start, len(value))
	before := m.snapshot()
	next := value[:start] + replacement + value[end:]
	m.setAreaValue(next)
	if !ok || start < lineStart || strings.ContainsRune(replacement, '\n') {
		m.area.MoveToEnd()
		m.setCursorOffset(utf8.RuneCountInString(next[:start]) + utf8.RuneCountInString(replacement))
	} else {
		// The replacement sits inside the current line and contains no
		// newline, so the line keeps its start and only the cursor moves.
		col := utf8.RuneCountInString(next[lineStart:start]) + utf8.RuneCountInString(replacement)
		m.setCursorRowColumn(row, col)
	}
	// SetValue sanitizes input, so a candidate name carrying control
	// characters can make the stored value differ from next; only trust the
	// known line bounds when it did not.
	if actual := m.area.Value(); actual == next && !strings.ContainsRune(replacement, '\n') && ok && start >= lineStart {
		m.line = lineIndex{value: next, valid: true, bounded: true, row: row, start: lineStart}
	}
	m.pushUndo(before)
	m.redo = nil
	m.lastKind = editNone
	// Completion is an edit, not a new draft: keep the saved pre-history
	// draft so Down still restores it while browsing history.
	m.keepBrowsing()
}

// invalidateLine drops the cached value and line bounds together with the
// memoized query. The memo's token is a substring of the old value, so keeping
// it after a programmatic replacement would retain that value; the next query
// rescans instead.
func (m *Model) invalidateLine() {
	m.line = lineIndex{}
	if m.compCache != nil {
		m.compCache.last = completionMemo{}
	}
}

// noteEditValue records the value a text edit already materialized. The line
// bounds survive an edit that started at the cursor and stayed on the same
// row (the common typing case); anything else drops them so the next query
// rescans from the value start without allocating.
func (m *Model) noteEditValue(value string, oldRow int, hadSelection bool) {
	line := &m.line
	keep := line.valid && line.bounded && !hadSelection && line.row == oldRow && m.area.Line() == oldRow
	line.value, line.valid = value, true
	if !keep {
		line.bounded = false
	}
}

// cursorLine returns the logical row and byte bounds of the line under the
// cursor, refreshing the cached value if a mutation path did not.
func (m *Model) cursorLine() (row, start, end int, ok bool) {
	line := &m.line
	if !line.valid {
		line.value, line.valid, line.bounded = m.area.Value(), true, false
	}
	row = m.area.Line()
	if row < 0 {
		return 0, 0, 0, false
	}
	if line.bounded && line.row != row {
		var walked bool
		start, walked = walkLine(line.value, line.start, line.row, row)
		if walked {
			line.row, line.start = row, start
		} else {
			line.bounded = false
		}
	}
	if !line.bounded {
		start, ok = lineStartOf(line.value, row)
		if !ok {
			return 0, 0, 0, false
		}
		line.row, line.start, line.bounded = row, start, true
	}
	return row, line.start, lineEndOf(line.value, line.start), true
}

// cursorByte returns the cursor's byte offset in the value.
func (m *Model) cursorByte() (int, bool) {
	_, start, end, ok := m.cursorLine()
	if !ok {
		return 0, false
	}
	return start + runeColumnByte(m.line.value[start:end], m.area.Column()), true
}

// walkLine moves a line start from one logical row to another without
// rescanning earlier lines. from must be the byte start of fromRow.
func walkLine(value string, from, fromRow, toRow int) (int, bool) {
	switch {
	case toRow > fromRow:
		position := from
		for range toRow - fromRow {
			index := strings.IndexByte(value[position:], '\n')
			if index < 0 {
				return 0, false
			}
			position += index + 1
		}
		return position, true
	case toRow < fromRow:
		position := from
		for remaining := fromRow - toRow; remaining > 0; remaining-- {
			if position <= 0 {
				return 0, false
			}
			index := strings.LastIndexByte(value[:position-1], '\n')
			if index < 0 {
				if remaining == 1 {
					return 0, true
				}
				return 0, false
			}
			position = index + 1
		}
		return position, true
	default:
		return from, true
	}
}

// lineStartOf returns the byte offset where row starts, scanning newlines.
func lineStartOf(value string, row int) (int, bool) {
	position := 0
	for range row {
		index := strings.IndexByte(value[position:], '\n')
		if index < 0 {
			return 0, false
		}
		position += index + 1
	}
	if position > len(value) {
		return 0, false
	}
	return position, true
}

// lineEndOf returns the byte offset just past the line starting at start.
func lineEndOf(value string, start int) int {
	if index := strings.IndexByte(value[start:], '\n'); index >= 0 {
		return start + index
	}
	return len(value)
}

// runeColumnByte converts a rune column within line to a byte offset.
func runeColumnByte(line string, column int) int {
	position := 0
	for range column {
		if position >= len(line) {
			return len(line)
		}
		_, size := utf8.DecodeRuneInString(line[position:])
		position += size
	}
	return position
}
