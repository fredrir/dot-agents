package sessions

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/fredrir/dot-agents/internal/textsafe"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

var fallbackTheme = theme.New(true)

func envTheme(env overlay.Env) *theme.Theme {
	if env.Theme != nil {
		return env.Theme
	}
	return fallbackTheme
}

func sortItems(items []Item) {
	slices.SortStableFunc(items, func(a, b Item) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
}

func sortProjects(projects []Project) {
	slices.SortStableFunc(projects, func(a, b Project) int { return strings.Compare(a.Cwd, b.Cwd) })
}

func matches(item Item, query string) bool {
	if query == "" {
		return true
	}
	for _, field := range []string{item.Name, item.Preview, item.Project, item.ID} {
		if strings.Contains(strings.ToLower(field), query) {
			return true
		}
	}
	return false
}

// fit truncates or right-pads plain text to exactly width cells. Call it before styling so the
// style never has to touch a clipped ANSI sequence.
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

// truncate shortens text to at most width cells, marking the cut with an ellipsis.
func truncate(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(text) <= width {
		return text
	}
	if width == 1 {
		return "…"
	}
	var b strings.Builder
	used := 0
	for _, r := range text {
		w := lipgloss.Width(string(r))
		if used+w > width-1 {
			break
		}
		b.WriteRune(r)
		used += w
	}
	return b.String() + "…"
}

// wrap breaks text into lines of at most width cells, preserving explicit newlines and
// splitting words that are longer than a line.
func wrap(text string, width int) []string {
	if width <= 0 {
		return nil
	}
	var lines []string
	for _, paragraph := range strings.Split(text, "\n") {
		words := strings.Fields(paragraph)
		if len(words) == 0 {
			lines = append(lines, "")
			continue
		}
		line := ""
		for _, word := range words {
			for lipgloss.Width(word) > width {
				if line != "" {
					lines = append(lines, line)
					line = ""
				}
				head, rest := splitWidth(word, width)
				lines = append(lines, head)
				word = rest
			}
			if word == "" {
				continue
			}
			candidate := word
			if line != "" {
				candidate = line + " " + word
			}
			if lipgloss.Width(candidate) <= width {
				line = candidate
				continue
			}
			lines = append(lines, line)
			line = word
		}
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// splitWidth cuts text after roughly width cells and returns the head and the remainder.
func splitWidth(text string, width int) (string, string) {
	var b strings.Builder
	used := 0
	for index, r := range text {
		w := lipgloss.Width(string(r))
		if used+w > width && used > 0 {
			return b.String(), text[index:]
		}
		b.WriteRune(r)
		used += w
	}
	return b.String(), ""
}

func displayName(item Item) string {
	if name := textsafe.OneLine(item.Name); name != "" {
		return name
	}
	if item.ID == "" {
		return "Untitled"
	}
	return "Untitled " + shortID(item.ID)
}

func displayPreview(item Item) string {
	if preview := textsafe.OneLine(item.Preview); preview != "" {
		return preview
	}
	return "(no preview)"
}

func shortID(id string) string {
	id = textsafe.OneLine(id)
	const limit = 8
	runes := []rune(id)
	if len(runes) <= limit {
		return id
	}
	// Cut by runes: a byte slice could split a multi-byte rune and hand
	// invalid UTF-8 to the terminal.
	return string(runes[:limit])
}

func projectName(cwd string) string {
	cwd = textsafe.OneLine(cwd)
	trimmed := strings.TrimRight(cwd, "/")
	if trimmed == "" {
		if cwd == "/" {
			return "/"
		}
		return "(no project)"
	}
	return filepath.Base(trimmed)
}

func projectPath(cwd string) string {
	cwd = textsafe.OneLine(cwd)
	if cwd == "" {
		return "(no project)"
	}
	return cwd
}

func age(now, at time.Time) string {
	if at.IsZero() {
		return "never"
	}
	duration := now.Sub(at)
	if duration < 0 {
		duration = 0
	}
	switch {
	case duration < time.Minute:
		return "just now"
	case duration < time.Hour:
		return fmt.Sprintf("%dm ago", int(duration.Minutes()))
	case duration < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(duration.Hours()))
	case duration < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(duration.Hours()/24))
	default:
		return at.Format("2006-01-02")
	}
}

func stamp(now, at time.Time) string {
	if at.IsZero() {
		return "never"
	}
	return at.Format("2006-01-02 15:04") + " (" + age(now, at) + ")"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
