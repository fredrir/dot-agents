package app

// Transcript search (phase B1).
//
// Search works on the rendered transcript, not the source messages: every
// block is rendered once into the same lines the viewport draws, flattened and
// handed to internal/tui/find. The per-block mapping is kept so the viewport's
// Context.Highlight hook can style exactly the visible runes of each match.
//
// The modal owns the live query. After enter the modal closes but the session
// stays registered: m.highlight keeps styling matches and n/N step through
// them. Esc clears the query and the highlight.

import (
	"fmt"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/find"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/palette"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

const (
	b1SearchKeepEvent  = "b1-search-keep"
	b1SearchClearEvent = "b1-search-clear"
	b1SearchPrompt     = "search  "
	b1SearchContext    = 5
)

// b1SearchLine maps one flattened rendered line back to its block.
type b1SearchLine struct {
	block transcript.Block
	line  int
}

// b1SearchSession is the state that survives the search modal: the query, the
// matches and the per-block spans used by the highlight hook.
type b1SearchSession struct {
	query string
	state find.State

	lines  []string
	refs   []b1SearchLine
	spans  map[transcript.Block]map[int][][2]int
	blocks []transcript.Block
	width  int

	current     transcript.Block
	currentLine int
	currentFrom int
	currentTo   int
}

// b1SearchRegistry keeps the session for n/N after the modal closed. The
// map is small (one entry per open Model) and guarded because renders and
// updates can run on different goroutines in embedders.
var b1SearchRegistry = struct {
	mu      sync.Mutex
	session map[*Model]*b1SearchSession
}{session: map[*Model]*b1SearchSession{}}

func b1SearchFor(m *Model) *b1SearchSession {
	b1SearchRegistry.mu.Lock()
	defer b1SearchRegistry.mu.Unlock()
	session := b1SearchRegistry.session[m]
	if session == nil {
		session = &b1SearchSession{}
		b1SearchRegistry.session[m] = session
	}
	return session
}

func b1SearchPeek(m *Model) *b1SearchSession {
	b1SearchRegistry.mu.Lock()
	defer b1SearchRegistry.mu.Unlock()
	return b1SearchRegistry.session[m]
}

func b1SearchForget(m *Model) {
	b1SearchRegistry.mu.Lock()
	defer b1SearchRegistry.mu.Unlock()
	delete(b1SearchRegistry.session, m)
}

// b1TranscriptWidth is the width the viewport renders blocks at. It follows the
// current layout instead of the last drawn frame so search works before the
// first View and recomputes after a resize.
func (m *Model) b1TranscriptWidth() int {
	return max(m.Layout().Body.Dx(), 1)
}

// b1Recompute flattens the current feed into searchable lines and rebuilds the
// match spans. The previous current match is preserved by find.State.Search.
func (s *b1SearchSession) b1Recompute(m *Model) {
	width := m.b1TranscriptWidth()
	blocks := m.blocks()
	ctx := m.renderContext(width)
	ctx.Highlight = nil

	s.width = width
	s.blocks = append(s.blocks[:0], blocks...)
	s.refs = s.refs[:0]
	s.lines = s.lines[:0]
	for _, block := range blocks {
		rendered := block.Render(ctx)
		for line, text := range rendered {
			s.lines = append(s.lines, text)
			s.refs = append(s.refs, b1SearchLine{block: block, line: line})
		}
	}

	// Literal, case-insensitive search is the useful default for a transcript.
	// find.State owns relocation of the current match when the query changes.
	s.state.Query = find.Query{Text: s.query}
	s.state.Search(s.lines)
	s.b1RebuildSpans()
}

func (s *b1SearchSession) b1RebuildSpans() {
	s.spans = make(map[transcript.Block]map[int][][2]int, len(s.blocks))
	for _, match := range s.state.Matches {
		if match.Line < 0 || match.Line >= len(s.refs) {
			continue
		}
		ref := s.refs[match.Line]
		byLine := s.spans[ref.block]
		if byLine == nil {
			byLine = map[int][][2]int{}
			s.spans[ref.block] = byLine
		}
		byLine[ref.line] = append(byLine[ref.line], [2]int{match.Start, match.End})
	}
	s.b1SyncCurrent()
}

// b1SyncCurrent refreshes the block/line of the selected match after Next or
// a rebuild.
func (s *b1SearchSession) b1SyncCurrent() bool {
	match, ok := s.state.CurrentMatch()
	if !ok || match.Line < 0 || match.Line >= len(s.refs) {
		s.current = nil
		s.currentLine, s.currentFrom, s.currentTo = 0, 0, 0
		return false
	}
	ref := s.refs[match.Line]
	s.current = ref.block
	s.currentLine = ref.line
	s.currentFrom, s.currentTo = match.Start, match.End
	return true
}

// b1Install points the viewport highlight hook at the session.
func (s *b1SearchSession) b1Install(m *Model) {
	m.SetHighlight(func(block transcript.Block, line int, text string) string {
		if s.query == "" {
			return text
		}
		// A resize changes every rendered line; the first draw after the change
		// refreshes matches lazily so highlights never use stale offsets.
		if m.b1TranscriptWidth() != s.width {
			s.b1Recompute(m)
		}
		byLine := s.spans[block]
		if byLine == nil {
			return text
		}
		spans := byLine[line]
		if len(spans) == 0 {
			return text
		}
		out := find.Highlight(text, spans, m.theme.Warning.Underline(true))
		if block == s.current && line == s.currentLine {
			out = find.Highlight(out, [][2]int{{s.currentFrom, s.currentTo}}, m.theme.Selected.Bold(true))
		}
		return out
	})
}

// b1Reveal scrolls the viewport to the current match and, when possible,
// selects its block.
func (s *b1SearchSession) b1Reveal(m *Model) {
	if s.current == nil {
		return
	}
	m.viewport().Select(s.current)
	m.viewport().Reveal(s.current)
}

// b1Clear drops the query, matches and highlight.
func (s *b1SearchSession) b1Clear(m *Model) {
	s.query = ""
	s.state = find.State{Query: find.Query{}}
	s.lines, s.refs, s.spans, s.blocks = nil, nil, nil, nil
	s.current = nil
	s.currentLine, s.currentFrom, s.currentTo = 0, 0, 0
	s.width = 0
	m.SetHighlight(nil)
	b1SearchForget(m)
}

// b1OpenSearch opens the bottom search bar. A kept query is shown again and
// keeps its highlight; esc in the bar clears it.
func (m *Model) b1OpenSearch() tea.Cmd {
	if m.modal() != nil {
		return nil
	}
	session := b1SearchFor(m)
	session.b1Recompute(m)
	if session.query != "" {
		session.b1Install(m)
	}
	return m.pushModal(&b1SearchModal{model: m, session: session})
}

// b1SearchStep moves to the next/previous match of a kept search.
func (m *Model) b1SearchStep(delta int) tea.Cmd {
	session := b1SearchPeek(m)
	if session == nil || session.query == "" {
		return m.notify("no active search", toastInfo)
	}
	session.b1Recompute(m)
	if len(session.state.Matches) == 0 {
		return m.notify("no matches for "+session.query, toastInfo)
	}
	session.state.Next(delta)
	session.b1SyncCurrent()
	session.b1Install(m)
	session.b1Reveal(m)
	return nil
}

// b1SearchModal is the bottom query bar.
type b1SearchModal struct {
	model   *Model
	session *b1SearchSession
}

func (s *b1SearchModal) Kind() overlay.Kind { return overlay.Bottom }
func (s *b1SearchModal) Title() string      { return "search" }

func (s *b1SearchModal) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "ctrl+c":
			return overlay.Event{Kind: b1SearchClearEvent}, nil, true
		case "enter":
			return overlay.Event{Kind: b1SearchKeepEvent}, nil, true
		case "backspace", "ctrl+h":
			runes := []rune(s.session.query)
			if len(runes) > 0 {
				s.session.query = string(runes[:len(runes)-1])
			}
			s.b1Refresh()
			return overlay.Event{}, nil, true
		case "ctrl+u":
			s.session.query = ""
			s.b1Refresh()
			return overlay.Event{}, nil, true
		case "up", "ctrl+p":
			s.session.state.Next(-1)
			s.session.b1SyncCurrent()
			return overlay.Event{}, nil, true
		case "down", "ctrl+n":
			s.session.state.Next(1)
			s.session.b1SyncCurrent()
			return overlay.Event{}, nil, true
		case "left", "right", "home", "end", "tab", "shift+tab", "delete":
			// No caret editing in the search bar; consume so keys never leak.
			return overlay.Event{}, nil, true
		default:
			if msg.Text != "" && msg.Mod&^(tea.ModShift) == 0 {
				s.session.query += msg.Text
				s.b1Refresh()
				return overlay.Event{}, nil, true
			}
			if msg.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModMeta|tea.ModSuper) != 0 {
				return overlay.Event{}, nil, false
			}
			return overlay.Event{}, nil, true
		}
	case tea.PasteMsg:
		s.session.query += msg.Content
		s.b1Refresh()
		return overlay.Event{}, nil, true
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			s.session.state.Next(-1)
		case tea.MouseWheelDown:
			s.session.state.Next(1)
		default:
			return overlay.Event{}, nil, true
		}
		s.session.b1SyncCurrent()
		return overlay.Event{}, nil, true
	case tea.MouseClickMsg:
		return overlay.Event{}, nil, true
	}
	return overlay.Event{}, nil, false
}

