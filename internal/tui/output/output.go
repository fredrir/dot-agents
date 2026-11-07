// Package output implements the full-screen scrollable viewer used for tool output.
//
// The app opens it with the raw lines a tool produced (ANSI escape sequences are allowed) and
// routes every message to it until it emits overlay.Close. The viewer wraps long lines, keeps
// line numbers, scrolls by line/page and can search its own content without involving the
// transcript viewport.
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

	"github.com/fredrir/dot-agents/internal/tui/find"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const (
	pageOverlap   = 1
	wheelLines    = 3
	statusTimeout = 1500 * time.Millisecond
)

// row is one visual line: a wrapped segment of a source line.
type row struct {
	line  int    // source line index
	index int    // wrapped segment index inside the source line
	raw   string // ANSI-preserving segment
	plain string // ANSI-stripped segment (used for search highlights)
	start int    // rune offset of plain in the source plain line
	end   int    // end rune offset of plain in the source plain line
}

// Model is a full screen output viewer. It implements overlay.Modal.
type Model struct {
	title       string
	lines       []string // raw source lines, ANSI allowed
	plain       []string // ANSI-stripped, tab-expanded search lines
	search      search
	lineNumbers bool
	selected    int // selected source line (0 based)
	top         int // top visual row
	width       int
	height      int
	help        bool
	status      string
	statusUntil time.Time

	rev         int
	cacheRev    int
	cacheWidth  int
	cacheGutter int
	rows        []row
}

var _ overlay.Modal = (*Model)(nil)

// New returns a viewer for lines. The model takes a copy of the slice; SetLines can replace the
// content later (for example while a tool is still streaming).
func New(title string, lines []string) *Model {
	m := &Model{title: title, lineNumbers: true, cacheWidth: -1, cacheRev: -1}
	m.SetLines(lines)
	return m
}

