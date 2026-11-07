package transcript

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/diff"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const (
	// toolPreviewLines is how many body lines a collapsed tool shows at the
	// normal density; toolPreviewCompactLines is the compact-mode size.
	toolPreviewLines        = 8
	toolPreviewCompactLines = 4
	// toolTabWidth is the tab stop used when presenting tool output.
	toolTabWidth = 4
	// hintOpen names the action that opens the full output in the viewer.
	hintOpen = "ctrl+x open"
)

// Category groups tools that share a glyph and colour. It only drives
// presentation; the kernel remains the source of truth for whether a tool
// exists.
type Category int

const (
	CategoryUnknown Category = iota
	CategoryShell
	CategoryRead
	CategorySearch
	CategoryEdit
	CategorySubagent
	CategoryWait
	CategoryTask
	CategoryPin
)

func (c Category) String() string {
	switch c {
	case CategoryShell:
		return "shell"
	case CategoryRead:
		return "read"
	case CategorySearch:
		return "search"
	case CategoryEdit:
		return "edit"
	case CategorySubagent:
		return "subagent"
	case CategoryWait:
		return "wait"
	case CategoryTask:
		return "task"
	case CategoryPin:
		return "pin"
	default:
		return "unknown"
	}
}

// ToolCategory classifies a tool by its protocol name. Unknown tools remain
// visible (they get the neutral bullet) rather than disappearing.
func ToolCategory(name string) Category {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "bash", "shell":
		return CategoryShell
	case "read":
		return CategoryRead
	case "grep", "glob", "list", "ls", "find":
		return CategorySearch
	case "edit", "write":
		return CategoryEdit
	case "subagent", "subagent_fork", "send_message", "interrupt_agent":
		return CategorySubagent
	case "wait_agent":
		return CategoryWait
	case "pin":
		return CategoryPin
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), "team_task_") {
		return CategoryTask
	}
	return CategoryUnknown
}

type toolState int

const (
	toolRunning toolState = iota
	toolCompleted
	toolInterrupted
	toolFailed
)

// Tool is a tool call: a one-line header plus its output. Running tools
// animate; everything else is static.
type Tool struct {
	versioned
	ID      string
	Name    string
	Label   string
	Output  string
	Summary string
	Failed  bool
	Running bool
	Started time.Time
	Open    *bool
}

func (b *Tool) Animated() bool   { return b.Running }
func (b *Tool) Compact() bool    { return true }
func (b *Tool) Toggle(c Context) { flip(&b.Open, c.Tools); b.bump() }

// IsRunning reports whether the tool call is still in flight.
func (b *Tool) IsRunning() bool { return b.Running }

// Viewable reports whether the tool has output the app can show in a viewer.
func (b *Tool) Viewable() bool { return strings.TrimSpace(b.Output) != "" }

func (b *Tool) Finish(output, summary string, failed bool) {
	b.Output, b.Summary, b.Failed, b.Running = output, summary, failed, false
	b.bump()
}

func (b *Tool) state() toolState {
	switch {
	case b.Running:
		return toolRunning
	case interruptedSummary(b.Summary):
		// An abort is not a failure, even when the kernel marks the call failed.
		return toolInterrupted
	case b.Failed:
		return toolFailed
	default:
		return toolCompleted
	}
}

func interruptedSummary(summary string) bool {
	s := strings.ToLower(strings.TrimSpace(summary))
	return strings.HasPrefix(s, "aborted") || strings.HasPrefix(s, "interrupted") ||
		s == "cancelled" || s == "canceled"
}

func (b *Tool) category() Category { return ToolCategory(b.Name) }

func (b *Tool) name() string {
	if strings.TrimSpace(b.Name) == "" {
		return "tool"
	}
	return b.Name
}

func (b *Tool) icon() string {
	switch b.category() {
	case CategoryShell:
		return "$"
	case CategoryRead:
		return "→"
	case CategorySearch:
		return "⌕"
	case CategoryEdit:
		return "✎"
	case CategorySubagent:
		if b.state() == toolInterrupted {
			return "◇"
		}
		return "◆"
	case CategoryWait:
		return "◷"
	case CategoryTask:
		return "☰"
	case CategoryPin:
		return "⌖"
	default:
		return "•"
	}
}

func (b *Tool) nameStyle(t *theme.Theme) lipgloss.Style {
	switch b.category() {
	case CategoryShell:
		return t.Accent
	case CategoryRead, CategorySearch:
		return t.Muted
	case CategoryEdit:
		if b.state() == toolCompleted {
			return t.Success
		}
		return t.Warning
	case CategorySubagent:
		return t.Agent
	default:
		return t.Muted
	}
}

