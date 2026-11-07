package agentsview

import (
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/textsafe"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// Overview is the team roster modal. Rows are the root agent followed by every
// descendant in tree order, with the selected agent's details below the list.
//
// Keys: j/k or up/down move the selection (wrapping), pgup/pgdown page,
// home/end or g/G jump, enter opens the selected agent, r returns to the lead
// without interrupting anyone and esc closes. It intentionally has no
// interrupt key: interrupting is destructive and belongs in the agent view.
type Overview struct {
	rows     []overviewRow
	unread   map[string]int
	current  string
	selected int
	offset   int
	page     int

	// version changes with Set so row line caches can be reused between
	// frames and dropped when the team snapshot changes.
	version     uint64
	working     int
	unreadTotal int
	hasTeam     bool
	cache       overviewRowCache
}

type overviewRow struct {
	view  client.AgentView
	depth int
}

// overviewRowCache holds rendered lines for recently visible rows. Width and
// theme are part of the cache generation because they change every cell.
type overviewRowCache struct {
	width   int
	theme   *theme.Theme
	version uint64
	cache   boundedCache[overviewCachedRow]
}

type overviewCachedRow struct {
	key   overviewRowKey
	lines []string
}

// overviewRowKey covers the per-frame inputs that can change a row without a
// new team snapshot: selection, unread count, elapsed time and spinner frame.
type overviewRowKey struct {
	selected bool
	unread   int
	elapsed  string
	icon     string
}

type overviewNode struct {
	view     client.AgentView
	parent   string
	children []*overviewNode
}

var _ overlay.Modal = (*Overview)(nil)

// NewOverview returns an empty overview. Feed it with Set.
func NewOverview() *Overview {
	return &Overview{unread: map[string]int{}, page: 1}
}

// Set replaces the roster. unread is keyed by agent name (client.AgentView.ID
// also works); current is the agent the app is currently viewing. When current
// changes the selection follows it, otherwise the user's selection survives
// team updates.
func (o *Overview) Set(views []client.AgentView, unread map[string]int, current string) {
	previous := ""
	if view, ok := o.Selected(); ok {
		previous = view.Name
	}

	o.rows = buildOverviewRows(append([]client.AgentView(nil), views...))
	o.unread = make(map[string]int, len(unread))
	for name, count := range unread {
		if count > 0 {
			o.unread[name] = count
		}
	}
	o.version++
	o.cache.cache.reset()
	o.recount()

	jumped := current != o.current
	o.current = current

	switch {
	case jumped && current == "":
		// Empty current means the app is back on the lead's transcript.
		o.selected = 0
	case jumped:
		if index, ok := o.index(current); ok {
			o.selected = index
		}
	default:
		if index, ok := o.index(previous); ok {
			o.selected = index
		} else {
			o.selected = 0
		}
	}
	if o.selected >= len(o.rows) {
		o.selected = max(len(o.rows)-1, 0)
	}
	if o.selected < 0 {
		o.selected = 0
	}
}

// Selected reports the highlighted agent.
func (o *Overview) Selected() (client.AgentView, bool) {
	if o.selected < 0 || o.selected >= len(o.rows) {
		return client.AgentView{}, false
	}
	return o.rows[o.selected].view, true
}

func (o *Overview) index(name string) (int, bool) {
	if name == "" {
		return 0, false
	}
	for i, row := range o.rows {
		if row.view.Name == name || row.view.ID == name {
			return i, true
		}
	}
	return 0, false
}

func (o *Overview) unreadFor(view client.AgentView) int {
	if count := o.unread[view.Name]; count > 0 {
		return count
	}
	return o.unread[view.ID]
}

// recount caches the header totals and the empty-state decision. Both depend
// only on the roster and unread map, so a frame never scans every row.
func (o *Overview) recount() {
	o.working, o.unreadTotal, o.hasTeam = 0, 0, false
	for _, row := range o.rows {
		if row.view.Working() {
			o.working++
		}
		o.unreadTotal += o.unreadFor(row.view)
		if row.depth > 0 {
			o.hasTeam = true
		}
	}
}

// Kind places the roster as a centered dialog.
func (o *Overview) Kind() overlay.Kind { return overlay.Center }

// Title is shown in the modal frame.
func (o *Overview) Title() string { return "Agents" }

// Handle routes keys and wheel input. Returned event kinds are "open"
// (Value is the selected agent name), "return" (hand back to the lead without
// interrupting) and "close".
func (o *Overview) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "j", "down":
			o.move(1)
			return overlay.Event{}, nil, true
		case "k", "up":
			o.move(-1)
			return overlay.Event{}, nil, true
		case "pgdown":
			o.moveClamped(o.page)
			return overlay.Event{}, nil, true
		case "pgup":
			o.moveClamped(-o.page)
			return overlay.Event{}, nil, true
		case "home", "g":
			o.jump(0)
			return overlay.Event{}, nil, true
		case "end", "G":
			o.jump(max(len(o.rows)-1, 0))
			return overlay.Event{}, nil, true
		case "enter":
			if view, ok := o.Selected(); ok {
				return overlay.Event{Kind: "open", Value: view.Name}, nil, true
			}
			return overlay.Event{}, nil, true
		case "r":
			return overlay.Event{Kind: "return"}, nil, true
		case "esc":
			return overlay.Close(), nil, true
		}
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			o.moveClamped(-3)
			return overlay.Event{}, nil, true
		case tea.MouseWheelDown:
			o.moveClamped(3)
			return overlay.Event{}, nil, true
		default:
			return overlay.Event{}, nil, false
		}
	case tea.MouseClickMsg:
		// Swallow clicks so they never reach the transcript behind the modal.
		return overlay.Event{}, nil, true
	case tea.PasteMsg:
		// The overview has no text input; paste must not leak to the composer.
		return overlay.Event{}, nil, true
	}
	return overlay.Event{}, nil, false
}

