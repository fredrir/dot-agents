package agentsview

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/textsafe"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// Entry kinds understood by Timeline. Unknown kinds still render with a
// neutral icon.
const (
	KindDelegation = "delegation"
	KindMessage    = "message"
	KindTool       = "tool"
	KindResult     = "result"
	KindError      = "error"
)

// Entry is one timeline event. Unread is an optional extra beyond the app
// contract and draws the unread marker.
type Entry struct {
	At     time.Time
	Kind   string
	Agent  string
	Text   string
	Status string
	Unread bool
}

// Timeline is the full-screen chronological activity feed. Entries are sorted
// by time; the view follows the newest entry until the user scrolls up.
//
// Rendering is virtualized: SetEntries versions the feed, line counts are
// cached per entry/width and rendered lines are cached for the visible window
// only. Render never changes filter, follow or offset state; those move in
// Handle, SetEntries and SetFilter.
//
// Keys: j/k or up/down scroll a line, pgup/pgdown page, home/end (or g/G) jump,
// tab cycles all agents → each agent, shift+tab cycles back and esc closes.
type Timeline struct {
	entries    []Entry
	agents     []string
	filterName string
	offset     int
	follow     bool
	page       int
	maxOffset  int

	version uint64
	layout  timelineLayout
}

// timelineLayout caches everything derived from entries, width and theme.
// counts is indexed by entry (line count at layout.width); prefix is the
// cumulative line offset of every visible entry under the current filter.
type timelineLayout struct {
	width       int
	theme       *theme.Theme
	version     uint64
	counts      []int
	countsValid bool
	filtered    []int
	filterName  string
	filterValid bool
	prefix      []int
	prefixValid bool
	total       int
	unread      int
	cache       boundedCache[[]string]
}

var _ overlay.Modal = (*Timeline)(nil)

// NewTimeline returns an empty timeline that follows new entries.
func NewTimeline() *Timeline {
	return &Timeline{follow: true, offset: -1, page: 1}
}

// SetEntries replaces the feed, sorting a copy chronologically. When the view
// is following the tail it stays pinned to the newest entry.
func (t *Timeline) SetEntries(entries []Entry) {
	t.entries = append([]Entry(nil), entries...)
	sort.SliceStable(t.entries, func(i, j int) bool { return t.entries[i].At.Before(t.entries[j].At) })
	if t.filterName != "" && !t.hasAgent(t.filterName) {
		t.filterName = ""
	}
	if t.follow {
		t.offset = -1
	}
	t.version++
	t.layout.countsValid = false
	t.layout.filterValid = false
	t.layout.prefixValid = false
	t.layout.cache.reset()
}

// SetAgents sets the filter order. Agents that only appear in entries are
// appended in first-seen order so the filter is never incomplete.
func (t *Timeline) SetAgents(names []string) {
	t.agents = t.agents[:0]
	seen := map[string]bool{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		t.agents = append(t.agents, name)
	}
	if t.filterName != "" && !t.hasAgent(t.filterName) {
		t.filterName = ""
		t.follow, t.offset = true, -1
	}
}

// Filter returns "all" or the agent currently filtered.
func (t *Timeline) Filter() string {
	if t.filterName == "" {
		return "all"
	}
	return t.filterName
}

// SetFilter narrows the feed to one agent. An empty name (or "all") clears it.
func (t *Timeline) SetFilter(name string) {
	name = strings.TrimSpace(name)
	if name == "" || name == "all" || !t.hasAgent(name) {
		name = ""
	}
	if name == t.filterName {
		return
	}
	t.filterName = name
	t.follow, t.offset = true, -1
}

// Kind fills the transcript area.
func (t *Timeline) Kind() overlay.Kind { return overlay.Full }

// Title is shown in the modal frame.
func (t *Timeline) Title() string { return "Timeline" }

