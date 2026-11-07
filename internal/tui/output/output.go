// Package output implements the full-screen scrollable viewer used for tool output.
//
// The app opens it with the raw lines a tool produced; the viewer strips terminal escape
// sequences (including SGR styling) before storing them, so rendering, wrapping, search and
// copy only ever see the visible text. It routes every message to it until it emits
// overlay.Close. The viewer wraps long lines, keeps line numbers, scrolls by line/page and can
// search its own content without involving the transcript viewport.
//
// Layout is lazy. New and SetLines only copy the source lines; the viewer wraps a source line
// the first time it needs its height, and keeps the wrapped segments of a bounded window of
// recent lines. Opening a 100k-line buffer therefore does not wrap 100k lines, and scrolling
// pays only for the lines that enter the viewport. The scroll anchor is a
// (source line, wrapped segment) pair, so resizing keeps the same text at the top even though
// every line may wrap differently.
package output

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/textsafe"
	"github.com/fredrir/dot-agents/internal/tui/find"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const (
	pageOverlap   = 1
	wheelLines    = 3
	statusTimeout = 1500 * time.Millisecond

	// layoutFloor is the minimum number of source lines whose wrapped segments are
	// cached. The capacity also grows with the viewport (see layoutCapacity).
	layoutFloor = 256
)

// row is one visual line: a wrapped segment of a source line.
type row struct {
	line  int    // source line index
	index int    // wrapped segment index inside the source line
	raw   string // ANSI-preserving segment
	plain string // ANSI-stripped segment (used for search highlights)
	start int    // rune offset of plain in the source plain line
}

// lineLayout is the cached wrapping of one source line.
type lineLayout struct {
	count int            // wrapped row count (always >= 1)
	segs  []plainSegment // plain segments with rune offsets
	raws  []string       // ANSI-preserving segments
}

// layoutCache is a bounded FIFO cache of wrapped source lines. It deliberately evicts in
// insertion order: scrolling is mostly sequential, and a line that falls out of the cache is
// cheap to wrap again.
type layoutCache struct {
	entries map[int]*lineLayout
	order   []int
	head    int
	size    int
}

func (c *layoutCache) get(line int) *lineLayout {
	if c == nil || c.entries == nil {
		return nil
	}
	return c.entries[line]
}

func (c *layoutCache) put(line int, layout *lineLayout) {
	if c.entries == nil || len(c.order) == 0 {
		return
	}
	if _, ok := c.entries[line]; ok {
		c.entries[line] = layout
		return
	}
	if c.size < len(c.order) {
		c.order[(c.head+c.size)%len(c.order)] = line
		c.size++
	} else {
		delete(c.entries, c.order[c.head])
		c.order[c.head] = line
		c.head = (c.head + 1) % len(c.order)
	}
	c.entries[line] = layout
}

func (c *layoutCache) resize(capacity int) {
	if capacity < 1 {
		capacity = 1
	}
	c.entries = make(map[int]*lineLayout, capacity)
	c.order = make([]int, capacity)
	c.head, c.size = 0, 0
}

// Model is a full screen output viewer. It implements overlay.Modal.
type Model struct {
	title       string
	lines       []string // raw source lines, ANSI allowed
	plain       []string // lazily built ANSI-stripped, tab-expanded search lines
	search      search
	lineNumbers bool
	selected    int // selected source line (0 based)
	topLine     int // source line at the top of the viewport
	topSub      int // wrapped segment of topLine at the top of the viewport
	width       int
	height      int
	help        bool
	status      string
	statusUntil time.Time

	gutterWidth  int // gutter width in cells, 0 when hidden
	digits       int // line-number digits
	contentWidth int
	cacheWidth   int // contentWidth the layout caches are valid for, -1 when dirty

	counts  []int32 // wrapped row count per source line, 0 = not computed yet
	layouts layoutCache
	win     []row // reused visible window
}

var _ overlay.Modal = (*Model)(nil)

