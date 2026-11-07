// Package agentsview provides the two team modals: an agent overview tree and a
// chronological activity timeline.
//
// Both modals are passive: the app owns the data (client.AgentView snapshots,
// unread counts and timeline entries) and routes input through overlay.Modal.
package agentsview

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// fallbackTheme keeps Render deterministic when the app forgets to set Env.Theme.
var fallbackTheme = theme.New(true)

// Elapsed formats the age of a started timestamp compactly: 3s, 2m10s, 1h04m,
// 2d03h. A zero timestamp is unknown and renders as an em dash.
func Elapsed(now, started time.Time) string {
	if started.IsZero() {
		return "—"
	}
	elapsed := now.Sub(started)
	if elapsed < 0 {
		elapsed = 0
	}
	elapsed = elapsed.Truncate(time.Second)
	switch {
	case elapsed < time.Minute:
		return fmt.Sprintf("%ds", int64(elapsed.Seconds()))
	case elapsed < time.Hour:
		return fmt.Sprintf("%dm%02ds", int64(elapsed.Minutes()), int64(elapsed.Seconds())%60)
	case elapsed < 24*time.Hour:
		return fmt.Sprintf("%dh%02dm", int64(elapsed.Hours()), int64(elapsed.Minutes())%60)
	default:
		hours := int64(elapsed.Hours())
		return fmt.Sprintf("%dd%02dh", hours/24, hours%24)
	}
}

// Preview collapses all whitespace and truncates text to width cells. It is
// ANSI aware: escape sequences are preserved and never counted as width.
func Preview(text string, width int) string {
	if width <= 0 {
		return ""
	}
	text = oneLine(text)
	if text == "" {
		return ""
	}
	return xansi.Truncate(text, width, "…")
}

func envTheme(env overlay.Env) *theme.Theme {
	if env.Theme != nil {
		return env.Theme
	}
	return fallbackTheme
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func compact(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 1_000_000:
		return fmt.Sprintf("%dk", (n+500)/1000)
	default:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	}
}

// truncate shortens text to width cells, adding an ellipsis when needed.
func truncate(text string, width int) string {
	if width <= 0 {
		return ""
	}
	return xansi.Truncate(text, width, "…")
}

// fit truncates to width, ellipsizes when needed and pads to exactly width.
func fit(text string, width int) string {
	if width <= 0 {
		return ""
	}
	text = truncate(text, width)
	if pad := width - lipgloss.Width(text); pad > 0 {
		text += strings.Repeat(" ", pad)
	}
	return text
}

// fitBg pads with the base style so a selected row's background covers the
// whole column instead of only the styled text.
func fitBg(base lipgloss.Style, text string, width int) string {
	if width <= 0 {
		return ""
	}
	text = truncate(text, width)
	if pad := width - lipgloss.Width(text); pad > 0 {
		text += base.Render(strings.Repeat(" ", pad))
	}
	return text
}

func fitLeftBg(base lipgloss.Style, text string, width int) string {
	if width <= 0 {
		return ""
	}
	text = truncate(text, width)
	if pad := width - lipgloss.Width(text); pad > 0 {
		return base.Render(strings.Repeat(" ", pad)) + text
	}
	return text
}

// wrapPlain word wraps text to width. Every returned line is at most width
// cells. Tabs are expanded and ANSI sequences survive.
func wrapPlain(text string, width int) []string {
	if width <= 0 {
		return nil
	}
	text = strings.ReplaceAll(text, "\t", "    ")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	raw := strings.Split(xansi.Wrap(text, width, ""), "\n")
	out := make([]string, 0, len(raw))
	for _, line := range raw {
		line = strings.TrimRight(line, " \t")
		if lipgloss.Width(line) > width {
			line = xansi.Truncate(line, width, "…")
		}
		out = append(out, line)
	}
	return out
}

// spread places left and right on one line, dropping right when the line is too
// narrow. The result never exceeds width.
func spread(left, right string, width int) string {
	if width <= 0 {
		return ""
	}
	if right == "" {
		return fit(left, width)
	}
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return fit(left, width)
	}
	return left + strings.Repeat(" ", gap) + right
}

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func spinnerGlyph(frame int) string {
	if frame < 0 {
		frame = 0
	}
	return spinner[frame%len(spinner)]
}

func foldStatus(status string) string { return strings.ToLower(strings.TrimSpace(status)) }

func failedStatus(status, lastError string) bool {
	if strings.TrimSpace(lastError) != "" {
		return true
	}
	status = foldStatus(status)
	return strings.Contains(status, "fail") || strings.Contains(status, "error") ||
		strings.Contains(status, "block") || status == "cancelled" || status == "canceled"
}

func blockedStatus(status string) bool {
	return strings.Contains(foldStatus(status), "block")
}

func workingStatus(status string) bool {
	switch foldStatus(status) {
	case "queued", "starting", "running":
		return true
	}
	return false
}