// Handle routes keys and wheel input. Timeline only emits "close".
func (t *Timeline) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "tab":
			t.cycleFilter(1)
			return overlay.Event{}, nil, true
		case "shift+tab", "backtab":
			t.cycleFilter(-1)
			return overlay.Event{}, nil, true
		case "j", "down":
			t.scroll(1)
			return overlay.Event{}, nil, true
		case "k", "up":
			t.scroll(-1)
			return overlay.Event{}, nil, true
		case "pgdown":
			t.scroll(t.page)
			return overlay.Event{}, nil, true
		case "pgup":
			t.scroll(-t.page)
			return overlay.Event{}, nil, true
		case "home", "g":
			t.offset, t.follow = 0, false
			return overlay.Event{}, nil, true
		case "end", "G":
			t.offset, t.follow = -1, true
			return overlay.Event{}, nil, true
		case "esc":
			return overlay.Close(), nil, true
		}
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			t.scroll(-3)
			return overlay.Event{}, nil, true
		case tea.MouseWheelDown:
			t.scroll(3)
			return overlay.Event{}, nil, true
		default:
			return overlay.Event{}, nil, false
		}
	case tea.MouseClickMsg:
		// Swallow clicks so they never reach the transcript behind the modal.
		return overlay.Event{}, nil, true
	case tea.PasteMsg:
		// The timeline has no text input; paste must not leak to the composer.
		return overlay.Event{}, nil, true
	}
	return overlay.Event{}, nil, false
}

func (t *Timeline) scroll(delta int) {
	maxOffset := max(t.maxOffset, 0)
	base := t.offset
	if base < 0 || t.follow {
		base = maxOffset
	}
	t.offset = min(max(base+delta, 0), maxOffset)
	t.follow = t.offset >= maxOffset
}

func (t *Timeline) cycleFilter(step int) {
	names := append([]string{""}, t.agentNames()...)
	if len(names) <= 1 {
		return
	}
	index := 0
	for i, name := range names {
		if name == t.filterName {
			index = i
			break
		}
	}
	index = ((index+step)%len(names) + len(names)) % len(names)
	t.filterName = names[index]
	t.follow, t.offset = true, -1
}

func (t *Timeline) hasAgent(name string) bool {
	for _, candidate := range t.agentNames() {
		if candidate == name {
			return true
		}
	}
	return false
}

func (t *Timeline) agentNames() []string {
	seen := make(map[string]bool, len(t.agents)+len(t.entries))
	out := make([]string, 0, len(t.agents)+len(t.entries))
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	for _, name := range t.agents {
		add(name)
	}
	for _, entry := range t.entries {
		add(entry.Agent)
	}
	return out
}

// timelineGeometry splits Env.Height into the header row and the scrollable
// list rows. It is height only, never width.
func timelineGeometry(height int) (headerLines, listLines int) {
	if height >= 3 {
		headerLines = 1
	}
	return headerLines, max(height-headerLines, 1)
}

// layoutFor returns the cached layout, rebuilding only the parts invalidated
// by SetEntries, a width change, a theme change or a filter change.
func (t *Timeline) layoutFor(width int, th *theme.Theme) *timelineLayout {
	l := &t.layout
	if l.version != t.version {
		l.version = t.version
		l.countsValid = false
		l.filterValid = false
		l.prefixValid = false
		l.cache.reset()
	}
	if l.width != width {
		l.width = width
		l.countsValid = false
		l.prefixValid = false
		l.cache.reset()
	}
	if l.theme != th {
		l.theme = th
		l.cache.reset()
	}
	if !l.filterValid || l.filterName != t.filterName {
		t.buildFilter(l)
	}
	if !l.countsValid {
		if cap(l.counts) < len(t.entries) {
			l.counts = make([]int, len(t.entries))
		} else {
			l.counts = l.counts[:len(t.entries)]
		}
		for i := range t.entries {
			l.counts[i] = entryLineCount(t.entries[i], width)
		}
		l.countsValid = true
		l.prefixValid = false
	}
	if !l.prefixValid {
		n := l.visibleCount(t)
		if cap(l.prefix) < n+1 {
			l.prefix = make([]int, n+1)
		} else {
			l.prefix = l.prefix[:n+1]
		}
		total, unread := 0, 0
		for k := range n {
			index := l.entryIndex(k)
			l.prefix[k] = total
			total += l.counts[index]
			if entryUnread(t.entries[index]) {
				unread++
			}
		}
		l.prefix[n] = total
		l.total, l.unread = total, unread
		l.prefixValid = true
	}
	return l
}