// New returns a viewer for lines. The model takes a copy of the slice; SetLines can replace the
// content later (for example while a tool is still streaming). No line is wrapped until the
// viewer is rendered.
func New(title string, lines []string) *Model {
	m := &Model{title: textsafe.OneLine(title), lineNumbers: true, cacheWidth: -1}
	m.SetLines(lines)
	return m
}

// sanitizedLines returns lines with terminal escape sequences and C0/C1
// controls removed. It reuses the input slice when nothing changed, so the
// streaming fast path (which passes an already sanitized prefix) allocates
// nothing. Newlines inside a line survive sanitization, so the line count is
// preserved.
func sanitizedLines(lines []string) []string {
	for i, line := range lines {
		clean := textsafe.Sanitize(line)
		if clean == line {
			continue
		}
		out := make([]string, len(lines))
		copy(out[:i], lines[:i])
		out[i] = clean
		for j := i + 1; j < len(lines); j++ {
			out[j] = textsafe.Sanitize(lines[j])
		}
		return out
	}
	return lines
}

// SetLines replaces the content. Long outputs can be updated while the viewer is open; the
// visible anchor line is kept when possible and all offsets are clamped to the new content.
//
// Growing the buffer while every existing line stays the same is the streaming fast path: the
// source slice is extended in place, new lines are appended to the plain/search caches, and the
// already wrapped lines keep their cached layout. Shrinking or rewriting content resets the
// layout caches and reindexes an active search.
func (m *Model) SetLines(lines []string) {
	lines = sanitizedLines(lines)
	if m.canAppend(lines) {
		m.appendLines(lines)
		return
	}
	m.lines = make([]string, len(lines))
	copy(m.lines, lines)
	m.plain = nil
	m.counts = nil
	m.layouts = layoutCache{}
	m.cacheWidth = -1
	if m.search.text() != "" {
		m.ensurePlain()
		m.search.rebuild(m.lines, m.plain)
	} else {
		m.search.reset(m.search.open)
	}
}

// canAppend reports whether lines extends the current buffer without changing existing lines.
func (m *Model) canAppend(lines []string) bool {
	if len(lines) < len(m.lines) {
		return false
	}
	for i, line := range m.lines {
		if line != lines[i] {
			return false
		}
	}
	return true
}

// appendLines applies the append-only fast path.
func (m *Model) appendLines(lines []string) {
	oldLen := len(m.lines)
	if len(lines) == oldLen {
		return
	}
	m.lines = extendStrings(m.lines, lines[oldLen:])
	if m.plain != nil {
		for _, raw := range m.lines[oldLen:] {
			m.plain = append(m.plain, stripANSI(expandTabs(raw)))
		}
	}
	if m.cacheWidth > 0 && len(m.counts) == oldLen {
		m.counts = append(m.counts, make([]int32, len(m.lines)-oldLen)...)
	}
	if m.search.text() != "" {
		m.ensurePlain()
		if m.search.indexed != m.search.text() {
			m.search.refresh(m.lines, m.plain)
		} else {
			m.search.appendLines(m.lines, m.plain, oldLen)
		}
	}
}

// extendStrings appends src to dst, growing with amortized capacity so streaming line-by-line
// stays linear instead of copying the whole slice for every update.
func extendStrings(dst, src []string) []string {
	total := len(dst) + len(src)
	if cap(dst) < total {
		capacity := max(total, 2*cap(dst))
		grown := make([]string, len(dst), capacity)
		copy(grown, dst)
		dst = grown
	}
	dst = dst[:total]
	copy(dst[total-len(src):], src)
	return dst
}

// ensurePlain builds the ANSI-stripped, tab-expanded lines the search engine and the wrapper
// share. It is called on the first search (or when streamed content reaches an active search),
// never by New.
func (m *Model) ensurePlain() {
	if len(m.plain) == len(m.lines) {
		return
	}
	plain := make([]string, len(m.lines))
	start := 0
	if len(m.plain) < len(m.lines) {
		copy(plain, m.plain)
		start = len(m.plain)
	}
	for i := start; i < len(m.lines); i++ {
		plain[i] = stripANSI(expandTabs(m.lines[i]))
	}
	m.plain = plain
}