// b1Refresh recomputes matches after an edit. Typing never moves the viewport:
// the user keeps their reading position until enter or n/N chooses a match.
func (s *b1SearchModal) b1Refresh() {
	s.session.b1Recompute(s.model)
	if s.session.query == "" {
		s.model.SetHighlight(nil)
		return
	}
	s.session.b1Install(s.model)
}

func (s *b1SearchModal) Render(env overlay.Env) []string {
	if env.Width <= 0 || env.Height <= 0 {
		return nil
	}
	width, height := max(env.Width, 1), max(env.Height, 1)
	t := b1Theme(env)
	caret := t.Accent.Render("▏")
	lines := []string{t.Accent.Render(b1SearchPrompt) + t.Text.Render(s.session.query) + caret}
	state := &s.session.state
	switch {
	case state.Err != nil:
		lines = append(lines, t.Error.Render(xansi.Truncate(state.Err.Error(), width, "…")))
	case s.session.query == "":
		lines = append(lines, t.Faint.Render(xansi.Truncate(
			"type to search the transcript · enter keep · esc clear", width, "…")))
	case len(state.Matches) == 0:
		lines = append(lines, t.Warning.Render("no matches"))
	default:
		current, _ := state.Count()
		current-- // zero based window around the selected match
		start := max(current-b1SearchContext/2, 0)
		end := min(start+b1SearchContext, len(state.Matches))
		if end-start < b1SearchContext {
			start = max(end-b1SearchContext, 0)
		}
		for i := start; i < end && len(lines) < height; i++ {
			match := state.Matches[i]
			if match.Line < 0 || match.Line >= len(s.session.lines) {
				continue
			}
			snippet := strings.TrimSpace(xansi.Strip(s.session.lines[match.Line]))
			snippet = xansi.Truncate(snippet, max(width-2, 1), "…")
			marker, style := "  ", t.Muted
			if i == current {
				marker, style = "▸ ", t.Warning
			}
			lines = append(lines, style.Render(marker)+style.Render(snippet))
		}
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}

func (s *b1SearchModal) Footer(env overlay.Env) string {
	_ = env
	current, total := s.session.state.Count()
	return fmt.Sprintf("%d/%d · enter keep · esc clear", current, total)
}

func (s *b1SearchModal) Cursor(env overlay.Env) (overlay.Cursor, bool) {
	x := xansi.StringWidth(b1SearchPrompt + s.session.query)
	x = min(max(x, 0), max(env.Width-1, 0))
	return overlay.Cursor{X: x, Y: 0, Shape: tea.CursorBar}, true
}

func init() {
	registerAction(keymap.Search, func(m *Model) tea.Cmd { return m.b1OpenSearch() })
	registerAction(keymap.SearchNext, func(m *Model) tea.Cmd { return m.b1SearchStep(1) })
	registerAction(keymap.SearchPrev, func(m *Model) tea.Cmd { return m.b1SearchStep(-1) })
	registerCommand(palette.Item{Title: "/search", Hint: "transcript", Value: "search"}, func(m *Model) tea.Cmd {
		return m.b1OpenSearch()
	})

	registerOverlay(b1SearchKeepEvent, func(m *Model, _ overlay.Event) tea.Cmd {
		session := b1SearchPeek(m)
		if session != nil && session.query != "" {
			session.b1Recompute(m)
			if len(session.state.Matches) > 0 {
				session.b1Install(m)
				session.b1Reveal(m)
			}
		}
		return m.popModal()
	})
	registerOverlay(b1SearchClearEvent, func(m *Model, _ overlay.Event) tea.Cmd {
		if session := b1SearchPeek(m); session != nil {
			session.b1Clear(m)
		} else {
			m.SetHighlight(nil)
		}
		return m.popModal()
	})
}