// Render draws the header and the body preview (or the whole body when the
// block is open). Every returned line fits in c.Width cells.
func (b *Tool) Render(c Context) []string {
	width := max(c.Width, 1)
	body, file := b.body(c, width)
	header := b.header(c, width, file)
	var out []string
	switch {
	case len(body) == 0:
		out = []string{header}
	default:
		preview := toolPreviewLines
		if c.Compact {
			preview = toolPreviewCompactLines
		}
		preview = max(preview, 1)
		// Every tool previews its first lines, so a failure body is never
		// hidden behind a collapsed header; the hint points at the full output.
		if expanded(b.Open, c.Tools) || len(body) <= preview {
			out = append([]string{header}, body...)
			break
		}
		out = make([]string, 0, preview+2)
		out = append(out, header)
		out = append(out, body[:preview]...)
		out = append(out, b.hint(c, len(body)-preview, width))
	}
	// Final ANSI-aware guard for very narrow widths (a body prefix alone can
	// be wider than the available cells).
	for i := range out {
		out[i] = xansi.Truncate(out[i], width, "")
	}
	return out
}

// PreviewLines returns the body lines a collapsed tool would show at width,
// without the header and without the truncation hint. It is safe to call on a
// tool with no output (it returns nil).
func (b *Tool) PreviewLines(width int, c Context) []string {
	c.Width = width
	body, _ := b.body(c, max(width, 1))
	preview := toolPreviewLines
	if c.Compact {
		preview = toolPreviewCompactLines
	}
	if len(body) > preview {
		body = body[:preview]
	}
	return body
}

func (b *Tool) hint(c Context, hidden, width int) string {
	text := fmt.Sprintf("… %d more lines · %s · click to expand", hidden, hintOpen)
	return "  " + c.Theme.Faint.Render(xansi.Truncate(text, max(width-2, 1), "…"))
}

func (b *Tool) header(c Context, width int, file *diff.File) string {
	right := b.stateLabel(c, file)
	rightWidth := lipgloss.Width(right)
	if rightWidth > width {
		right = xansi.Truncate(right, width, "…")
		rightWidth = lipgloss.Width(right)
	}
	room := width - rightWidth
	if right != "" {
		room--
	}
	if room < 1 {
		if right != "" {
			return right
		}
		room = width
	}
	left := b.leftHeader(c, room, file)
	if lipgloss.Width(left) > room {
		left = xansi.Truncate(left, room, "…")
	}
	if right == "" {
		return left
	}
	return left + strings.Repeat(" ", max(width-lipgloss.Width(left)-rightWidth, 1)) + right
}

func (b *Tool) leftHeader(c Context, room int, file *diff.File) string {
	t := c.Theme
	icon := b.icon()
	iconStyle := b.nameStyle(t)
	if b.state() == toolRunning {
		if c.Frame > 0 {
			icon = Spinner(c.Frame)
		} else {
			// Frame zero is the static first frame (and the reduced-motion
			// presentation): an ellipsis instead of a frozen spinner.
			icon = "…"
		}
		iconStyle = t.Accent
	} else if b.state() == toolFailed {
		iconStyle = t.Error
	} else if b.state() == toolInterrupted {
		iconStyle = t.Muted
	}
	gutter := iconStyle.Render(icon)
	if pad := 2 - lipgloss.Width(icon); pad > 0 {
		gutter += strings.Repeat(" ", pad)
	}
	label := singleLine(b.Label)
	if label == "" && file != nil {
		label = singleLine(file.Path)
	}
	left := gutter + b.nameStyle(t).Render(b.name())
	if label != "" {
		left += "  " + t.Faint.Render(label)
	}
	if lipgloss.Width(left) > room {
		left = xansi.Truncate(left, max(room, 1), "…")
	}
	return left
}

func (b *Tool) stateLabel(c Context, file *diff.File) string {
	t := c.Theme
	switch b.state() {
	case toolRunning:
		if !b.Started.IsZero() && !c.Now.IsZero() {
			if elapsed := c.Now.Sub(b.Started); elapsed >= time.Second {
				return t.Faint.Render(seconds(elapsed))
			}
		}
		return ""
	case toolInterrupted:
		return t.Muted.Render("⏸ interrupted")
	case toolFailed:
		summary := singleLine(b.Summary)
		if summary == "" {
			summary = firstLine(b.Output)
		}
		if summary == "" {
			return t.Error.Render("✗ failed")
		}
		return t.Error.Render("✗ " + summary)
	default:
		summary := b.completedSummary(file)
		if summary == "" {
			return t.Faint.Render("✓")
		}
		return t.Faint.Render("✓ " + summary)
	}
}