// linePlain returns the ANSI-stripped line, computing it on demand when search has not built
// the full plain buffer yet.
func (m *Model) linePlain(line int) string {
	if line < len(m.plain) {
		return m.plain[line]
	}
	return stripANSI(expandTabs(m.lines[line]))
}

// Title is the modal title and the left side of the footer.
func (m *Model) Title() string { return m.title }

// Kind makes the viewer fill the transcript area.
func (m *Model) Kind() overlay.Kind { return overlay.Full }

// SetLineNumbers turns the gutter on or off. It is on by default.
func (m *Model) SetLineNumbers(on bool) {
	if m.lineNumbers == on {
		return
	}
	m.lineNumbers = on
	m.ensure()
}

// Lines returns the number of source lines currently shown.
func (m *Model) Lines() int { return len(m.lines) }

// Handle implements overlay.Modal. Unknown and global keys deliberately return handled=false so
// the app can still process quit, palette and other application-level bindings.
func (m *Model) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.PasteMsg, tea.PasteStartMsg, tea.PasteEndMsg:
		// A full screen viewer has no editable field: paste must not leak into the composer.
		return overlay.Event{}, nil, true
	case tea.MouseWheelMsg:
		m.ensure()
		switch msg.Button {
		case tea.MouseWheelUp:
			m.scroll(-wheelLines)
			return overlay.Event{}, nil, true
		case tea.MouseWheelDown:
			m.scroll(wheelLines)
			return overlay.Event{}, nil, true
		default:
			return overlay.Event{}, nil, false
		}
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseNone && msg.Button != tea.MouseLeft {
			return overlay.Event{}, nil, false
		}
		m.ensure()
		if msg.Y < 0 || msg.Y >= max(m.height, 1) {
			return overlay.Event{}, nil, false
		}
		window := m.window()
		if msg.Y < len(window) {
			m.selected = window[msg.Y].line
			m.status = ""
		}
		return overlay.Event{}, nil, true
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return overlay.Event{}, nil, false
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (overlay.Event, tea.Cmd, bool) {
	m.ensure()
	if m.search.open {
		return m.handleSearchKey(msg)
	}
	switch msg.String() {
	case "esc", "q":
		return overlay.Close(), nil, true
	case "?":
		m.help = !m.help
		m.status = ""
		return overlay.Event{}, nil, true
	case "up", "k":
		m.status = ""
		m.scroll(-1)
		return overlay.Event{}, nil, true
	case "down", "j":
		m.status = ""
		m.scroll(1)
		return overlay.Event{}, nil, true
	case "pgup":
		m.status = ""
		m.page(-1)
		return overlay.Event{}, nil, true
	case "pgdown":
		m.status = ""
		m.page(1)
		return overlay.Event{}, nil, true
	case "home", "ctrl+home", "g":
		m.status = ""
		m.toTop()
		return overlay.Event{}, nil, true
	case "end", "ctrl+end", "G":
		m.status = ""
		m.toBottom()
		return overlay.Event{}, nil, true
	case "/":
		m.search.clear()
		m.search.open = true
		m.status = ""
		return overlay.Event{}, nil, true
	case "n":
		m.navigate(1)
		return overlay.Event{}, nil, true
	case "N":
		m.navigate(-1)
		return overlay.Event{}, nil, true
	case "y":
		return overlay.Event{}, m.copyLine(), true
	case "Y":
		return overlay.Event{}, m.copyScreen(), true
	}
	return overlay.Event{}, nil, false
}