func (t *Timeline) buildFilter(l *timelineLayout) {
	l.filterName = t.filterName
	l.filterValid = true
	l.prefixValid = false
	if t.filterName == "" {
		// A nil filtered slice means "all entries"; it keeps the common path
		// allocation free.
		l.filtered = nil
		return
	}
	if cap(l.filtered) >= len(t.entries) {
		l.filtered = l.filtered[:0]
	} else {
		l.filtered = make([]int, 0, len(t.entries)/4+1)
	}
	for i, entry := range t.entries {
		if entry.Agent == t.filterName {
			l.filtered = append(l.filtered, i)
		}
	}
}

// visibleCount is the number of entries the current filter lets through.
func (l *timelineLayout) visibleCount(t *Timeline) int {
	if l.filtered != nil {
		return len(l.filtered)
	}
	return len(t.entries)
}

// entryIndex maps a visible index to an entry index, without copying entries
// for the unfiltered case.
func (l *timelineLayout) entryIndex(visible int) int {
	if l.filtered != nil {
		return l.filtered[visible]
	}
	return visible
}

// effectiveOffset is the line offset Render shows this frame. Following always
// pins the window to the tail; otherwise the stored offset is clamped without
// rewriting it, so a resize cannot silently change the user's position.
func (t *Timeline) effectiveOffset(maxOffset int) int {
	if t.follow || t.offset < 0 {
		return maxOffset
	}
	return min(max(t.offset, 0), maxOffset)
}

