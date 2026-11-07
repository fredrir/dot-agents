package output

import (
	"bytes"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fredrir/dot-agents/internal/tui/find"
)

// search is the in-viewer search state. Matching is literal and case-insensitive, the way the
// search prompt presents it; hits store rune offsets into the ANSI-stripped line, so
// highlighting keeps using find.Highlight.
//
// The engine is incremental: when the query grows, only the lines that matched the previous
// (shorter) query are scanned; when it shrinks, a cached candidate set for that prefix is
// reused. Candidates are line indices, not spans, so the prefix cache stays small. A full scan
// happens only when a new query is unrelated to the previous one (or on the first keystroke).
type search struct {
	open      bool
	queryText string
	indexed   string // query text the current matches/candidates belong to

	matches    []searchMatch
	candidates []int // ascending source line indices with at least one match
	current    int

	levels       []searchLevel
	levelEntries int

	foldedQuery []byte
	lineBuf     []byte
	regexp      find.Query // compiled query, used to verify non-ASCII lines
}

// searchMatch is one hit. It is deliberately compact (find.Match carries a Text string the
// viewer never reads): a query such as a single common letter can have hundreds of thousands of
// hits, and the matches are rebuilt on every keystroke.
type searchMatch struct {
	line, start, end int32
}

// searchLevel caches the candidate lines of a query so backspacing (or retyping a prefix) does
// not rescan the buffer.
type searchLevel struct {
	text       string
	candidates []int
	current    int
}

const (
	searchLevelLimit  = 6
	searchLevelBudget = 1 << 18 // candidate entries kept across all cached levels
)

func (s *search) text() string { return s.queryText }

func (s *search) appendText(text string) {
	s.queryText += text
}

func (s *search) backspace() {
	runes := []rune(s.queryText)
	if len(runes) == 0 {
		return
	}
	s.queryText = string(runes[:len(runes)-1])
}

// clear resets the visible query and its matches. Cached prefix states are dropped too: a new
// search session should not inherit stale results.
func (s *search) clear() {
	s.queryText = ""
	s.reset(s.open)
}

// reset drops the matches and prefix cache, keeping (or clearing) the prompt state.
func (s *search) reset(open bool) {
	s.open = open
	s.indexed = ""
	s.matches = s.matches[:0]
	s.candidates = s.candidates[:0]
	s.current = 0
	s.levels = nil
	s.levelEntries = 0
	s.foldedQuery = s.foldedQuery[:0]
	s.regexp = find.Query{}
}

func (s *search) next(delta int) bool {
	n := len(s.matches)
	if n == 0 {
		s.current = 0
		return false
	}
	index := s.current % n
	if index < 0 {
		index += n
	}
	index = (index + delta%n) % n
	if index < 0 {
		index += n
	}
	s.current = index
	return true
}

func (s *search) currentMatch() (searchMatch, bool) {
	if s.current < 0 || s.current >= len(s.matches) {
		return searchMatch{}, false
	}
	return s.matches[s.current], true
}

// spanRange returns the matches on one line. Matches are sorted by line and start offset, so
// this is a binary search followed by a short scan and does not allocate.
func (s *search) spanRange(line int) []searchMatch {
	if len(s.matches) == 0 {
		return nil
	}
	index := sort.Search(len(s.matches), func(i int) bool {
		return int(s.matches[i].line) >= line
	})
	if index >= len(s.matches) || int(s.matches[index].line) != line {
		return nil
	}
	end := index + 1
	for end < len(s.matches) && int(s.matches[end].line) == line {
		end++
	}
	return s.matches[index:end]
}

// countSummary is just the "current/total" part of the search footer.
func (s *search) countSummary() string {
	current, total := 0, len(s.matches)
	if total > 0 {
		current = min(max(s.current, 0), total-1) + 1
	}
	return strconv.Itoa(current) + "/" + strconv.Itoa(total)
}

// querySummary is the footer text for the current search, without ANSI styles.
func (s *search) querySummary() string {
	if s.text() == "" {
		return ""
	}
	return s.text() + "  " + s.countSummary()
}