func (b *Tool) completedSummary(file *diff.File) string {
	if file != nil && (file.Added > 0 || file.Removed > 0) {
		return fmt.Sprintf("+%d −%d", file.Added, file.Removed)
	}
	if summary := singleLine(b.Summary); summary != "" {
		return summary
	}
	switch b.category() {
	case CategoryRead, CategorySearch:
		if n := lineCount(b.Output); n > 0 {
			return fmt.Sprintf("%d lines", n)
		}
	case CategoryShell:
		return "done"
	}
	return ""
}

// body renders every body line (never truncated) and reports the parsed diff
// when the tool output is a diff.
func (b *Tool) body(c Context, width int) ([]string, *diff.File) {
	if file, lines, ok := b.diffBody(c, width); ok {
		return lines, file
	}
	return b.plainBody(c, width), nil
}

// diffBody parses edit/write output. It returns ok=false when the output is
// not a diff, in which case the caller falls back to plain output.
func (b *Tool) diffBody(c Context, width int) (*diff.File, []string, bool) {
	if b.category() != CategoryEdit || strings.TrimSpace(b.Output) == "" {
		return nil, nil, false
	}
	file := diff.ParseWithPath(b.Output, b.Label)
	if len(file.Lines) == 0 && file.Path == "" {
		return nil, nil, false
	}
	if file.Hunks == 0 && file.Added == 0 && file.Removed == 0 {
		if len(file.Lines) == 0 {
			// A write may report only "edited path"; the header already shows
			// the path and the summary, so the body is empty.
			return &file, nil, true
		}
		return nil, nil, false
	}
	lines := diff.Render(c.Theme, file, max(width-2, 1), diff.Options{
		LineNumbers: true,
		ShowStats:   true,
		TabWidth:    toolTabWidth,
	})
	// The tool header already carries the path (and the state label carries
	// the stats), so the diff's own path line would be a duplicate.
	if file.Path != "" && len(lines) > 0 {
		lines = lines[1:]
	}
	for i := range lines {
		lines[i] = "  " + lines[i]
	}
	return &file, lines, true
}

func (b *Tool) plainBody(c Context, width int) []string {
	text := strings.TrimRight(b.Output, "\n")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	raw := strings.Split(text, "\n")
	available := max(width-2, 1)
	out := make([]string, 0, len(raw))
	for _, line := range raw {
		line = expandTabs(strings.TrimSuffix(line, "\r"), toolTabWidth)
		wrapped := xansi.Hardwrap(line, available, true)
		for _, part := range strings.Split(wrapped, "\n") {
			part = xansi.Truncate(part, available, "")
			out = append(out, "  "+c.Theme.Faint.Render(part))
		}
	}
	return out
}

func lineCount(text string) int {
	text = strings.TrimRight(text, "\n")
	if strings.TrimSpace(text) == "" {
		return 0
	}
	return strings.Count(text, "\n") + 1
}

func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if line = singleLine(line); line != "" {
			return line
		}
	}
	return ""
}

func singleLine(text string) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r", ""), "\n", " "))
}

// expandTabs expands tabs on fixed-width tab stops, skipping ANSI escape
// sequences so styling does not shift the columns.
func expandTabs(text string, tabWidth int) string {
	if tabWidth < 1 || !strings.ContainsRune(text, '\t') {
		return text
	}
	var buf strings.Builder
	column := 0
	for i := 0; i < len(text); {
		if text[i] == 0x1b {
			j := escapeEnd(text, i)
			buf.WriteString(text[i:j])
			i = j
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == '\t' {
			spaces := tabWidth - column%tabWidth
			buf.WriteString(strings.Repeat(" ", spaces))
			column += spaces
			i += size
			continue
		}
		buf.WriteString(text[i : i+size])
		column += lipgloss.Width(string(r))
		i += size
	}
	return buf.String()
}

// escapeEnd returns the index just past the ANSI sequence starting at i.
func escapeEnd(text string, i int) int {
	j := i + 1
	if j >= len(text) {
		return len(text)
	}
	if text[j] == '[' {
		j++
		for j < len(text) && (text[j] < 0x40 || text[j] > 0x7e) {
			j++
		}
		if j < len(text) {
			j++
		}
		return j
	}
	// Two-byte escapes (and the start of OSC/string sequences); keep the
	// introducer and the next byte together.
	return min(j+1, len(text))
}