func (m *Model) handleSearchKey(msg tea.KeyPressMsg) (overlay.Event, tea.Cmd, bool) {
	switch msg.String() {
	case "esc":
		// First escape closes the search prompt; the next one closes the viewer.
		m.search.open = false
		m.status = ""
		return overlay.Event{}, nil, true
	case "enter":
		m.search.open = false
		m.status = ""
		return overlay.Event{}, nil, true
	case "backspace":
		m.search.backspace()
		m.applySearch(false)
		return overlay.Event{}, nil, true
	case "ctrl+u":
		m.search.clear()
		m.applySearch(false)
		return overlay.Event{}, nil, true
	case "up", "ctrl+p":
		m.navigate(-1)
		return overlay.Event{}, nil, true
	case "down", "ctrl+n":
		m.navigate(1)
		return overlay.Event{}, nil, true
	}
	if msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModMeta|tea.ModSuper) == 0 {
		m.search.appendText(msg.Text)
		m.applySearch(true)
		return overlay.Event{}, nil, true
	}
	if msg.Mod&tea.ModCtrl != 0 {
		// Keep application globals (ctrl+c and friends) alive while searching.
		return overlay.Event{}, nil, false
	}
	return overlay.Event{}, nil, true
}

func (m *Model) applySearch(reveal bool) {
	m.ensure()
	m.search.refresh(m.lines, m.plainOrBuild())
	switch {
	case m.search.text() == "":
		m.status = ""
	case len(m.search.matches) == 0:
		m.status = "no matches"
	default:
		m.status = ""
		// Keep the current match; growth of the query must not jump back to the first hit.
		if reveal {
			m.revealCurrent()
		}
	}
	m.clampAnchor()
}

// plainOrBuild builds the plain line cache when a search needs it.
func (m *Model) plainOrBuild() []string {
	if m.search.text() == "" {
		return m.plain
	}
	m.ensurePlain()
	return m.plain
}

func (m *Model) navigate(delta int) {
	if m.search.text() == "" {
		return
	}
	m.status = ""
	if !m.search.next(delta) {
		m.status = "no matches"
		return
	}
	m.revealCurrent()
}

func (m *Model) revealCurrent() {
	match, ok := m.search.currentMatch()
	if !ok {
		return
	}
	m.selected = int(match.line)
	m.revealRow(int(match.line), m.subFor(int(match.line), int(match.start)))
}

// revealRow scrolls just enough for the given visual row to be visible.
func (m *Model) revealRow(line, sub int) {
	if line < 0 || line >= len(m.lines) {
		return
	}
	if line < m.topLine || (line == m.topLine && sub < m.topSub) {
		m.topLine, m.topSub = line, sub
		m.clampAnchor()
		return
	}
	height := max(m.height, 1)
	rows, reached := 0, false
	for l := m.topLine; l <= line; l++ {
		count := m.lineCount(l)
		start := 0
		if l == m.topLine {
			start = m.topSub
		}
		if l == line {
			if sub >= start {
				rows += sub - start + 1
				reached = true
			}
			break
		}
		rows += count - start
		if rows >= height {
			break
		}
	}
	if !reached || rows > height {
		m.topLine, m.topSub = m.moveUpFrom(line, sub, height-1)
	}
	m.clampAnchor()
}

func (m *Model) scroll(delta int) {
	m.ensure()
	if len(m.lines) == 0 {
		return
	}
	m.moveRows(delta)
	m.clampAnchor()
	m.followSelection()
}

func (m *Model) page(delta int) {
	m.scroll(delta * max(m.height-pageOverlap, 1))
}

func (m *Model) toTop() {
	m.topLine, m.topSub = 0, 0
	m.clampAnchor()
	if len(m.lines) > 0 {
		m.selected = 0
	}
}

func (m *Model) toBottom() {
	m.clampAnchor()
	if len(m.lines) > 0 {
		m.topLine, m.topSub = m.tailAnchor(max(m.height, 1))
		m.selected = len(m.lines) - 1
	}
}

