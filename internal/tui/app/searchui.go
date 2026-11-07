package app

// Transcript search (phase B1).
//
// Search works on the rendered transcript, not the source messages: each block
// is rendered into the same lines the viewport draws and cached per block. A
// query edit only scans the cached plain lines; n/N only moves the current
// match. Blocks re-render when their version or render context (width, theme,
// thinking/tools/compact) changes, so a streaming commit costs one block, not
// the history. The per-block mapping is kept so the viewport's Context.Highlight
// hook can style exactly the visible runes of each match.
//
// The modal owns the live query. After enter the modal closes but the session
// stays registered: m.highlight keeps styling matches and n/N step through
// them. Esc clears the query, the cache and the highlight. The cache is bounded
// by the live feed: entries for removed blocks are pruned on the next sync and a
// viewport reset (new session, rewind, bind) drops everything.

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

	// b1SearchParallelMin is the number of blocks that must need rendering
	// before search splits the work across goroutines. Smaller updates stay
	// serial, where goroutine wakeup would cost more than the render itself.
	b1SearchParallelMin = 8
	// b1SearchWorkers bounds the render workers, and with them the private
	// markdown renderers the search session keeps. The renderers are cheap to
	// hold between searches but each owns a glamour renderer per width.
	b1SearchWorkers = 8
)

// b1SearchSpan is one match on one rendered line of a block. Offsets are rune
// offsets into the ANSI-stripped line, exactly like find.Match.
type b1SearchSpan struct {
	line     int
	from, to int
}

// b1CachedRender is the cached render of one block. The key is split into
// fields instead of a map key so a block that streams or changes keeps a single
// entry (and its line buffer) instead of accumulating one entry per version.
type b1CachedRender struct {
	block    transcript.Block
	version  uint64
	width    int
	thinking bool
	tools    bool
	compact  bool
	theme    *theme.Theme

	lines []string
	plain []string // ANSI-stripped lines, matched by find
	start int      // index of lines[0] in the flattened session lines
	spans []b1SearchSpan
	seen  uint64
}

// b1Current reports whether the cached render still matches block under the
// current context. Width is part of the key: rewrapping invalidates every block.
func (e *b1CachedRender) b1Current(block transcript.Block, version uint64, width int, thinking, tools, compact bool, t *theme.Theme) bool {
	return e != nil && e.block == block && e.version == version && e.width == width &&
		e.thinking == thinking && e.tools == tools && e.compact == compact && e.theme == t
}

// b1SetLines replaces the cached lines. The buffers are reused across versions
// and widths; callers own the rendered slice, so the strings are copied into it.
// The ANSI-stripped copy is built once here: query edits match visible text
// repeatedly, and stripping every rendered line per keystroke dominated search.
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

