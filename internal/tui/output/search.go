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

type search struct {
	open      bool
	queryText string
	indexed   string

	matches    []searchMatch
	candidates []int
	current    int

	levels       []searchLevel
	levelEntries int

	foldedQuery []byte
	lineBuf     []byte
	regexp      find.Query
}

type searchMatch struct {
	line, start, end int32
}

type searchLevel struct {
	text       string
	candidates []int
	current    int
}

const (
	searchLevelLimit  = 6
	searchLevelBudget = 1 << 18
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

func (s *search) clear() {
	s.queryText = ""
	s.reset(s.open)
}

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

func (s *search) countSummary() string {
	current, total := 0, len(s.matches)
	if total > 0 {
		current = min(max(s.current, 0), total-1) + 1
	}
	return strconv.Itoa(current) + "/" + strconv.Itoa(total)
}

func (s *search) querySummary() string {
	if s.text() == "" {
		return ""
	}
	return s.text() + "  " + s.countSummary()
}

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
		s.scan(oldCandidates, lines, plain)
	} else {
		s.scanAll(lines, plain)
	}
	s.current = relocate(s.matches, previous, hadCurrent, previousIndex)
	s.indexed = text
}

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

func (s *search) setQuery(text string) {
	s.foldedQuery = appendFold(s.foldedQuery[:0], text)
	query, _ := find.Compile(text, false, false)
	s.regexp = query
}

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

func (s *search) level(text string) (searchLevel, bool) {
	for _, level := range s.levels {
		if level.text == text {
			return level, true
		}
	}
	return searchLevel{}, false
}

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