func (m *Model) followSelection() {
	window := m.window()
	if len(window) == 0 {
		m.selected = 0
		return
	}
	first := window[0].line
	last := window[len(window)-1].line
	if m.selected < first {
		m.selected = first
	}
	if m.selected > last {
		m.selected = last
	}
}

func (m *Model) copyLine() tea.Cmd {
	if len(m.lines) == 0 {
		return m.notice("nothing to copy")
	}
	line := min(max(m.selected, 0), len(m.lines)-1)
	text := stripANSI(m.lines[line])
	return m.copied(text, fmt.Sprintf("copied line %d", line+1))
}

func (m *Model) copyScreen() tea.Cmd {
	m.ensure()
	window := m.window()
	visible := make([]string, 0, len(window))
	for _, row := range window {
		visible = append(visible, row.plain)
	}
	if len(visible) == 0 {
		return m.notice("nothing to copy")
	}
	return m.copied(strings.Join(visible, "\n"), fmt.Sprintf("copied %d lines", len(visible)))
}

func (m *Model) copied(text, status string) tea.Cmd {
	m.status = status
	m.statusUntil = time.Now().Add(statusTimeout)
	return tea.SetClipboard(text)
}

// notice shows a transient status without copying anything.
func (m *Model) notice(status string) tea.Cmd {
	m.status = status
	m.statusUntil = time.Now().Add(statusTimeout)
	return nil
}

// Render draws the visible window. The returned slice always has Env.Height entries.
func (m *Model) Render(env overlay.Env) []string {
	if env.Width <= 0 || env.Height <= 0 {
		return nil
	}
	m.prepare(env.Width, env.Height)
	t := themeFor(env)
	if len(m.lines) == 0 {
		// An empty viewer shows an explicit empty state instead of a blank screen.
		out := make([]string, env.Height)
		message := t.Faint.Render("no output")
		row := env.Height / 2
		pad := max((env.Width-lipgloss.Width(message))/2, 0)
		line := strings.Repeat(" ", pad) + message
		if lipgloss.Width(line) > env.Width {
			line = xansi.Truncate(line, env.Width, "…")
		}
		out[row] = line
		return out
	}
	out := make([]string, env.Height)
	window := m.window()
	for i, row := range window {
		out[i] = m.renderRow(t, row, env.Width)
	}
	return out
}

func (m *Model) renderRow(t *theme.Theme, r row, width int) string {
	line := m.gutter(t, r) + m.content(t, r)
	if lipgloss.Width(line) > width {
		line = xansi.Truncate(line, width, "…")
	}
	return line
}

func (m *Model) gutter(t *theme.Theme, r row) string {
	if m.gutterSize() == 0 {
		return ""
	}
	digits := max(m.gutterSize()-3, 1)
	number := strings.Repeat(" ", digits)
	if r.index == 0 {
		number = fmt.Sprintf("%*d", digits, r.line+1)
	}
	separator := " │ "
	style := t.Faint
	if r.line == m.selected {
		style = t.Accent
		if r.index == 0 {
			separator = " ▸ "
		}
	}
	return t.Faint.Render(number) + style.Render(separator)
}

func (m *Model) content(t *theme.Theme, r row) string {
	matches := m.search.spanRange(r.line)
	if len(matches) == 0 {
		return t.Text.Render(r.raw)
	}
	current, hasCurrent := m.search.currentMatch()
	visible := utf8.RuneCountInString(r.plain)
	var others, currentSpans [][2]int
	for _, match := range matches {
		start := max(int(match.start)-r.start, 0)
		end := min(int(match.end)-r.start, visible)
		if start >= end {
			continue
		}
		if hasCurrent && int(current.line) == r.line && current.start == match.start && current.end == match.end {
			currentSpans = append(currentSpans, [2]int{start, end})
		} else {
			others = append(others, [2]int{start, end})
		}
	}
	text := t.Text.Render(r.raw)
	if len(others) > 0 {
		text = find.Highlight(text, others, t.Warning.Underline(true))
	}
	if len(currentSpans) > 0 {
		text = find.Highlight(text, currentSpans, t.Selected)
	}
	if len(others) == 0 && len(currentSpans) == 0 {
		return t.Text.Render(r.raw)
	}
	return text
}