// refresh brings the matches in line with queryText.
func (s *search) refresh(lines, plain []string) {
	text := s.queryText
	if text == s.indexed {
		return
	}
	previous, hadCurrent := s.currentMatch()
	previousIndex := s.current
	oldText := s.indexed
	oldCandidates := s.candidates

	if text == "" {
		s.matches = s.matches[:0]
		s.candidates = s.candidates[:0]
		s.current = 0
		s.indexed = ""
		s.levels = nil
		s.levelEntries = 0
		return
	}

	// A cached state for exactly this query is reusable; typing back to it costs nothing.
	if level, ok := s.level(text); ok {
		s.pushLevel(oldText, oldCandidates, previousIndex)
		s.setQuery(text)
		s.scan(level.candidates, lines, plain)
		s.current = relocate(s.matches, previous, hadCurrent, previousIndex)
		if !hadCurrent {
			s.current = min(max(level.current, 0), max(len(s.matches)-1, 0))
		}
		s.indexed = text
		return
	}

	s.pushLevel(oldText, oldCandidates, previousIndex)
	s.setQuery(text)
	if oldText != "" && strings.HasPrefix(text, oldText) {
		// Literal substring growth: every line matching text also matched oldText.
		s.scan(oldCandidates, lines, plain)
	} else {
		s.scanAll(lines, plain)
	}
	s.current = relocate(s.matches, previous, hadCurrent, previousIndex)
	s.indexed = text
}

// rebuild reindexes all lines, preserving the current match when it still exists. It is used
// when SetLines replaces content while the prompt is open.
func (s *search) rebuild(lines, plain []string) {
	if s.queryText == "" {
		s.reset(s.open)
		return
	}
	previous, hadCurrent := s.currentMatch()
	previousIndex := s.current
	s.setQuery(s.queryText)
	s.scanAll(lines, plain)
	s.current = relocate(s.matches, previous, hadCurrent, previousIndex)
	s.indexed = s.queryText
	s.levels = nil
	s.levelEntries = 0
}

// appendLines indexes lines appended to the buffer while a query is active. Matches for higher
// lines append in order, so the existing match list stays sorted and the current hit is kept.
func (s *search) appendLines(lines, plain []string, from int) {
	if s.queryText == "" || s.indexed != s.queryText {
		return
	}
	if from < 0 {
		from = 0
	}
	s.levels = nil
	s.levelEntries = 0
	for line := from; line < len(lines) && line < len(plain); line++ {
		if s.scanLine(plain[line], line) > 0 {
			s.candidates = append(s.candidates, line)
		}
	}
}

// setQuery folds the query for the incremental scanner and compiles the regexp used to verify
// lines with non-ASCII runes, where Unicode simple folding needs the real engine.
func (s *search) setQuery(text string) {
	s.foldedQuery = appendFold(s.foldedQuery[:0], text)
	query, _ := find.Compile(text, false, false)
	s.regexp = query
}

// scan resets the match list and scans the given candidate lines. The match buffer is reused
// between keystrokes; indices may alias the candidate buffer, which is rebuilt only after the
// scan finishes.
func (s *search) scan(indices []int, lines, plain []string) {
	s.matches = s.matches[:0]
	if cap(s.candidates) < len(indices) {
		s.candidates = make([]int, 0, len(indices))
	}
	for _, line := range indices {
		if line < 0 || line >= len(lines) || line >= len(plain) {
			continue
		}
		s.scanLine(plain[line], line)
	}
	s.deriveCandidates()
}

// scanAll scans every source line.
func (s *search) scanAll(lines, plain []string) {
	s.matches = s.matches[:0]
	if cap(s.candidates) < len(lines) {
		s.candidates = make([]int, 0, len(lines))
	}
	for line := range lines {
		if line >= len(plain) {
			break
		}
		s.scanLine(plain[line], line)
	}
	s.deriveCandidates()
}

// deriveCandidates rebuilds the unique-line list from the sorted match buffer.
func (s *search) deriveCandidates() {
	dst := s.candidates[:0]
	last := int32(-1)
	for i := range s.matches {
		line := s.matches[i].line
		if line == last {
			continue
		}
		dst = append(dst, int(line))
		last = line
	}
	s.candidates = dst
}

