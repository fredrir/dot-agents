package app

// Phase C: file-path completion hint.
//
// Completion itself lives in the composer: tab applies the longest common
// prefix and cycles candidates, escape closes the completion. The app only
// renders a single unobtrusive hint line, preferring the activity row and
// falling back to the composer's top rule on short terminals.

import (
	"strconv"
	"strings"

	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/keymap"
)

const completionHintLimit = 4

// CompletionActive reports whether path completion is open.
func (m *Model) CompletionActive() bool { return m.input.CompletionOpen() }

// CompletionCandidates lists the visible completion names, directories marked
// with a trailing slash.
func (m *Model) CompletionCandidates() []string {
	items := m.input.Completions()
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, item.Name)
	}
	return names
}

// completionHint renders up to four candidates with the first one highlighted
// as the candidate tab will apply. It returns "" when completion is closed.
func (m *Model) completionHint(width int) string {
	if width <= 0 || !m.input.CompletionOpen() {
		return ""
	}
	items := m.input.Completions()
	if len(items) == 0 {
		return ""
	}
	t := m.theme
	key := m.keys.Hint(keymap.Complete)
	if key == "" {
		key = "tab"
	}
	var b strings.Builder
	b.WriteString(t.Faint.Render(key))
	b.WriteString(" ")
	selected := 0
	value := m.input.Value()
	for i, item := range items {
		if item.Path != "" && strings.HasSuffix(value, item.Path) {
			selected = i
			break
		}
	}
	shown := items
	extra := 0
	if len(shown) > completionHintLimit {
		extra = len(shown) - completionHintLimit
		shown = shown[:completionHintLimit]
	}
	if selected >= len(shown) {
		shown = items[selected : selected+1]
		extra = len(items) - 1
	}
	for i, item := range shown {
		if i > 0 {
			b.WriteString("  ")
		}
		label := item.Name
		if item.IsDir {
			label = "▸ " + strings.TrimSuffix(item.Name, "/") + "/"
		}
		isSelected := items[selected] == item
		if isSelected {
			b.WriteString(t.Accent.Render(label))
		} else {
			b.WriteString(t.Muted.Render(label))
		}
	}
	if extra > 0 {
		b.WriteString(t.Faint.Render("  +" + strconv.Itoa(extra)))
	}
	return xansi.Truncate(b.String(), width, "…")
}

// completionFallback is the hint used by the composer top rule when the
// activity row is hidden by a short terminal.
func (m *Model) completionFallback(width int) string {
	if m.height >= shortHeight {
		return ""
	}
	return m.completionHint(max(width/3, 8))
}