// Footer shows the title, the scroll position, search state, a transient status and (when
// toggled) key hints.
func (m *Model) Footer(env overlay.Env) string {
	if m.status != "" && !m.statusUntil.IsZero() && !time.Now().Before(m.statusUntil) {
		m.status = ""
		m.statusUntil = time.Time{}
	}
	t := themeFor(env)
	width := max(env.Width, 1)
	title := m.title
	if title == "" {
		title = "output"
	}
	left := t.Muted.Bold(true).Render(title)
	if summary := m.scrollSummary(); summary != "" {
		left += t.Faint.Render("  " + summary)
	}
	if m.search.open {
		left += t.Faint.Render("  /") + t.Text.Render(textsafe.OneLine(m.search.text())) + t.Accent.Render("▏")
		if m.search.text() != "" {
			left += t.Faint.Render("  " + m.search.countSummary())
		}
	} else if summary := m.search.querySummary(); summary != "" {
		left += t.Faint.Render("  /" + textsafe.OneLine(summary))
	}
	right := t.Faint.Render("? keys, / search, y copy, esc close")
	switch {
	case m.status != "":
		right = t.Success.Render(m.status)
	case m.search.open:
		right = t.Faint.Render("enter keep, esc cancel")
	case m.help:
		right = t.Faint.Render("j/k scroll, pgup/pgdn page, g/G ends, / search, n/N next")
	}
	return fit(left, right, width)
}

// Cursor reports no caret: all visible rows are content.
func (m *Model) Cursor(overlay.Env) (overlay.Cursor, bool) { return overlay.Cursor{}, false }

// scrollSummary reports the visible source-line range and the total, for example
// "line 42/1200" or "42–80/1200". It is empty only when there is no content.
func (m *Model) scrollSummary() string {
	total := len(m.lines)
	if total == 0 {
		return "no output"
	}
	m.ensure()
	window := m.window()
	if len(window) == 0 {
		return fmt.Sprintf("line 0/%d", total)
	}
	first := window[0].line + 1
	last := window[len(window)-1].line + 1
	if first == last {
		return fmt.Sprintf("line %d/%d", first, total)
	}
	return fmt.Sprintf("%d–%d/%d", first, last, total)
}

func (m *Model) prepare(width, height int) {
	width = max(width, 1)
	height = max(height, 0)
	m.width, m.height = width, height
	digits := max(len(strconv.Itoa(max(len(m.lines), 1))), 1)
	gutter := digits + 3
	if !m.lineNumbers || width <= gutter+2 {
		gutter = 0
	}
	contentWidth := max(width-gutter, 1)
	m.digits = digits
	m.gutterWidth = gutter
	capacity := layoutCapacity(height)
	switch {
	case contentWidth != m.cacheWidth:
		m.cacheWidth = contentWidth
		m.contentWidth = contentWidth
		if len(m.counts) == len(m.lines) {
			clear(m.counts) // reuse the row-count table across resizes
		} else {
			m.counts = make([]int32, len(m.lines))
		}
		m.layouts.resize(capacity)
	case len(m.counts) != len(m.lines):
		m.counts = make([]int32, len(m.lines))
		m.layouts.resize(capacity)
	case cap(m.layouts.order) < capacity:
		m.layouts.resize(capacity)
	}
	m.clampAnchor()
}

// layoutCapacity bounds how many wrapped source lines are cached for the current viewport.
func layoutCapacity(height int) int {
	return max(8*height, layoutFloor)
}

// gutterSize reports how many cells the line-number gutter takes in the current layout.
func (m *Model) gutterSize() int { return m.gutterWidth }

