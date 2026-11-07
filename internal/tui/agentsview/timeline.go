package agentsview

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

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

func (t *Timeline) filtered() []Entry {
	if t.filterName == "" {
		return t.entries
	}
	out := make([]Entry, 0, len(t.entries))
	for _, entry := range t.entries {
		if entry.Agent == t.filterName {
			out = append(out, entry)
		}
	}
	return out
}

// Render draws at most Env.Height lines of at most Env.Width cells. Scrolling
// is line based and survives terminal resizes.
func (t *Timeline) Render(env overlay.Env) []string {
	width, height := env.Width, env.Height
	if width <= 0 || height <= 0 {
		return nil
	}
	th := envTheme(env)
	entries := t.filtered()

	headerLines := 0
	if height >= 3 {
		headerLines = 1
	}
	listLines := max(height-headerLines, 1)
	lines := make([]string, 0, height)
	if headerLines > 0 {
		lines = append(lines, t.headerLine(th, width, entries))
	}

	if len(entries) == 0 {
		t.maxOffset, t.page = 0, max(listLines, 1)
		t.offset, t.follow = 0, true
		for _, line := range t.emptyLines(th, width, listLines) {
			if len(lines) >= height {
				break
			}
			lines = append(lines, line)
		}
		return lines
	}

	all := make([]string, 0, len(entries)*2)
	for _, entry := range entries {
		all = append(all, t.entryLines(th, entry, width)...)
	}
	t.maxOffset = max(len(all)-listLines, 0)
	t.page = max(listLines, 1)

	if t.follow || t.offset < 0 {
		t.offset = t.maxOffset
		t.follow = true
	}
	t.offset = min(max(t.offset, 0), t.maxOffset)
	end := min(t.offset+listLines, len(all))
	lines = append(lines, all[t.offset:end]...)
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}

func (t *Timeline) headerLine(th *theme.Theme, width int, entries []Entry) string {
	left := "all agents"
	leftStyle := th.Muted
	if t.filterName != "" {
		left = "agent: " + t.filterName
		leftStyle = th.Accent
	}
	unread := 0
	for _, entry := range entries {
		if entryUnread(entry) {
			unread++
		}
	}
	right := fmt.Sprintf("%d %s", len(entries), entryNoun(len(entries)))
	if unread > 0 {
		right += fmt.Sprintf(" · %d unread", unread)
	}
	return spread(leftStyle.Render(left), th.Faint.Render(right), width)
}

func (t *Timeline) emptyLines(th *theme.Theme, width, height int) []string {
	head, hint := "No activity yet", "Delegation, messages, tool calls and results appear here."
	if t.filterName != "" {
		head = "No entries for " + t.filterName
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

func (t *Timeline) entryLines(th *theme.Theme, entry Entry, width int) []string {
	glyph, iconStyle := entryIcon(th, entry)
	status := oneLine(entry.Status)
	tag := ""
	if status != "" && !strings.EqualFold(status, "ok") {
		tag = "[" + status + "]"
	}
	kind := entryKind(entry.Kind)
	agent := oneLine(entry.Agent)
	if agent == "" {
		agent = "system"
	}
	timeText := "--:--:--"
	if !entry.At.IsZero() {
		if width >= 40 {
			timeText = entry.At.Format("15:04:05")
		} else {
			timeText = entry.At.Format("15:04")
		}
	}
	timeText = truncate(timeText, max(width/3, 3))

	marker := th.Accent.Bold(true).Render("●")
	if !entryUnread(entry) {
		marker = " "
	}

	wide := width >= 88
	tagWidth := 14
	agentWidth := 0
	if width >= 28 {
		agentWidth = min(18, max(8, width/4))
	}

	build := func(includeAgent, includeKind, includeTag bool) (string, int) {
		parts := []string{marker, th.Faint.Render(timeText), iconStyle.Render(glyph)}
		if includeAgent {
			parts = append(parts, th.Agent.Render(Preview(agent, agentWidth)))
		}
		if includeKind && wide {
			parts = append(parts, th.Faint.Render(kindLabel(kind)))
		}
		if includeTag && tag != "" {
			parts = append(parts, entryStatusStyle(th, entry.Status).Render(Preview(tag, tagWidth)))
		}
		prefix := strings.Join(parts, " ")
		return prefix, lipgloss.Width(prefix)
	}

	prefix, prefixWidth := build(agentWidth > 0, true, tag != "")
	if prefixWidth > width-8 {
		prefix, prefixWidth = build(agentWidth > 0, false, false)
	}
	if prefixWidth > width-8 {
		prefix, prefixWidth = build(false, false, false)
	}
	separate := false
	textWidth := width - prefixWidth - 1
	if textWidth < 8 {
		separate = true
		textWidth = max(width-2, 1)
	}

	text := oneLine(entry.Text)
	textStyle := th.Text
	switch {
	case blockedStatus(entry.Status):
		textStyle = th.Warning
	case failedStatus(entry.Status, ""):
		textStyle = th.Error
	case kind == KindError:
		textStyle = th.Error
	case kind == KindTool:
		textStyle = th.Muted
	}
	wrapped := wrapPlain(text, textWidth)
	if len(wrapped) == 0 {
		return []string{fit(prefix, width)}
	}

	out := make([]string, 0, len(wrapped)+1)
	indent := strings.Repeat(" ", prefixWidth+1)
	if separate {
		out = append(out, fit(prefix, width))
		indent = "  "
		if textWidth > width-2 {
			textWidth = max(width-2, 1)
		}
		wrapped = wrapPlain(text, textWidth)
	}
	for i, chunk := range wrapped {
		switch {
		case separate:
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
		return kind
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
		hints = "tab filter · j/k scroll · pgup/pgdown page · home/end · esc close"
	case env.Width >= 44:
		hints = "tab · j/k · pgup/dn · home/end · esc"
	case env.Width >= 24:
		hints = "tab · j/k · esc"
	default:
		hints = "esc"
	}
	if position := t.scrollPosition(); position != "" {
		// Keep the position visible and let the hint side truncate first.
		return fit(spread(th.Accent.Render(position), th.Faint.Render(hints), env.Width), env.Width)
	}
	return fit(th.Faint.Render(hints), env.Width)
}

// scrollPosition summarizes the hidden visual lines when content exceeds the
// window: "↑ 12 more", "↓ 34 more" or "↑12 ↓34" in the middle.
func (t *Timeline) scrollPosition() string {
	if t.maxOffset <= 0 {
		return ""
	}
	offset := min(max(t.offset, 0), t.maxOffset)
	above := offset
	below := max(t.maxOffset-offset, 0)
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