// SetLines replaces the content. Long outputs can be updated while the viewer is open; the
// visible anchor line is kept when possible and all offsets are clamped to the new content.
func (m *Model) SetLines(lines []string) {
	m.lines = append([]string(nil), lines...)
	m.plain = m.plain[:0]
	for _, line := range m.lines {
		m.plain = append(m.plain, xansi.Strip(expandTabs(line)))
	}
	m.rev++
	m.cacheWidth = -1
	m.search.reindex(m.plain)
	m.ensure()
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
	m.cacheWidth = -1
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
		index := m.top + msg.Y
		if index >= 0 && index < len(m.rows) {
			m.selected = m.rows[index].line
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
	m.search.reindex(m.plain)
	switch {
	case m.search.text() == "":
		m.status = ""
	case len(m.search.state.Matches) == 0:
		m.status = "no matches"
	default:
		m.status = ""
		if reveal {
			m.search.selectFirst()
			m.revealCurrent()
		}
	}
	m.clamp()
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
	m.selected = match.Line
	m.reveal(m.rowFor(match.Line, match.Start))
}

func (m *Model) reveal(index int) {
	if index < 0 {
		return
	}
	height := max(m.height, 1)
	switch {
	case index < m.top:
		m.top = index
	case index >= m.top+height:
		m.top = index - height + 1
	}
	m.clamp()
}

func (m *Model) scroll(delta int) {
	m.top += delta
	m.clamp()
	m.followSelection()
}

func (m *Model) page(delta int) {
	m.scroll(delta * max(m.height-pageOverlap, 1))
}

func (m *Model) toTop() {
	m.top = 0
	m.clamp()
	if len(m.rows) > 0 {
		m.selected = m.rows[0].line
	}
}

func (m *Model) toBottom() {
	m.top = m.maxTop()
	m.clamp()
	if len(m.rows) > 0 {
		m.selected = m.rows[len(m.rows)-1].line
	}
}

func (m *Model) followSelection() {
	if len(m.rows) == 0 {
		m.selected = 0
		return
	}
	first := m.rows[m.top].line
	end := min(m.top+max(m.height, 1)-1, len(m.rows)-1)
	last := m.rows[end].line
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
	text := xansi.Strip(m.lines[line])
	return m.copied(text, fmt.Sprintf("copied line %d", line+1))
}

func (m *Model) copyScreen() tea.Cmd {
	m.ensure()
	end := min(m.top+max(m.height, 1), len(m.rows))
	visible := make([]string, 0, end-m.top)
	for i := m.top; i < end; i++ {
		visible = append(visible, m.rows[i].plain)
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
	end := min(m.top+env.Height, len(m.rows))
	for i := m.top; i < end; i++ {
		out[i-m.top] = m.renderRow(t, m.rows[i], env.Width)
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
	if m.cacheGutter == 0 {
		return ""
	}
	digits := max(m.cacheGutter-3, 1)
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
	spans := m.search.spans(r.line)
	if len(spans) == 0 {
		return t.Text.Render(r.raw)
	}
	current, hasCurrent := m.search.currentMatch()
	visible := utf8.RuneCountInString(r.plain)
	local := func(span [2]int) ([2]int, bool) {
		start := max(span[0]-r.start, 0)
		end := min(span[1]-r.start, visible)
		if start >= end {
			return [2]int{}, false
		}
		return [2]int{start, end}, true
	}
	var others, currentSpans [][2]int
	for _, span := range spans {
		mapped, ok := local(span)
		if !ok {
			continue
		}
		if hasCurrent && current.Line == r.line && current.Start == span[0] && current.End == span[1] {
			currentSpans = append(currentSpans, mapped)
		} else {
			others = append(others, mapped)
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
		left += t.Faint.Render("  /") + t.Text.Render(m.search.text()) + t.Accent.Render("▏")
		if m.search.text() != "" {
			left += t.Faint.Render("  " + m.search.countSummary())
		}
	} else if summary := m.search.querySummary(); summary != "" {
		left += t.Faint.Render("  /" + summary)
	}
	right := t.Faint.Render("? keys · / search · y copy · esc close")
	switch {
	case m.status != "":
		right = t.Success.Render(m.status)
	case m.search.open:
		right = t.Faint.Render("enter keep · esc cancel")
	case m.help:
		right = t.Faint.Render("j/k scroll · pgup/pgdn page · g/G ends · / search · n/N next")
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
	if len(m.rows) == 0 {
		return fmt.Sprintf("line 0/%d", total)
	}
	top := min(max(m.top, 0), len(m.rows)-1)
	bottom := min(top+max(m.height, 1)-1, len(m.rows)-1)
	first := m.rows[top].line + 1
	last := m.rows[bottom].line + 1
	if first == last {
		return fmt.Sprintf("line %d/%d", first, total)
	}
	return fmt.Sprintf("%d–%d/%d", first, last, total)
}

func (m *Model) prepare(width, height int) {
	width = max(width, 1)
	height = max(height, 0)
	m.width, m.height = width, height
	if m.cacheWidth != width || m.cacheRev != m.rev {
		anchorLine, anchorSub, hadAnchor := 0, 0, false
		if len(m.rows) > 0 && m.top >= 0 && m.top < len(m.rows) {
			anchorLine = m.rows[m.top].line
			anchorSub = m.top - m.firstRow(anchorLine)
			hadAnchor = true
		}
		m.rebuild(width)
		if hadAnchor {
			m.top = m.rowForAnchor(anchorLine, anchorSub)
		}
	}
	m.clamp()
}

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

func (m *Model) rebuild(width int) {
	digits := max(len(strconv.Itoa(max(len(m.lines), 1))), 1)
	gutter := digits + 3
	if !m.lineNumbers || width <= gutter+2 {
		gutter = 0
	}
	contentWidth := max(width-gutter, 1)
	m.rows = m.rows[:0]
	for i, raw := range m.lines {
		rawSegments := splitWrapped(expandTabs(raw), contentWidth)
		plainSegments := wrapPlain(m.plain[i], contentWidth)
		for j, segment := range plainSegments {
			rawSegment := segment.text
			if j < len(rawSegments) {
				rawSegment = rawSegments[j]
			}
			m.rows = append(m.rows, row{
				line: i, index: j, raw: rawSegment, plain: segment.text,
				start: segment.start, end: segment.end,
			})
		}
	}
	m.cacheRev = m.rev
	m.cacheWidth = width
	m.cacheGutter = gutter
}

func (m *Model) clamp() {
	height := max(m.height, 1)
	m.top = min(max(m.top, 0), max(len(m.rows)-height, 0))
	if len(m.lines) == 0 {
		m.selected = 0
	} else {
		m.selected = min(max(m.selected, 0), len(m.lines)-1)
	}
}

func (m *Model) maxTop() int {
	return max(len(m.rows)-max(m.height, 1), 0)
}

func (m *Model) firstRow(line int) int {
	for i, row := range m.rows {
		if row.line == line {
			return i
		}
	}
	return -1
}

// rowForAnchor maps a preserved (source line, wrapped-segment offset) anchor back to a row.
func (m *Model) rowForAnchor(line, sub int) int {
	first := m.firstRow(line)
	if first < 0 {
		return m.top
	}
	last := first
	for last+1 < len(m.rows) && m.rows[last+1].line == line {
		last++
	}
	return min(first+max(sub, 0), last)
}

// rowFor returns the visual row for a rune offset in a source plain line.
func (m *Model) rowFor(line, start int) int {
	found := -1
	for i, row := range m.rows {
		if row.line != line {
			if found >= 0 {
				break
			}
			continue
		}
		if found < 0 {
			found = i
		}
		if start >= row.start {
			found = i
		}
	}
	if found < 0 {
		return m.top
	}
	return found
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

func splitWrapped(line string, width int) []string {
	wrapped := strings.TrimSuffix(xansi.Wrap(line, max(width, 1), ""), "\n")
	if wrapped == "" {
		return []string{""}
	}
	return strings.Split(wrapped, "\n")
}

type plainSegment struct {
	text       string
	start, end int // rune offsets in the source plain line
}

// wrapPlain wraps exactly like xansi.Wrap (the wrapper used for the ANSI-preserving content)
// and records where every segment starts in the original plain line, so search hits can be
// highlighted after wrapping.
func wrapPlain(line string, width int) []plainSegment {
	if line == "" {
		return []plainSegment{{text: "", start: 0, end: 0}}
	}
	wrapped := strings.TrimSuffix(xansi.Wrap(line, max(width, 1), ""), "\n")
	if wrapped == "" {
		return []plainSegment{{text: "", start: 0, end: 0}}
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
		end := start + utf8.RuneCountInString(text)
		segments = append(segments, plainSegment{text: text, start: start, end: end})
		pos = byteStart + len(text)
		posRune = end
	}
	return segments
}
