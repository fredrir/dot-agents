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

	layoutFloor = 256
)

type row struct {
	line  int
	index int
	raw   string
	plain string
	start int
}

type lineLayout struct {
	count int
	segs  []plainSegment
	raws  []string
}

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

type Model struct {
	title       string
	lines       []string
	plain       []string
	search      search
	lineNumbers bool
	selected    int
	topLine     int
	topSub      int
	width       int
	height      int
	help        bool
	status      string
	statusUntil time.Time

	gutterWidth  int
	digits       int
	contentWidth int
	cacheWidth   int

	counts  []int32
	layouts layoutCache
	win     []row
}

var _ overlay.Modal = (*Model)(nil)

func New(title string, lines []string) *Model {
	m := &Model{title: textsafe.OneLine(title), lineNumbers: true, cacheWidth: -1}
	m.SetLines(lines)
	return m
}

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

func (m *Model) linePlain(line int) string {
	if line < len(m.plain) {
		return m.plain[line]
	}
	return stripANSI(expandTabs(m.lines[line]))
}

func (m *Model) Title() string { return m.title }

func (m *Model) Kind() overlay.Kind { return overlay.Full }

func (m *Model) SetLineNumbers(on bool) {
	if m.lineNumbers == on {
		return
	}
	m.lineNumbers = on
	m.ensure()
}

func (m *Model) Lines() int { return len(m.lines) }

func (m *Model) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.PasteMsg, tea.PasteStartMsg, tea.PasteEndMsg:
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
		if reveal {
			m.revealCurrent()
		}
	}
	m.clampAnchor()
}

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

func (m *Model) notice(status string) tea.Cmd {
	m.status = status
	m.statusUntil = time.Now().Add(statusTimeout)
	return nil
}

func (m *Model) Render(env overlay.Env) []string {
	if env.Width <= 0 || env.Height <= 0 {
		return nil
	}
	m.prepare(env.Width, env.Height)
	t := themeFor(env)
	if len(m.lines) == 0 {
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

func (m *Model) Cursor(overlay.Env) (overlay.Cursor, bool) { return overlay.Cursor{}, false }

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
	return fmt.Sprintf("%d%d/%d", first, last, total)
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
			clear(m.counts)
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

func layoutCapacity(height int) int {
	return max(8*height, layoutFloor)
}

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

func (m *Model) window() []row {
	height := max(m.height, 1)
	window := m.windowRows(height)
	if len(window) < height && (m.topLine > 0 || m.topSub > 0) {
		m.topLine, m.topSub = m.tailAnchor(height)
		window = m.windowRows(height)
	}
	return window
}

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
	start int
}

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
