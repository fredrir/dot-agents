package find

import (
	"sort"
)

type Match struct {
	Line       int
	Start, End int
	Text       string
}

type State struct {
	Query   Query
	Matches []Match
	Current int
	Open    bool
	Err     error
}

func (s *State) Search(lines []string) {
	previous, hadCurrent := s.CurrentMatch()
	previousIndex := s.Current

	s.Matches = s.Matches[:0]
	s.Err = nil
	s.Open = s.Query.Text != ""

	if s.Query.Text == "" {
		s.Current = 0
		return
	}

	q, err := Compile(s.Query.Text, s.Query.CaseSensitive, s.Query.Regex)
	if err != nil {
		s.Err = err
		s.Current = 0
		return
	}
	s.Query = q

	for i, line := range lines {
		plain := plainText(line)
		spans := q.Match(plain)
		if len(spans) == 0 {
			continue
		}
		runes := []rune(plain)
		for _, span := range spans {
			start, end := span[0], span[1]
			switch {
			case start < 0:
				start = 0
			case start > len(runes):
				start = len(runes)
			}
			if end > len(runes) {
				end = len(runes)
			}
			if start >= end {
				continue
			}
			s.Matches = append(s.Matches, Match{
				Line:  i,
				Start: start,
				End:   end,
				Text:  string(runes[start:end]),
			})
		}
	}

	s.Current = relocate(s.Matches, previous, hadCurrent, previousIndex)
}

func relocate(matches []Match, previous Match, hadCurrent bool, previousIndex int) int {
	if len(matches) == 0 {
		return 0
	}
	if !hadCurrent {
		return 0
	}
	for i, m := range matches {
		if m.Line == previous.Line && m.Start == previous.Start {
			return i
		}
	}
	best, bestDistance := -1, 0
	for i, m := range matches {
		if m.Line != previous.Line {
			continue
		}
		distance := m.Start - previous.Start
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
	if previousIndex < 0 {
		return 0
	}
	if previousIndex >= len(matches) {
		return len(matches) - 1
	}
	return previousIndex
}

func (s *State) Next(delta int) {
	n := len(s.Matches)
	if n == 0 {
		s.Current = 0
		return
	}
	index := s.Current % n
	if index < 0 {
		index += n
	}
	index = (index + delta%n) % n
	if index < 0 {
		index += n
	}
	s.Current = index
}

func (s *State) CurrentMatch() (Match, bool) {
	if s.Current < 0 || s.Current >= len(s.Matches) {
		return Match{}, false
	}
	return s.Matches[s.Current], true
}

func (s *State) Count() (int, int) {
	if len(s.Matches) == 0 {
		return 0, 0
	}
	index := s.Current
	switch {
	case index < 0:
		index = 0
	case index >= len(s.Matches):
		index = len(s.Matches) - 1
	}
	return index + 1, len(s.Matches)
}

func (s *State) Spans(line int) [][2]int {
	index := sort.Search(len(s.Matches), func(i int) bool {
		return s.Matches[i].Line >= line
	})
	var spans [][2]int
	for ; index < len(s.Matches) && s.Matches[index].Line == line; index++ {
		spans = append(spans, [2]int{s.Matches[index].Start, s.Matches[index].End})
	}
	return spans
}