// Render draws at most Env.Height lines of at most Env.Width cells. Only the
// entries intersecting the visible window are rendered; everything else comes
// from per-entry line counts. Scrolling is line based and survives resizes.
func (t *Timeline) Render(env overlay.Env) []string {
	width, height := env.Width, env.Height
	if width <= 0 || height <= 0 {
		return nil
	}
	th := envTheme(env)
	headerLines, listLines := timelineGeometry(height)
	layout := t.layoutFor(width, th)

	lines := make([]string, 0, height)
	if headerLines > 0 {
		lines = append(lines, t.headerLine(th, width, layout))
	}
	if layout.total == 0 {
		t.maxOffset, t.page = 0, listLines
		for _, line := range t.emptyLines(th, width, listLines) {
			if len(lines) >= height {
				break
			}
			lines = append(lines, line)
		}
		return lines
	}

	maxOffset := max(layout.total-listLines, 0)
	// Only layout metrics used by Handle are stored. t.offset and t.follow are
	// never written here; effectiveOffset clamps locally, so a frame cannot
	// silently move the user's scroll position.
	t.maxOffset = maxOffset
	t.page = listLines

	offset := t.effectiveOffset(maxOffset)
	end := min(offset+listLines, layout.total)
	// The first visible entry is the one whose cumulative start is at or
	// before offset.
	first := sort.Search(len(layout.prefix), func(i int) bool { return layout.prefix[i] > offset }) - 1
	if first < 0 {
		first = 0
	}
	visible := layout.visibleCount(t)
	used := 0
	for index := first; index < visible && used < end-offset; index++ {
		block := t.entryLinesCached(layout, index, th, width, listLines)
		start := 0
		if index == first {
			start = offset - layout.prefix[index]
		}
		if start >= len(block) {
			continue
		}
		take := min(len(block)-start, end-offset-used)
		lines = append(lines, block[start:start+take]...)
		used += take
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}

func (t *Timeline) entryLinesCached(layout *timelineLayout, index int, th *theme.Theme, width, listLines int) []string {
	entryIndex := layout.entryIndex(index)
	if block, ok := layout.cache.get(entryIndex); ok {
		return block
	}
	block := t.entryLines(th, t.entries[entryIndex], width)
	layout.cache.put(entryIndex, block, 2*listLines+64)
	return block
}

// CacheStats reports the virtualized rendering cache. Render populates it with
// the visible window only.
func (t *Timeline) CacheStats() CacheStats {
	entries := len(t.entries)
	if t.layout.filterValid && t.layout.filterName == t.filterName && t.layout.filtered != nil {
		entries = len(t.layout.filtered)
	}
	lines := 0
	for _, block := range t.layout.cache.data {
		lines += len(block)
	}
	return CacheStats{Entries: entries, Rendered: t.layout.cache.len(), Lines: lines}
}

func (t *Timeline) headerLine(th *theme.Theme, width int, layout *timelineLayout) string {
	left := "all agents"
	leftStyle := th.Muted
	if t.filterName != "" {
		left = "agent: " + textsafe.OneLine(t.filterName)
		leftStyle = th.Accent
	}
	count := layout.visibleCount(t)
	right := fmt.Sprintf("%d %s", count, entryNoun(count))
	if layout.unread > 0 {
		right += fmt.Sprintf(", %d unread", layout.unread)
	}
	return spread(leftStyle.Render(left), th.Faint.Render(right), width)
}

func (t *Timeline) emptyLines(th *theme.Theme, width, height int) []string {
	head, hint := "No activity yet", "Delegation, messages, tool calls and results appear here."
	if t.filterName != "" {
		head = "No entries for " + textsafe.OneLine(t.filterName)
		hint = "Press tab to show all agents."
	}
	lines := []string{
		fit(th.Text.Bold(true).Render(head), width),
		"",
		fit(th.Faint.Render(hint), width),
	}
	if height > len(lines)+2 {
		top := max((height-len(lines))/3, 0)
		lines = append(make([]string, top), lines...)
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}

// entryChrome is the measured, style-free layout of one entry. Render uses it
// to build the prefix and the measurement pass uses it to count wrapped lines
// without materializing styled strings, which keeps both paths in sync.
type entryChrome struct {
	kind        string
	tag         string
	agent       string
	timeText    string
	wide        bool
	tagWidth    int
	agentWidth  int
	prefixWidth int
	textWidth   int
	separate    bool

	includeAgent bool
	includeKind  bool
	includeTag   bool
}

func entryChromeFor(entry Entry, width int) entryChrome {
	return buildEntryChrome(entry, width, true)
}

// measureEntryChrome skips formatting the timestamp; line counts only need its
// cell width, so the cold measurement pass allocates nothing per entry.
func measureEntryChrome(entry Entry, width int) entryChrome {
	return buildEntryChrome(entry, width, false)
}

func buildEntryChrome(entry Entry, width int, render bool) entryChrome {
	var c entryChrome
	status := textsafe.OneLine(entry.Status)
	c.tagWidth = 14
	hasTag := status != "" && !strings.EqualFold(status, "ok")
	if hasTag && render {
		c.tag = "[" + status + "]"
	}
	c.kind = entryKind(entry.Kind)
	c.agent = textsafe.OneLine(entry.Agent)
	if c.agent == "" {
		c.agent = "system"
	}
	timeBase := 8 // "--:--:--" or "15:04:05"
	if !entry.At.IsZero() && width < 40 {
		timeBase = 5 // "15:04"
	}
	timeCol := min(timeBase, max(width/3, 3))
	if render {
		c.timeText = "--:--:--"
		if !entry.At.IsZero() {
			if width >= 40 {
				c.timeText = entry.At.Format("15:04:05")
			} else {
				c.timeText = entry.At.Format("15:04")
			}
		}
		c.timeText = truncate(c.timeText, max(width/3, 3))
	}

	c.wide = width >= 88
	if width >= 28 {
		c.agentWidth = min(18, max(8, width/4))
	}
	tagCol := 0
	if hasTag {
		switch {
		case render:
			tagCol = cellWidth(Preview(c.tag, c.tagWidth))
		case asciiString(status):
			tagCol = min(len(status)+2, c.tagWidth)
		default:
			tagCol = cellWidth(Preview("["+status+"]", c.tagWidth))
		}
	}
	agentCol := 0
	if c.agentWidth > 0 {
		agentCol = cellWidth(Preview(c.agent, c.agentWidth))
	}
	kindCol := cellWidth(kindLabel(c.kind))

	c.includeAgent, c.includeKind, c.includeTag = c.agentWidth > 0, true, hasTag
	c.prefixWidth = entryPrefixWidth(timeCol, agentCol, kindCol, tagCol, c.wide, c.includeAgent, true, c.includeTag)
	if c.prefixWidth > width-8 {
		c.includeAgent, c.includeKind, c.includeTag = c.agentWidth > 0, false, false
		c.prefixWidth = entryPrefixWidth(timeCol, agentCol, kindCol, tagCol, c.wide, c.includeAgent, false, false)
	}
	if c.prefixWidth > width-8 {
		c.includeAgent, c.includeKind, c.includeTag = false, false, false
		c.prefixWidth = entryPrefixWidth(timeCol, agentCol, kindCol, tagCol, c.wide, false, false, false)
	}
	c.textWidth = width - c.prefixWidth - 1
	if c.textWidth < 8 {
		c.separate = true
		c.textWidth = max(width-2, 1)
	}
	return c
}

// entryPrefixWidth measures the styled prefix row. Parts are joined by single
// spaces: marker, time, glyph and then the optional agent, kind and status
// columns. Keeping this arithmetic out of a closure avoids one allocation per
// entry in the cold measurement pass.
func entryPrefixWidth(timeCol, agentCol, kindCol, tagCol int, wide, withAgent, withKind, withTag bool) int {
	parts, cells := 3, 1+timeCol+1
	if withAgent {
		parts++
		cells += agentCol
	}
	if withKind && wide {
		parts++
		cells += kindCol
	}
	if withTag {
		parts++
		cells += tagCol
	}
	return cells + parts - 1
}

func asciiString(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] >= 0x80 {
			return false
		}
	}
	return true
}