// b1SearchSession is the state that survives the search modal: the query, the
// matches and the per-block renders used by the highlight hook. The render cache
// is the expensive part of search; a query edit only re-runs find over the
// already flattened lines, and n/N only moves the current match.
type b1SearchSession struct {
	query string
	state find.State

	lines []string
	plain []string
	width int

	// cache holds one render per block in the current feed. order mirrors the
	// feed order; nextOrder is scratch storage for the next sync, swapped with
	// order so a query-only recompute allocates nothing.
	cache     map[transcript.Block]*b1CachedRender
	order     []*b1CachedRender
	nextOrder []*b1CachedRender
	jobs      []*b1CachedRender
	spanBuf   [][2]int
	epoch     uint64

	// Context the cached renders belong to. The highlight hook compares these
	// to the live model so a resize or display toggle refreshes lazily, once.
	thinking bool
	tools    bool
	compact  bool
	theme    *theme.Theme

	// renderers are private to search so rendering history cannot thrash the
	// app's markdown cache with documents that will not stay on screen.
	renderers     []*markdown.Renderer
	rendererTheme *theme.Theme

	// The viewport generation notices a session change or rewind, which replace
	// every block without telling search directly.
	viewport    *transcript.Viewport
	viewportGen uint64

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

// b1Recompute brings the cached lines and the match spans up to date. It is
// cheap when nothing changed: the block cache is validated by version/context
// and find only runs again when the query or some line changed.
func (s *b1SearchSession) b1Recompute(m *Model) {
	if s.query == "" {
		// An empty bar shows no matches. Do not render history just to open it;
		// the first typed character builds the cache once.
		s.b1DropIfSessionChanged(m)
		s.b1ResetMatches()
		return
	}
	changed := s.b1Sync(m)
	if !changed && s.state.Query.Text == s.query {
		// n/N, a kept query and a redraw of the same feed: matches are current.
		return
	}

	s.b1Search()
	s.b1RebuildSpans()
}

// b1Search fills state.Matches from the cached plain lines. Matching is literal
// and case-insensitive. ASCII lines take a direct fold-and-scan path: compiling
// and running the regexp on every line dominated query edits, and a single
// letter can produce tens of thousands of hits. Lines or queries with non-ASCII
// text fall back to find.Query.Match so Unicode case folding stays exact.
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

// b1ASCII reports whether s is pure ASCII. Byte and rune offsets agree there,
// which lets the literal scanner work without converting lines to runes.
func b1ASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// b1IndexFold returns the byte offset of folded in text at or after from,
// folding ASCII letters on both sides. folded must already be lowercase ASCII.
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

// b1Relocate mirrors find.State.Search's current-match relocation: the exact
// previous hit, then the nearest hit on the same line, then the clamped index.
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

// b1Sync validates every cached block against the live feed and renders only the
// blocks whose version or render context changed. It reports whether the
// flattened lines changed (a render, append, removal or reorder).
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
	// Old order storage is scratch for the next sync. Clear the pointers so
	// removed blocks are not kept alive by the spare slice.
	for i := range prev {
		prev[i] = nil
	}
	s.nextOrder = prev[:0]

	// A block that left the feed is pruned from the cache. The entry map is only
	// scanned when it has more entries than the current feed, i.e. after a
	// removal; appends and edits stay O(feed).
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
	// Do not let scratch storage keep removed blocks alive between syncs.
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

// b1Render renders the changed blocks, in parallel when there are enough of
// them. Each worker owns a markdown renderer; markdown.Renderer is safe for
// concurrent use but its mutex would serialize a shared one.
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

// b1Renderers returns n workers with renderers for the current theme. The
// document caches are reduced to almost nothing: search renders each document
// once, so a full per-worker cache would only retain history nobody redraws.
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

// b1Flatten rebuilds the line slice from the per-block renders. It reuses the
// line buffer, so only the block order and starts change on a streaming commit.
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

// b1ResetCache drops every cached render but keeps the query and match state.
// It is used when the viewport is reset (new session, rewind); the next sync
// rebuilds from the new feed and find relocates the current match.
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

// b1DropIfSessionChanged notices a wholesale transcript replacement. The
// viewport generation changes on a new session, rewind and bind; comparing it
// drops blocks that are no longer part of the feed before they are returned.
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

// b1ResetMatches drops matches for an empty query without touching the cached
// lines, so clearing the bar with ctrl+u and retyping stays cheap.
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

// b1RebuildSpans maps the sorted matches onto the cached block lines. A single
// pass over matches and entries is enough because both are ordered by line.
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

// b1RefAt maps a flattened line index back to its block and local line.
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

// b1SyncCurrent refreshes the block/line of the selected match after Next or
// a rebuild.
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

// b1Install points the viewport highlight hook at the session. The hook never
// allocates when a visible line has no match.
func (s *b1SearchSession) b1Install(m *Model) {
	m.SetHighlight(func(block transcript.Block, line int, text string) string {
		if s.query == "" {
			return text
		}
		// A resize, theme/display toggle or session replacement changes every
		// rendered line; the first draw after it refreshes once so highlights
		// never use stale offsets.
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

// b1Reveal scrolls the viewport to the current match and, when possible,
// selects its block.
func (s *b1SearchSession) b1Reveal(m *Model) {
	if s.current == nil {
		return
	}
	m.viewport().Select(s.current)
	m.viewport().Reveal(s.current)
}

// b1Clear drops the query, matches, cached renders and highlight.
func (s *b1SearchSession) b1Clear(m *Model) {
	s.query = ""
	s.state = find.State{Query: find.Query{}}
	s.b1ResetCache()
	s.renderers, s.rendererTheme = nil, nil
	s.viewport, s.viewportGen = nil, 0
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
		return m.notify("no matches for "+b3OneLine(session.query), toastInfo)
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
	// The query is user input, but a paste can carry escape sequences; render
	// the sanitized single-line form while matching the raw query.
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