func (o *Overview) move(delta int) {
	if len(o.rows) == 0 {
		return
	}
	o.selected = ((o.selected+delta)%len(o.rows) + len(o.rows)) % len(o.rows)
}

func (o *Overview) moveClamped(delta int) { o.jump(o.selected + delta) }

func (o *Overview) jump(index int) {
	if len(o.rows) == 0 {
		o.selected = 0
		return
	}
	o.selected = min(max(index, 0), len(o.rows)-1)
}

// Render draws at most Env.Height lines of at most Env.Width cells. The
// selected row is kept inside the visible window as the terminal is resized.
func (o *Overview) Render(env overlay.Env) []string {
	width, height := env.Width, env.Height
	if width <= 0 || height <= 0 {
		return nil
	}
	t := envTheme(env)
	if !o.hasTeam {
		return o.renderEmpty(t, width, height)
	}

	headerLines := 0
	if height >= 3 {
		headerLines = 1
	}
	detailLines := 0
	switch {
	case height >= 16 && width >= 24:
		detailLines = 5
	case height >= 12 && width >= 24:
		detailLines = 3
	case height >= 8 && width >= 24:
		detailLines = 2
	}
	listLines := height - headerLines - detailLines
	if listLines < 1 {
		listLines = max(height-headerLines, 1)
		detailLines = 0
	}
	if listLines+headerLines+detailLines > height {
		listLines = max(height-headerLines-detailLines, 1)
	}

	// Wide rows are one line tall and narrow rows are two, so the window
	// geometry is known without rendering every row first.
	rowLines := 1
	if width < 44 {
		rowLines = 2
	}
	offset := o.visibleOffset(listLines, rowLines)
	// offset is the viewport anchor used to keep the next frame's scroll
	// minimal as the selection moves; selection itself is never touched here.
	o.offset = offset
	o.page = max(1, listLines)

	lines := make([]string, 0, height)
	if headerLines > 0 {
		lines = append(lines, o.headerLine(t, width))
	}
	used := 0
	for i := offset; i < len(o.rows) && used < listLines; i++ {
		for _, line := range o.renderRowCached(t, env, i, i == o.selected, width, listLines) {
			if used >= listLines {
				break
			}
			lines = append(lines, line)
			used++
		}
	}
	if detailLines > 0 {
		for used < listLines {
			lines = append(lines, "")
			used++
		}
		if view, ok := o.Selected(); ok {
			lines = append(lines, o.detailLines(t, view, width, detailLines)...)
		}
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}

// visibleOffset chooses the first row so the selected block is fully visible
// in listLines, scrolling the minimum amount. All rows have the same height,
// so this is arithmetic instead of walking every visible block.
func (o *Overview) visibleOffset(listLines, rowLines int) int {
	if len(o.rows) == 0 || rowLines <= 0 {
		return 0
	}
	offset := min(max(o.offset, 0), len(o.rows)-1)
	if o.selected < offset {
		offset = o.selected
	}
	if o.selected <= offset {
		return offset
	}
	fit := listLines / rowLines
	if fit <= 0 {
		return o.selected
	}
	if first := o.selected + 1 - fit; first > offset {
		return min(first, o.selected)
	}
	return offset
}

// renderRowCached materializes one row and remembers it for the next frame.
// Only the visible window is rendered; the cache is bounded by the window.
func (o *Overview) renderRowCached(t *theme.Theme, env overlay.Env, index int, selected bool, width, listLines int) []string {
	row := o.rows[index]
	if o.cache.version != o.version || o.cache.width != width || o.cache.theme != t {
		o.cache.version, o.cache.width, o.cache.theme = o.version, width, t
		o.cache.cache.reset()
	}
	icon, _ := agentIcon(t, row.view, env.Frame)
	key := overviewRowKey{
		selected: selected,
		unread:   o.unreadFor(row.view),
		elapsed:  Elapsed(env.Now, row.view.StartedAt),
		icon:     icon,
	}
	if cached, ok := o.cache.cache.get(index); ok && cached.key == key {
		return cached.lines
	}
	lines := o.renderRow(t, env, row, selected, width)
	o.cache.cache.put(index, overviewCachedRow{key: key, lines: lines}, 2*listLines+64)
	return lines
}

// CacheStats reports the virtualized rendering cache. Render populates it with
// the visible window only.
func (o *Overview) CacheStats() CacheStats {
	lines := 0
	for _, block := range o.cache.cache.data {
		lines += len(block.lines)
	}
	return CacheStats{Entries: len(o.rows), Rendered: o.cache.cache.len(), Lines: lines}
}

func (o *Overview) headerLine(t *theme.Theme, width int) string {
	label := fmt.Sprintf("%d %s", len(o.rows), plural(len(o.rows), "agent"))
	if o.working > 0 {
		label += fmt.Sprintf(", %d working", o.working)
	}
	if o.unreadTotal > 0 {
		label += fmt.Sprintf(", %d unread", o.unreadTotal)
	}
	return fit(t.Faint.Render(label), width)
}

func (o *Overview) renderEmpty(t *theme.Theme, width, height int) []string {
	lines := []string{
		fit(t.Text.Bold(true).Render("No subagents yet"), width),
		"",
		fit(t.Faint.Render("Ask the lead to delegate work with the subagent tool."), width),
		fit(t.Faint.Render("Agents appear here with their task, activity and results."), width),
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

func (o *Overview) renderRow(t *theme.Theme, env overlay.Env, row overviewRow, selected bool, width int) []string {
	view := row.view
	base := t.Text
	if selected {
		base = t.Selected
	}
	marker := base.Render("  ")
	if selected {
		marker = t.Accent.Inherit(base).Bold(true).Render("▸ ")
	}
	prefix := treePrefix(row.depth, width)
	nameStyle := t.Agent.Inherit(base).Bold(true)
	if row.depth == 0 {
		nameStyle = t.Accent.Inherit(base).Bold(true)
	}
	description := textsafe.OneLine(view.Description)
	if description == "" {
		description = textsafe.OneLine(view.Status)
	}
	activity := statusActivity(view)
	activityStyle := t.Muted.Inherit(base)
	switch {
	case blockedStatus(view.Status):
		activityStyle = t.Warning.Inherit(base)
	case failedStatus(view.Status, view.LastError):
		activityStyle = t.Error.Inherit(base)
	}
	elapsed := Elapsed(env.Now, view.StartedAt)
	unread := o.unreadFor(view)
	tokens := ""
	if used := contextUsed(view); used > 0 {
		tokens = compact(used)
	}
	icon, iconStyle := agentIcon(t, view, env.Frame)
	iconStyle = iconStyle.Inherit(base)
	glyph := iconStyle.Render(icon)
	indent := base.Render(prefix)

	if width < 44 {
		return o.renderNarrowRow(t, row, width, base, marker, indent, glyph, nameStyle, description, elapsed, unread)
	}

	activityWidth := 10
	if width >= 76 {
		activityWidth = 16
	}
	if width < 60 {
		activityWidth = min(activityWidth, 8)
	}
	elapsedWidth := 7
	unreadWidth := 6
	tokensWidth := 0
	if width >= 60 {
		tokensWidth = 6
	}
	separators := 2 // left→elapsed, elapsed→unread
	if activityWidth > 0 {
		separators++
	}
	if tokensWidth > 0 {
		separators++
	}
	leftWidth := width - activityWidth - elapsedWidth - unreadWidth - tokensWidth - separators
	if leftWidth < 12 {
		activityWidth = 0
		separators = 2
		leftWidth = width - elapsedWidth - unreadWidth - separators
	}

	nameWidth := max(leftWidth-4-lipgloss.Width(indent), 1)
	left := marker + indent + glyph + base.Render(" ") + nameAndTask(base, nameStyle, t.Muted.Inherit(base), view.Name, description, nameWidth)
	left = fitBg(base, left, leftWidth)
	parts := []string{left}
	if activityWidth > 0 {
		parts = append(parts, fitBg(base, activityStyle.Render(Preview(activity, activityWidth)), activityWidth))
	}
	parts = append(parts, fitLeftBg(base, t.Faint.Inherit(base).Render(elapsed), elapsedWidth))
	unreadText := ""
	if unread > 0 {
		unreadText = t.Accent.Inherit(base).Bold(true).Render(fmt.Sprintf("%d new", unread))
	}
	parts = append(parts, fitLeftBg(base, unreadText, unreadWidth))
	if tokensWidth > 0 {
		parts = append(parts, fitLeftBg(base, t.Faint.Inherit(base).Render(tokens), tokensWidth))
	}
	line := strings.Join(parts, base.Render(" "))
	return []string{fitBg(base, line, width)}
}

func (o *Overview) renderNarrowRow(t *theme.Theme, row overviewRow, width int, base lipgloss.Style, marker, indent, glyph string, nameStyle lipgloss.Style, description, elapsed string, unread int) []string {
	view := row.view
	right := ""
	if width >= 30 {
		right = t.Faint.Inherit(base).Render(elapsed)
		if unread > 0 {
			right = t.Accent.Inherit(base).Bold(true).Render(fmt.Sprintf("%d new", unread)) + base.Render(" ") + right
		}
	} else if width >= 22 && unread > 0 {
		right = t.Accent.Inherit(base).Bold(true).Render(fmt.Sprintf("●%d", unread))
	}
	rightWidth := lipgloss.Width(right)
	if rightWidth > 0 {
		rightWidth++
	}
	leftWidth := max(width-rightWidth, 1)
	nameWidth := max(leftWidth-4-lipgloss.Width(indent), 1)
	left := marker + indent + glyph + base.Render(" ") + nameAndTask(base, nameStyle, t.Muted.Inherit(base), view.Name, "", nameWidth)
	left = fitBg(base, left, leftWidth)
	first := left
	if right != "" && lipgloss.Width(left)+lipgloss.Width(right) < width {
		gap := width - lipgloss.Width(left) - lipgloss.Width(right)
		first = left + base.Render(strings.Repeat(" ", gap)) + right
	}
	first = fitBg(base, first, width)
	detail := description
	if view.LastError != "" {
		detail = "failed: " + view.LastError
	}
	if strings.TrimSpace(detail) == "" {
		detail = statusActivity(view)
	}
	detailWidth := max(width-4-lipgloss.Width(indent), 1)
	second := fitBg(base, base.Render("  ")+indent+t.Faint.Inherit(base).Render(Preview(detail, detailWidth)), width)
	return []string{first, second}
}

func (o *Overview) detailLines(t *theme.Theme, view client.AgentView, width, maxLines int) []string {
	lines := []string{t.Rule.Render(strings.Repeat("─", width))}
	body := maxLines - 1
	if body <= 0 {
		return lines
	}
	description := textsafe.OneLine(view.Description)
	if description == "" {
		description = "(no task description)"
	}
	if body == 1 && view.LastError != "" {
		lines = append(lines, labeled(t, "error", t.Error, view.LastError, width, 1)...)
	} else {
		descBudget := body
		if view.LastError != "" && body >= 2 {
			descBudget = min(max(body/2, 1), body-1)
		}
		lines = append(lines, labeled(t, "task", t.Text, description, width, descBudget)...)
		remaining := body - (len(lines) - 1)
		if remaining > 0 && view.LastError != "" {
			errorBudget := remaining
			if remaining > 1 {
				errorBudget = remaining - 1
			}
			lines = append(lines, labeled(t, "error", t.Error, view.LastError, width, errorBudget)...)
		}
	}
	remaining := body - (len(lines) - 1)
	if remaining > 0 {
		meta := make([]string, 0, 5)
		if view.Parent != "" {
			meta = append(meta, "parent "+textsafe.OneLine(view.Parent))
		}
		if used := contextUsed(view); used > 0 {
			meta = append(meta, compact(used)+" ctx")
		}
		if view.Turns > 0 {
			meta = append(meta, fmt.Sprintf("%d turns", view.Turns))
		}
		if view.ToolCalls > 0 {
			meta = append(meta, fmt.Sprintf("%d tools", view.ToolCalls))
		}
		if unread := o.unreadFor(view); unread > 0 {
			meta = append(meta, fmt.Sprintf("%d unread", unread))
		}
		if view.CurrentTool != "" {
			meta = append(meta, "tool "+textsafe.OneLine(view.CurrentTool))
		}
		if len(meta) > 0 {
			lines = append(lines, fit(t.Faint.Render(strings.Join(meta, ", ")), width))
		}
	}
	if len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	return lines
}

func labeled(t *theme.Theme, label string, style lipgloss.Style, text string, width, budget int) []string {
	if budget <= 0 || width <= 0 {
		return nil
	}
	labelText := t.Faint.Render(label)
	labelWidth := lipgloss.Width(labelText) + 2
	contentWidth := max(width-labelWidth, 1)
	wrapped := wrapPlain(textsafe.OneLine(text), contentWidth)
	if len(wrapped) == 0 {
		wrapped = []string{""}
	}
	out := make([]string, 0, min(len(wrapped), budget))
	indent := strings.Repeat(" ", labelWidth)
	for i, line := range wrapped {
		if i >= budget {
			break
		}
		if i == 0 {
			out = append(out, labelText+strings.Repeat(" ", labelWidth-lipgloss.Width(labelText))+style.Render(line))
			continue
		}
		out = append(out, indent+style.Render(line))
	}
	if len(wrapped) > budget && len(out) > 0 {
		out[len(out)-1] = truncate(out[len(out)-1], width)
	}
	return out
}

func treePrefix(depth, width int) string {
	if depth <= 0 {
		return ""
	}
	maxDepth := max((width-8)/2, 0)
	depth = min(depth, maxDepth)
	if depth <= 0 {
		return ""
	}
	return strings.Repeat("  ", depth-1) + "└─"
}

func nameAndTask(base lipgloss.Style, nameStyle, descStyle lipgloss.Style, name, description string, width int) string {
	if width <= 0 {
		return ""
	}
	name = textsafe.OneLine(name)
	description = textsafe.OneLine(description)
	nameText := truncate(name, width)
	out := nameStyle.Render(nameText)
	used := lipgloss.Width(out)
	if used >= width || description == "" {
		return out
	}
	room := width - used - 1
	if room <= 0 {
		return out
	}
	return out + base.Render(" ") + descStyle.Render(Preview(description, room))
}

func statusActivity(view client.AgentView) string {
	if view.LastError != "" {
		return "failed: " + textsafe.OneLine(view.LastError)
	}
	if view.CurrentTool != "" {
		return textsafe.OneLine(view.CurrentTool)
	}
	if view.Status != "" {
		return textsafe.OneLine(view.Status)
	}
	return "unknown"
}

func contextUsed(view client.AgentView) int64 {
	if view.ContextTokens > 0 {
		return view.ContextTokens
	}
	return view.Usage.Context()
}

func agentIcon(t *theme.Theme, view client.AgentView, frame int) (string, lipgloss.Style) {
	switch {
	case blockedStatus(view.Status):
		return "⊘", t.Warning
	case failedStatus(view.Status, view.LastError):
		return "✖", t.Error
	case workingStatus(view.Status):
		return spinnerGlyph(frame), t.Accent
	case foldStatus(view.Status) == "idle":
		return "○", t.Muted
	case foldStatus(view.Status) == "stopped":
		return "✔", t.Success
	default:
		return ",", t.Muted
	}
}

func plural(n int, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}

// Footer is the hint row under the modal.
func (o *Overview) Footer(env overlay.Env) string {
	if env.Width <= 0 {
		return ""
	}
	t := envTheme(env)
	var hints string
	switch {
	case env.Width >= 54:
		hints = "j/k move, pgup/pgdown page, enter open, r return, esc close"
	case env.Width >= 32:
		hints = "j/k, enter, r, esc"
	case env.Width >= 18:
		hints = "j/k, enter, esc"
	case env.Width >= 8:
		hints = "j/k, esc"
	default:
		hints = "esc"
	}
	return fit(t.Faint.Render(hints), env.Width)
}

// Cursor reports no caret; the overview is not a text input.
func (o *Overview) Cursor(overlay.Env) (overlay.Cursor, bool) { return overlay.Cursor{}, false }

// buildOverviewRows reconstructs tree order from Parent/Depth, tolerant of
// arbitrary input order. Siblings are ordered by start time and then name so
// refreshes never reshuffle the list.
func buildOverviewRows(views []client.AgentView) []overviewRow {
	if len(views) == 0 {
		return nil
	}
	nodes := make(map[string]*overviewNode, len(views))
	ordered := make([]*overviewNode, 0, len(views))
	for _, view := range views {
		if _, exists := nodes[view.Name]; exists {
			continue
		}
		node := &overviewNode{view: view, parent: parentName(view)}
		nodes[view.Name] = node
		ordered = append(ordered, node)
	}
	roots := make([]*overviewNode, 0, 1)
	for _, node := range ordered {
		if node.parent != "" && node.parent != node.view.Name {
			if parent, ok := nodes[node.parent]; ok {
				parent.children = append(parent.children, node)
				continue
			}
		}
		roots = append(roots, node)
	}
	// Siblings keep the order the app supplied (team updates are already in
	// spawn/tree order); only lift the root above unparented stragglers.
	sort.SliceStable(roots, func(i, j int) bool {
		return roots[i].view.Depth == 0 && roots[j].view.Depth != 0
	})

	rows := make([]overviewRow, 0, len(ordered))
	seen := make(map[*overviewNode]bool, len(ordered))
	var walk func(*overviewNode, int)
	walk = func(node *overviewNode, depth int) {
		if seen[node] {
			return
		}
		seen[node] = true
		rows = append(rows, overviewRow{view: node.view, depth: max(depth, 0)})
		for _, child := range node.children {
			walk(child, depth+1)
		}
	}
	for _, root := range roots {
		walk(root, max(int(root.view.Depth), 0))
	}
	for _, node := range ordered {
		if !seen[node] {
			walk(node, max(int(node.view.Depth), 0))
		}
	}
	return rows
}

func parentName(view client.AgentView) string {
	if view.Parent != "" {
		return view.Parent
	}
	if index := strings.LastIndex(view.Name, "/"); index > 0 {
		return view.Name[:index]
	}
	return ""
}