// entryLineCount mirrors entryLines' wrapping decisions and returns the number
// of screen lines the entry occupies. It is the only work Render does for
// entries outside the visible window.
func entryLineCount(entry Entry, width int) int {
	chrome := measureEntryChrome(entry, width)
	text := textsafe.OneLine(entry.Text)
	if text == "" {
		return 1
	}
	wrapped := wrappedLineCount(text, chrome.textWidth)
	if wrapped <= 0 {
		return 1
	}
	if chrome.separate {
		return wrapped + 1
	}
	return wrapped
}

// wrappedLineCount counts the lines wrapPlain would produce without splitting
// the wrapped text into a slice. Plain ASCII text (the common case) is walked
// in one pass with the same greedy word-wrap rules as xansi.Wrap, so measuring
// 100k entries allocates nothing. Anything with wide characters or ANSI falls
// back to the real wrapper to stay exact.
func wrappedLineCount(text string, width int) int {
	if width <= 0 || text == "" {
		return 0
	}
	if lines := asciiWrapLines(text, width); lines >= 0 {
		return lines
	}
	// Wide characters, tabs and ANSI need the real wrapper to stay exact.
	return strings.Count(xansi.Wrap(strings.ReplaceAll(text, "\t", "    "), width, ""), "\n") + 1
}

