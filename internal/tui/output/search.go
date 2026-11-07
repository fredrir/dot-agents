package output

import (
	"strconv"

	"github.com/fredrir/dot-agents/internal/tui/find"
)

// search is the in-viewer search state. The matching engine itself lives in internal/tui/find;
// this wrapper only tracks the prompt and the current match.
type search struct {
	open  bool
	state find.State
}

func (s *search) reindex(lines []string) {
	s.state.Search(lines)
}

func (s *search) text() string { return s.state.Query.Text }

func (s *search) appendText(text string) {
	s.state.Query.Text += text
}

func (s *search) backspace() {
	runes := []rune(s.state.Query.Text)
	if len(runes) == 0 {
		return
	}
	s.state.Query.Text = string(runes[:len(runes)-1])
}

func (s *search) clear() {
	query := s.state.Query
	query.Text = ""
	query.CaseSensitive = false
	query.Regex = false
	s.state = find.State{Query: query}
}

func (s *search) next(delta int) bool {
	if len(s.state.Matches) == 0 {
		s.state.Current = 0
		return false
	}
	s.state.Next(delta)
	return true
}

func (s *search) selectFirst() {
	s.state.Current = 0
}

func (s *search) currentMatch() (find.Match, bool) { return s.state.CurrentMatch() }

func (s *search) spans(line int) [][2]int { return s.state.Spans(line) }

// countSummary is just the "current/total" part of the search footer.
func (s *search) countSummary() string {
	current, total := s.state.Count()
	return strconv.Itoa(current) + "/" + strconv.Itoa(total)
}

// querySummary is the footer text for the current search, without ANSI styles.
func (s *search) querySummary() string {
	if s.text() == "" {
		return ""
	}
	return s.text() + "  " + s.countSummary()
}