func (m *Model) ensure() {
	width, height := m.width, m.height
	if width <= 0 {
		width = 80
	}
	if height <= 0 {
		height = 20
	}
	m.prepare(width, height)
}

// lineCount returns the number of wrapped rows for one source line, wrapping it if necessary.
// The count is kept for every line (4 bytes each) so scrolling and end-of-buffer math never
// needs a full layout.
func (m *Model) lineCount(line int) int {
	if line < 0 || line >= len(m.lines) {
		return 0
	}
	if m.cacheWidth <= 0 || len(m.counts) != len(m.lines) {
		return 1
	}
	if count := m.counts[line]; count > 0 {
		return int(count)
	}
	return m.layoutLine(line).count
}

// layoutLine wraps one source line and caches its segments. The cache is bounded; a miss costs
// one wrap of one line.
func (m *Model) layoutLine(line int) *lineLayout {
	if layout := m.layouts.get(line); layout != nil {
		return layout
	}
	width := max(m.contentWidth, 1)
	plain := m.linePlain(line)
	segments := wrapPlain(plain, width)
	raws := splitWrapped(expandTabs(m.lines[line]), width)
	layout := &lineLayout{count: len(segments), segs: segments, raws: raws}
	if line < len(m.counts) {
		m.counts[line] = int32(layout.count)
	}
	m.layouts.put(line, layout)
	return layout
}

// windowRows lays out the visible rows starting at the anchor.
func (m *Model) windowRows(height int) []row {
	m.win = m.win[:0]
	if height <= 0 {
		return m.win
	}
	for line := m.topLine; line < len(m.lines) && len(m.win) < height; line++ {
		layout := m.layoutLine(line)
		start := 0
		if line == m.topLine {
			start = min(m.topSub, max(layout.count-1, 0))
		}
		for j := start; j < layout.count && len(m.win) < height; j++ {
			segment := layout.segs[j]
			raw := segment.text
			if j < len(layout.raws) {
				raw = layout.raws[j]
			}
			m.win = append(m.win, row{
				line: line, index: j, raw: raw, plain: segment.text, start: segment.start,
			})
		}
	}
	return m.win
}

// window returns the visible rows, pulling the anchor back when the last screen would
// otherwise be partially empty (the old "clamp to the last full page" behaviour).
func (m *Model) window() []row {
	height := max(m.height, 1)
	window := m.windowRows(height)
	if len(window) < height && (m.topLine > 0 || m.topSub > 0) {
		m.topLine, m.topSub = m.tailAnchor(height)
		window = m.windowRows(height)
	}
	return window
}

// tailAnchor returns the anchor of the last full screen, or (0,0) when the content is shorter
// than the viewport.
func (m *Model) tailAnchor(height int) (int, int) {
	remaining := height
	for line := len(m.lines) - 1; line >= 0; line-- {
		count := m.lineCount(line)
		if count >= remaining {
			return line, count - remaining
		}
		remaining -= count
	}
	return 0, 0
}

// moveRows moves the anchor by delta visual rows without laying out more lines than it walks.
func (m *Model) moveRows(delta int) {
	if len(m.lines) == 0 {
		return
	}
	for delta > 0 {
		count := m.lineCount(m.topLine)
		if m.topSub+delta < count {
			m.topSub += delta
			return
		}
		delta -= count - m.topSub
		m.topLine++
		m.topSub = 0
		if m.topLine >= len(m.lines) {
			m.topLine, m.topSub = m.tailAnchor(max(m.height, 1))
			return
		}
	}
	for delta < 0 {
		if m.topSub+delta >= 0 {
			m.topSub += delta
			return
		}
		delta += m.topSub + 1
		m.topLine--
		if m.topLine < 0 {
			m.topLine, m.topSub = 0, 0
			return
		}
		m.topSub = m.lineCount(m.topLine) - 1
	}
}