// asciiWrapLines mirrors xansi.Wrap for printable ASCII without breakpoints.
// It models the same word/space buffers as widths and counts line breaks. It
// returns -1 as soon as the text needs the slower ANSI/grapheme-aware wrapper;
// the common case walks the bytes once without allocating.
func asciiWrapLines(text string, width int) int {
	lines, curWidth, wordLen, spaceWidth := 1, 0, 0, 0
	flushWord := func() {
		if wordLen == 0 {
			return
		}
		curWidth += spaceWidth + wordLen
		spaceWidth, wordLen = 0, 0
	}
	newline := func() {
		lines++
		curWidth, spaceWidth = 0, 0
	}
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c < 0x20 || c >= 0x80:
			return -1
		case c == ' ':
			flushWord()
			spaceWidth++
		case c == '-':
			curWidth += spaceWidth
			spaceWidth = 0
			if curWidth+wordLen >= width {
				wordLen++
			} else {
				flushWord()
				curWidth++
			}
		default:
			if curWidth == width {
				newline()
			}
			wordLen++
			if wordLen == width {
				flushWord()
			}
			if curWidth+wordLen+spaceWidth > width {
				newline()
			}
		}
	}
	flushWord()
	return lines
}

func (t *Timeline) entryLines(th *theme.Theme, entry Entry, width int) []string {
	chrome := entryChromeFor(entry, width)
	glyph, iconStyle := entryIcon(th, entry)
	marker := th.Accent.Bold(true).Render("●")
	if !entryUnread(entry) {
		marker = " "
	}

	parts := []string{marker, th.Faint.Render(chrome.timeText), iconStyle.Render(glyph)}
	if chrome.includeAgent {
		parts = append(parts, th.Agent.Render(Preview(chrome.agent, chrome.agentWidth)))
	}
	if chrome.includeKind && chrome.wide {
		parts = append(parts, th.Faint.Render(kindLabel(chrome.kind)))
	}
	if chrome.includeTag && chrome.tag != "" {
		parts = append(parts, entryStatusStyle(th, entry.Status).Render(Preview(chrome.tag, chrome.tagWidth)))
	}
	prefix := strings.Join(parts, " ")
	prefixWidth := chrome.prefixWidth

	text := textsafe.OneLine(entry.Text)
	textStyle := th.Text
	switch {
	case blockedStatus(entry.Status):
		textStyle = th.Warning
	case failedStatus(entry.Status, ""):
		textStyle = th.Error
	case chrome.kind == KindError:
		textStyle = th.Error
	case chrome.kind == KindTool:
		textStyle = th.Muted
	}
	wrapped := wrapPlain(text, chrome.textWidth)
	if len(wrapped) == 0 {
		return []string{fit(prefix, width)}
	}

	out := make([]string, 0, len(wrapped)+1)
	indent := strings.Repeat(" ", prefixWidth+1)
	if chrome.separate {
		out = append(out, fit(prefix, width))
		indent = "  "
	}
	for i, chunk := range wrapped {
		switch {
		case chrome.separate:
			out = append(out, fit(indent+textStyle.Render(chunk), width))
		case i == 0:
			out = append(out, fit(prefix+" "+textStyle.Render(chunk), width))
		default:
			out = append(out, fit(indent+textStyle.Render(chunk), width))
		}
	}
	return out
}

func entryIcon(th *theme.Theme, entry Entry) (string, lipgloss.Style) {
	switch {
	case blockedStatus(entry.Status):
		return "⊘", th.Warning
	case failedStatus(entry.Status, ""):
		return "✖", th.Error
	}
	switch entryKind(entry.Kind) {
	case KindDelegation:
		return "↳", th.Agent
	case KindMessage:
		return "✉", th.Agent
	case KindTool:
		return "⚙", th.Muted
	case KindResult:
		return "✔", th.Success
	case KindError:
		return "✖", th.Error
	default:
		return "•", th.Muted
	}
}

