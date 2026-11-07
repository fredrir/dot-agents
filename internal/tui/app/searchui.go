package app

import (
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/find"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/palette"
	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

const (
	b1SearchKeepEvent  = "b1-search-keep"
	b1SearchClearEvent = "b1-search-clear"
	b1SearchPrompt     = "search  "
	b1SearchContext    = 5

	b1SearchParallelMin = 8
	b1SearchWorkers = 8
)

type b1SearchSpan struct {
	line     int
	from, to int
}

type b1CachedRender struct {
	block    transcript.Block
	version  uint64
	width    int
	thinking bool
	tools    bool
	compact  bool
	theme    *theme.Theme

	lines []string
	plain []string
	start int
	spans []b1SearchSpan
	seen  uint64
}

func (e *b1CachedRender) b1Current(block transcript.Block, version uint64, width int, thinking, tools, compact bool, t *theme.Theme) bool {
	return e != nil && e.block == block && e.version == version && e.width == width &&
		e.thinking == thinking && e.tools == tools && e.compact == compact && e.theme == t
}

func (e *b1CachedRender) b1SetLines(rendered []string) {
	if cap(e.lines) < len(rendered) {
		e.lines = make([]string, len(rendered))
	} else {
		e.lines = e.lines[:len(rendered)]
	}
	copy(e.lines, rendered)
	if cap(e.plain) < len(rendered) {
		e.plain = make([]string, len(rendered))
	} else {
		e.plain = e.plain[:len(rendered)]
	}
	for i, line := range rendered {
		if strings.IndexByte(line, 0x1b) < 0 {
			e.plain[i] = line
			continue
		}
		e.plain[i] = xansi.Strip(line)
	}
}

type b1SearchSession struct {
	query string
	state find.State

	lines []string
	plain []string
	width int

	cache     map[transcript.Block]*b1CachedRender
	order     []*b1CachedRender
	nextOrder []*b1CachedRender
	jobs      []*b1CachedRender
	spanBuf   [][2]int
	epoch     uint64

	thinking bool
	tools    bool
	compact  bool
	theme    *theme.Theme

	renderers     []*markdown.Renderer
	rendererTheme *theme.Theme

	viewport    *transcript.Viewport
	viewportGen uint64

	current     transcript.Block
	currentLine int
	currentFrom int
	currentTo   int
}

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

func (m *Model) b1TranscriptWidth() int {
	return max(m.Layout().Body.Dx(), 1)
}

func (s *b1SearchSession) b1Recompute(m *Model) {
	if s.query == "" {
		s.b1DropIfSessionChanged(m)
		s.b1ResetMatches()
		return
	}
	changed := s.b1Sync(m)
	if !changed && s.state.Query.Text == s.query {
		return
	}

	s.b1Search()
	s.b1RebuildSpans()
}

func (s *b1SearchSession) b1Search() {
	previous, hadCurrent := s.state.CurrentMatch()
	previousIndex := s.state.Current
	s.state.Matches = s.state.Matches[:0]
	s.state.Err = nil
	s.state.Open = s.query != ""
	if s.query == "" {
		s.state.Current = 0
		return
	}
	query, err := find.Compile(s.query, false, false)
	if err != nil {
		s.state.Query = query
		s.state.Err = err
		s.state.Current = 0
		return
	}
	s.state.Query = query

	folded := strings.ToLower(s.query)
	fast := b1ASCII(folded)
	for line, text := range s.plain {
		if fast && b1ASCII(text) {
			for from := 0; from < len(text); {
				at := b1IndexFold(text, folded, from)
				if at < 0 {
					break
				}
				s.state.Matches = append(s.state.Matches, find.Match{Line: line, Start: at, End: at + len(folded)})
				from = at + len(folded)
			}
			continue
		}
		for _, span := range query.Match(text) {
			s.state.Matches = append(s.state.Matches, find.Match{Line: line, Start: span[0], End: span[1]})
		}
	}
	s.state.Current = b1Relocate(s.state.Matches, previous, hadCurrent, previousIndex)
}

func b1ASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func b1IndexFold(text, folded string, from int) int {
	last := len(text) - len(folded)
	if last < from {
		return -1
	}
	for i := from; i <= last; i++ {
		if b1LowerASCII(text[i]) != folded[0] {
			continue
		}
		match := true
		for j := 1; j < len(folded); j++ {
			if b1LowerASCII(text[i+j]) != folded[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func b1LowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func b1Relocate(matches []find.Match, previous find.Match, hadCurrent bool, previousIndex int) int {
	if len(matches) == 0 {
		return 0
	}
	if !hadCurrent {
		return 0
	}
	for i, match := range matches {
		if match.Line == previous.Line && match.Start == previous.Start {
			return i
		}
	}
	best, bestDistance := -1, 0
	for i, match := range matches {
		if match.Line != previous.Line {
			continue
		}
		distance := match.Start - previous.Start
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

func (s *b1SearchSession) b1Sync(m *Model) (changed bool) {
	if s.b1DropIfSessionChanged(m) {
		changed = true
	}
	width := m.b1TranscriptWidth()
	ctx := m.renderContext(width)
	ctx.Highlight = nil
	blocks := m.blocks()
	if s.cache == nil {
		s.cache = make(map[transcript.Block]*b1CachedRender, len(blocks))
	}

	prev := s.order
	next := s.nextOrder[:0]
	jobs := s.jobs[:0]
	if len(blocks) != len(prev) {
		changed = true
	}
	for i, block := range blocks {
		version := block.Version()
		entry := s.cache[block]
		if entry == nil {
			entry = &b1CachedRender{block: block}
			s.cache[block] = entry
		}
		if !entry.b1Current(block, version, width, ctx.Thinking, ctx.Tools, ctx.Compact, ctx.Theme) {
			entry.block = block
			entry.version = version
			entry.width = width
			entry.thinking = ctx.Thinking
			entry.tools = ctx.Tools
			entry.compact = ctx.Compact
			entry.theme = ctx.Theme
			jobs = append(jobs, entry)
			changed = true
		}
		next = append(next, entry)
		if i >= len(prev) || prev[i] != entry {
			changed = true
		}
	}
	s.order = next
	for i := range prev {
		prev[i] = nil
	}
	s.nextOrder = prev[:0]

	if len(s.cache) > len(s.order) {
		s.epoch++
		for _, entry := range s.order {
			entry.seen = s.epoch
		}
		for block, entry := range s.cache {
			if entry.seen != s.epoch {
				delete(s.cache, block)
				changed = true
			}
		}
	}

	if len(jobs) > 0 {
		s.b1Render(ctx, jobs)
	}
	for i := range jobs {
		jobs[i] = nil
	}
	s.jobs = jobs[:0]
	if changed {
		s.b1Flatten()
	}
	s.width = width
	s.thinking, s.tools, s.compact, s.theme = ctx.Thinking, ctx.Tools, ctx.Compact, ctx.Theme
	return changed
}

func (s *b1SearchSession) b1Render(ctx transcript.Context, jobs []*b1CachedRender) {
	workers := min(runtime.GOMAXPROCS(0), b1SearchWorkers)
	if workers <= 1 || len(jobs) < b1SearchParallelMin || ctx.Markdown == nil {
		for _, entry := range jobs {
			entry.b1SetLines(entry.block.Render(ctx))
		}
		return
	}

	renderers := s.b1Renderers(ctx.Theme, min(workers, len(jobs)))
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(len(renderers))
	for _, renderer := range renderers {
		go func(renderer *markdown.Renderer) {
			defer wg.Done()
			workerCtx := ctx
			workerCtx.Markdown = renderer
			for {
				i := int(next.Add(1)) - 1
				if i >= len(jobs) {
					return
				}
				entry := jobs[i]
				entry.b1SetLines(entry.block.Render(workerCtx))
			}
		}(renderer)
	}
	wg.Wait()
}

func (s *b1SearchSession) b1Renderers(t *theme.Theme, n int) []*markdown.Renderer {
	if s.rendererTheme != t {
		s.renderers = nil
		s.rendererTheme = t
	}
	for len(s.renderers) < n {
		renderer := markdown.New(t)
		renderer.SetCacheLimits(1, 1)
		s.renderers = append(s.renderers, renderer)
	}
	return s.renderers[:n]
}

func (s *b1SearchSession) b1Flatten() {
	total := 0
	for _, entry := range s.order {
		total += len(entry.lines)
	}
	if cap(s.lines) < total {
		s.lines = make([]string, 0, total)
	} else {
		s.lines = s.lines[:0]
	}
	if cap(s.plain) < total {
		s.plain = make([]string, 0, total)
	} else {
		s.plain = s.plain[:0]
	}
	for _, entry := range s.order {
		entry.start = len(s.lines)
		s.lines = append(s.lines, entry.lines...)
		s.plain = append(s.plain, entry.plain...)
	}
}

func (s *b1SearchSession) b1ResetCache() {
	s.cache = nil
	s.order, s.nextOrder, s.jobs = nil, nil, nil
	s.lines = nil
	s.plain = nil
	s.spanBuf = nil
	s.epoch = 0
	s.width = 0
	s.thinking, s.tools, s.compact, s.theme = false, false, false, nil
	s.current = nil
	s.currentLine, s.currentFrom, s.currentTo = 0, 0, 0
}

func (s *b1SearchSession) b1DropIfSessionChanged(m *Model) bool {
	if !s.b1SessionChanged(m) {
		return false
	}
	s.b1ResetCache()
	s.viewport = m.viewport()
	if s.viewport != nil {
		s.viewportGen = s.viewport.Generation()
	} else {
		s.viewportGen = 0
	}
	return true
}

func (s *b1SearchSession) b1SessionChanged(m *Model) bool {
	view := m.viewport()
	return view != s.viewport || (view != nil && view.Generation() != s.viewportGen)
}

func (s *b1SearchSession) b1ResetMatches() {
	if len(s.state.Matches) == 0 && s.state.Query.Text == "" && s.state.Err == nil && !s.state.Open {
		s.b1ClearCurrent()
		return
	}
	for _, entry := range s.order {
		entry.spans = entry.spans[:0]
	}
	s.state = find.State{}
	s.b1ClearCurrent()
}

func (s *b1SearchSession) b1RebuildSpans() {
	for _, entry := range s.order {
		entry.spans = entry.spans[:0]
	}
	at := 0
	for _, match := range s.state.Matches {
		for at < len(s.order) {
			entry := s.order[at]
			if match.Line < entry.start+len(entry.lines) {
				break
			}
			at++
		}
		if at >= len(s.order) {
			break
		}
		entry := s.order[at]
		if match.Line < entry.start {
			continue
		}
		entry.spans = append(entry.spans, b1SearchSpan{
			line: match.Line - entry.start,
			from: match.Start,
			to:   match.End,
		})
	}
	s.b1SyncCurrent()
}

func (s *b1SearchSession) b1RefAt(line int) (*b1CachedRender, int, bool) {
	index := sort.Search(len(s.order), func(i int) bool {
		entry := s.order[i]
		return entry.start+len(entry.lines) > line
	})
	if index >= len(s.order) {
		return nil, 0, false
	}
	entry := s.order[index]
	local := line - entry.start
	if local < 0 || local >= len(entry.lines) {
		return nil, 0, false
	}
	return entry, local, true
}

func (s *b1SearchSession) b1SyncCurrent() {
	match, ok := s.state.CurrentMatch()
	if !ok {
		s.b1ClearCurrent()
		return
	}
	entry, line, ok := s.b1RefAt(match.Line)
	if !ok {
		s.b1ClearCurrent()
		return
	}
	s.current = entry.block
	s.currentLine = line
	s.currentFrom, s.currentTo = match.Start, match.End
}

func (s *b1SearchSession) b1ClearCurrent() {
	s.current = nil
	s.currentLine, s.currentFrom, s.currentTo = 0, 0, 0
}

func (s *b1SearchSession) b1Install(m *Model) {
	m.SetHighlight(func(block transcript.Block, line int, text string) string {
		if s.query == "" {
			return text
		}
		if s.b1SessionChanged(m) || s.b1ContextChanged(m) {
			s.b1Recompute(m)
		}
		entry := s.cache[block]
		if entry == nil || len(entry.spans) == 0 {
			return text
		}
		index := sort.Search(len(entry.spans), func(i int) bool {
			return entry.spans[i].line >= line
		})
		if index >= len(entry.spans) || entry.spans[index].line != line {
			return text
		}
		s.spanBuf = s.spanBuf[:0]
		for ; index < len(entry.spans) && entry.spans[index].line == line; index++ {
			span := entry.spans[index]
			s.spanBuf = append(s.spanBuf, [2]int{span.from, span.to})
		}
		out := find.Highlight(text, s.spanBuf, m.theme.Warning.Underline(true))
		if block == s.current && line == s.currentLine {
			out = find.Highlight(out, [][2]int{{s.currentFrom, s.currentTo}}, m.theme.Selected.Bold(true))
		}
		return out
	})
}

func (s *b1SearchSession) b1ContextChanged(m *Model) bool {
	return s.width != m.b1TranscriptWidth() || s.thinking != m.showThinking ||
		s.tools != m.showTools || s.compact != m.display.Compact || s.theme != m.theme
}

func (s *b1SearchSession) b1Reveal(m *Model) {
	if s.current == nil {
		return
	}
	m.viewport().Select(s.current)
	m.viewport().Reveal(s.current)
}

func (s *b1SearchSession) b1Clear(m *Model) {
	s.query = ""
	s.state = find.State{Query: find.Query{}}
	s.b1ResetCache()
	s.renderers, s.rendererTheme = nil, nil
	s.viewport, s.viewportGen = nil, 0
	m.SetHighlight(nil)
	b1SearchForget(m)
}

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

func (m *Model) b1SearchStep(delta int) tea.Cmd {
	session := b1SearchPeek(m)
	if session == nil || session.query == "" {
		return m.notify("no active search", toastInfo)
	}
	session.b1Recompute(m)
	if len(session.state.Matches) == 0 {
		return m.notify("no matches for "+b3OneLine(session.query), toastInfo)
	}
	session.state.Next(delta)
	session.b1SyncCurrent()
	session.b1Install(m)
	session.b1Reveal(m)
	return nil
}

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
			return overlay.Event{}, nil, true
		default:
			if msg.Text != "" && msg.Mod&^tea.ModShift == 0 {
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
	lines := []string{t.Accent.Render(b1SearchPrompt) + t.Text.Render(b3OneLine(s.session.query)) + caret}
	state := &s.session.state
	switch {
	case state.Err != nil:
		lines = append(lines, t.Error.Render(xansi.Truncate(state.Err.Error(), width, "…")))
	case s.session.query == "":
		lines = append(lines, t.Faint.Render(xansi.Truncate(
			"type to search the transcript, enter keep, esc clear", width, "…")))
	case len(state.Matches) == 0:
		lines = append(lines, t.Warning.Render("no matches"))
	default:
		current, _ := state.Count()
		current--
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
			snippet := b3OneLine(s.session.plain[match.Line])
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
	return fmt.Sprintf("%d/%d, enter keep, esc clear", current, total)
}

func (s *b1SearchModal) Cursor(env overlay.Env) (overlay.Cursor, bool) {
	x := xansi.StringWidth(b1SearchPrompt + b3OneLine(s.session.query))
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