// moveUpFrom returns the anchor delta rows above (line, sub).
func (m *Model) moveUpFrom(line, sub, delta int) (int, int) {
	for delta > 0 {
		if sub >= delta {
			sub -= delta
			return line, sub
		}
		delta -= sub + 1
		line--
		if line < 0 {
			return 0, 0
		}
		sub = m.lineCount(line) - 1
	}
	return line, sub
}

// subFor returns the wrapped segment that contains rune offset start inside a source line.
func (m *Model) subFor(line, start int) int {
	layout := m.layoutLine(line)
	found := 0
	for i, segment := range layout.segs {
		if start < segment.start {
			break
		}
		found = i
	}
	return found
}

// clampAnchor keeps the anchor and selection inside the content.
func (m *Model) clampAnchor() {
	if len(m.lines) == 0 {
		m.topLine, m.topSub, m.selected = 0, 0, 0
		return
	}
	m.topLine = min(max(m.topLine, 0), len(m.lines)-1)
	m.topSub = max(m.topSub, 0)
	if m.cacheWidth > 0 && len(m.counts) == len(m.lines) {
		m.topSub = min(m.topSub, max(m.lineCount(m.topLine)-1, 0))
	}
	m.selected = min(max(m.selected, 0), len(m.lines)-1)
}

func themeFor(env overlay.Env) *theme.Theme {
	if env.Theme != nil {
		return env.Theme
	}
	return theme.New(true)
}

func fit(left, right string, width int) string {
	lw, rw := lipgloss.Width(left), lipgloss.Width(right)
	switch {
	case rw == 0:
		return xansi.Truncate(left, width, "…")
	case lw+rw+1 <= width:
		return left + strings.Repeat(" ", width-lw-rw) + right
	case lw < width:
		// Keep the title/search/status side readable; hints are the first thing to go.
		remaining := width - lw - 1
		if remaining <= 0 {
			return left
		}
		right = xansi.Truncate(right, remaining, "…")
		return left + strings.Repeat(" ", width-lw-lipgloss.Width(right)) + right
	default:
		return xansi.Truncate(left, width, "…")
	}
}

func expandTabs(line string) string { return strings.ReplaceAll(line, "\t", "    ") }

// stripANSI removes escape sequences, returning the string unchanged when it has none. Most
// tool output is plain text, so the common path avoids xansi.Strip's buffer allocation.
func stripANSI(line string) string {
	if strings.IndexByte(line, 0x1b) < 0 {
		return line
	}
	return xansi.Strip(line)
}

func splitWrapped(line string, width int) []string {
	wrapped := strings.TrimSuffix(xansi.Wrap(line, max(width, 1), ""), "\n")
	if wrapped == "" {
		return []string{""}
	}
	return strings.Split(wrapped, "\n")
}

type plainSegment struct {
	text  string
	start int // rune offset of text in the source plain line
}

// wrapPlain wraps exactly like xansi.Wrap (the wrapper used for the ANSI-preserving content)
// and records where every segment starts in the original plain line, so search hits can be
// highlighted after wrapping.
func wrapPlain(line string, width int) []plainSegment {
	if line == "" {
		return []plainSegment{{text: "", start: 0}}
	}
	wrapped := strings.TrimSuffix(xansi.Wrap(line, max(width, 1), ""), "\n")
	if wrapped == "" {
		return []plainSegment{{text: "", start: 0}}
	}
	texts := strings.Split(wrapped, "\n")
	segments := make([]plainSegment, 0, len(texts))
	pos, posRune := 0, 0
	for _, text := range texts {
		byteStart := pos
		if text != "" {
			if index := strings.Index(line[pos:], text); index >= 0 {
				byteStart = pos + index
			} else if index := strings.Index(line, text); index >= 0 {
				byteStart = index
				pos = index
				posRune = 0
			}
		}
		start := posRune + utf8.RuneCountInString(line[pos:byteStart])
		segments = append(segments, plainSegment{text: text, start: start})
		pos = byteStart + len(text)
		posRune = start + utf8.RuneCountInString(text)
	}
	return segments
}