// scanLine appends every non-overlapping occurrence of the folded query in one line and
// reports how many were found. ASCII lines are matched by folding bytes, which preserves rune
// offsets; lines with non-ASCII runes are verified with find.Query so Unicode simple folding
// behaves exactly like the regexp engine.
func (s *search) scanLine(plain string, line int) int {
	if len(s.foldedQuery) == 0 {
		return 0
	}
	folded, ascii := s.foldLine(plain)
	query := s.foldedQuery
	before := len(s.matches)
	from, runeOffset := 0, 0
	for {
		index := bytes.Index(folded[from:], query)
		if index < 0 {
			break
		}
		start := from + index
		end := start + len(query)
		startRune := runeOffset + utf8.RuneCount(folded[from:start])
		endRune := startRune + utf8.RuneCount(folded[start:end])
		s.matches = append(s.matches, searchMatch{line: int32(line), start: int32(startRune), end: int32(endRune)})
		from, runeOffset = end, endRune
	}
	count := len(s.matches) - before
	if count > 0 && !ascii {
		spans := s.regexp.Match(plain)
		s.matches = s.matches[:before]
		for _, span := range spans {
			s.matches = append(s.matches, searchMatch{line: int32(line), start: int32(span[0]), end: int32(span[1])})
		}
		count = len(spans)
	}
	return count
}

// foldLine lowercases ASCII lines byte-by-byte and folds other lines rune-by-rune into a
// reusable buffer.
func (s *search) foldLine(line string) ([]byte, bool) {
	ascii := true
	for i := 0; i < len(line); i++ {
		if line[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	buf := s.lineBuf[:0]
	if ascii {
		buf = append(buf, line...)
		for i := range buf {
			if b := buf[i]; 'A' <= b && b <= 'Z' {
				buf[i] = b + ('a' - 'A')
			}
		}
		s.lineBuf = buf
		return buf, true
	}
	for _, r := range line {
		buf = utf8.AppendRune(buf, foldRune(r))
	}
	s.lineBuf = buf
	return buf, false
}

// level finds a cached candidate set for text.
func (s *search) level(text string) (searchLevel, bool) {
	for _, level := range s.levels {
		if level.text == text {
			return level, true
		}
	}
	return searchLevel{}, false
}

// pushLevel caches a candidate set, bounding both the number of levels and their total size.
func (s *search) pushLevel(text string, candidates []int, current int) {
	if text == "" {
		return
	}
	for i := range s.levels {
		if s.levels[i].text == text {
			s.levels[i].current = current
			return
		}
	}
	// Levels outlive the candidate buffer (which is rebuilt on the next scan), so copy.
	cached := make([]int, len(candidates))
	copy(cached, candidates)
	s.levels = append(s.levels, searchLevel{text: text, candidates: cached, current: current})
	s.levelEntries += len(candidates)
	for len(s.levels) > 1 && (len(s.levels) > searchLevelLimit || s.levelEntries > searchLevelBudget) {
		s.levelEntries -= len(s.levels[0].candidates)
		copy(s.levels, s.levels[1:])
		s.levels = s.levels[:len(s.levels)-1]
	}
}

// relocate picks the match a rebuilt list should select. It prefers the exact previous hit,
// then the nearest hit on the same line, and finally the clamped previous index.
func relocate(matches []searchMatch, previous searchMatch, hadCurrent bool, index int) int {
	if len(matches) == 0 {
		return 0
	}
	if !hadCurrent {
		return 0
	}
	for i := range matches {
		if matches[i].line == previous.line && matches[i].start == previous.start {
			return i
		}
	}
	best, bestDistance := -1, 0
	for i := range matches {
		if matches[i].line != previous.line {
			continue
		}
		distance := int(matches[i].start - previous.start)
		if distance < 0 {
			distance = -distance
		}
		if best < 0 || distance < bestDistance {
			best, bestDistance = i, distance
		}
	}
	if best >= 0 {
		return best
	}
	if index < 0 {
		return 0
	}
	if index >= len(matches) {
		return len(matches) - 1
	}
	return index
}

// foldRune maps a rune to the lowercase representative of its simple case-folding cycle. ASCII
// folds to lowercase directly; everything else takes the smallest rune of the cycle and lowers
// it, so case variants (including Kelvin sign and long s) fold together.
func foldRune(r rune) rune {
	if r < utf8.RuneSelf {
		if 'A' <= r && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}
	smallest := r
	for folded := unicode.SimpleFold(r); folded != r; folded = unicode.SimpleFold(folded) {
		if folded < smallest {
			smallest = folded
		}
	}
	return unicode.ToLower(smallest)
}

// appendFold appends the folded query to dst.
func appendFold(dst []byte, text string) []byte {
	ascii := true
	for i := 0; i < len(text); i++ {
		if text[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		for i := 0; i < len(text); i++ {
			b := text[i]
			if 'A' <= b && b <= 'Z' {
				b += 'a' - 'A'
			}
			dst = append(dst, b)
		}
		return dst
	}
	for _, r := range text {
		dst = utf8.AppendRune(dst, foldRune(r))
	}
	return dst
}