func entryStatusStyle(th *theme.Theme, status string) lipgloss.Style {
	switch {
	case blockedStatus(status):
		return th.Warning
	case failedStatus(status, ""):
		return th.Error
	}
	switch foldStatus(status) {
	case "running", "starting", "queued":
		return th.Accent
	case "completed", "complete", "done", "success":
		return th.Success
	case "idle", "stopped", "interrupted", "cancelled", "canceled":
		return th.Muted
	default:
		return th.Faint
	}
}

// entryKind normalizes common spellings so the app can record spawn events
// without matching this package's constants exactly.
func entryKind(kind string) string {
	switch foldStatus(kind) {
	case KindDelegation, "delegate", "spawn", "subagent":
		return KindDelegation
	case KindMessage, "msg", "send", "inbox":
		return KindMessage
	case KindTool, "tool-call", "tool_call", "toolcall":
		return KindTool
	case KindResult, "done", "completion", "complete":
		return KindResult
	case KindError, "failure", "failed":
		return KindError
	default:
		return foldStatus(kind)
	}
}

func kindLabel(kind string) string {
	switch kind {
	case KindDelegation:
		return "delegation"
	case KindMessage:
		return "message"
	case KindTool:
		return "tool"
	case KindResult:
		return "result"
	case KindError:
		return "error"
	default:
		if kind == "" {
			return "event"
		}
		// Unknown kinds come from app data and can carry control characters;
		// the label is terminal-facing.
		return textsafe.OneLine(kind)
	}
}

// entryUnread accepts either the explicit Unread flag or a Status of
// "unread", so apps that already model unread state in Status integrate
// without an extra field.
func entryUnread(entry Entry) bool {
	return entry.Unread || strings.Contains(foldStatus(entry.Status), "unread")
}

func entryNoun(n int) string {
	if n == 1 {
		return "entry"
	}
	return "entries"
}

// Footer is the hint row under the timeline. When the feed is taller than the
// window it also shows how many lines are hidden above and below, so scrolling
// is visible.
func (t *Timeline) Footer(env overlay.Env) string {
	if env.Width <= 0 {
		return ""
	}
	th := envTheme(env)
	var hints string
	switch {
	case env.Width >= 70:
		hints = "tab filter, j/k scroll, pgup/pgdown page, home/end, esc close"
	case env.Width >= 44:
		hints = "tab, j/k, pgup/dn, home/end, esc"
	case env.Width >= 24:
		hints = "tab, j/k, esc"
	default:
		hints = "esc"
	}
	if position := t.scrollPosition(th, env); position != "" {
		// Keep the position visible and let the hint side truncate first.
		return fit(spread(th.Accent.Render(position), th.Faint.Render(hints), env.Width), env.Width)
	}
	return fit(th.Faint.Render(hints), env.Width)
}

// scrollPosition summarizes the hidden visual lines when content exceeds the
// window: "↑ 12 more", "↓ 34 more" or "↑12 ↓34" in the middle. It derives the
// viewport from the same cached layout Render uses and never mutates state.
func (t *Timeline) scrollPosition(th *theme.Theme, env overlay.Env) string {
	if env.Height <= 0 {
		return ""
	}
	_, listLines := timelineGeometry(env.Height)
	layout := t.layoutFor(env.Width, th)
	maxOffset := max(layout.total-listLines, 0)
	if maxOffset <= 0 {
		return ""
	}
	offset := t.effectiveOffset(maxOffset)
	above := offset
	below := max(maxOffset-offset, 0)
	switch {
	case above > 0 && below > 0:
		return fmt.Sprintf("↑%d ↓%d", above, below)
	case above > 0:
		return fmt.Sprintf("↑ %d more", above)
	case below > 0:
		return fmt.Sprintf("↓ %d more", below)
	default:
		return ""
	}
}

// Cursor reports no caret; the timeline is not a text input.
func (t *Timeline) Cursor(overlay.Env) (overlay.Cursor, bool) { return overlay.Cursor{}, false }
