package welcome

import (
	"os"
	"strings"

	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const (
	maxWidth = 84
	minCwd   = 8
)

type Status struct {
	Model      string
	Thinking   string
	Provider   string
	Cwd        string
	ConfigPath string
	Problem    string
	Session    string
	Agent      string
	Configured bool
	Providers  int
	Models     int
	Working    bool
	Mode       string
}

func Render(t *theme.Theme, st Status, width, height int) []string {
	if t == nil || width <= 0 || height <= 0 {
		return nil
	}
	measure := min(width, maxWidth)
	lines := block(t, st, measure)
	if len(lines) > height {
		lines = lines[:height]
	}

	pad := strings.Repeat(" ", max((width-measure)/2, 0))
	top := (height - len(lines)) / 2

	out := make([]string, 0, height)
	for range top {
		out = append(out, "")
	}
	for _, line := range lines {
		if line == "" {
			out = append(out, "")
			continue
		}
		out = append(out, fit(pad+line, width))
	}
	for len(out) < height {
		out = append(out, "")
	}
	return out
}

func block(t *theme.Theme, st Status, width int) []string {
	lines := []string{header(t)}
	if status := statusLine(t, st, width); status != "" {
		lines = append(lines, status)
	}
	if problem := strings.TrimSpace(st.Problem); problem != "" {
		lines = append(lines, "", t.Warning.Render("! ")+t.Muted.Render(problem))
	}
	if !st.Configured {
		lines = append(lines, t.Faint.Render("press ctrl+, or run /init to configure a provider"))
	}
	return lines
}

func header(t *theme.Theme) string {
	return t.Accent.Bold(true).Render("dot-agents")
}

func statusLine(t *theme.Theme, st Status, width int) string {
	switch {
	case st.Working:
		return t.Text.Render("opening session")
	}

	model := strings.TrimSpace(st.Model)
	thinking := strings.TrimSpace(st.Thinking)
	cwd := shortenHome(st.Cwd)

	var head strings.Builder
	if model != "" {
		head.WriteString(t.Accent.Bold(true).Render(model))
	}
	if thinking != "" {
		if head.Len() > 0 {
			head.WriteString(" ")
		}
		head.WriteString(t.Muted.Render(thinking))
	}
	if cwd == "" {
		return head.String()
	}

	headText := head.String()
	separator := ", "
	if headText == "" {
		separator = ""
	}
	room := width - xansi.StringWidth(headText) - xansi.StringWidth(separator)
	if headText != "" && room < minCwd {
		return headText
	}
	cwd = xansi.Truncate(cwd, max(room, 1), "…")
	return headText + t.Muted.Render(separator+cwd)
}

func fit(line string, width int) string {
	if width <= 0 {
		return ""
	}
	if xansi.StringWidth(line) <= width {
		return line
	}
	return xansi.Truncate(line, width, "…")
}

func shortenHome(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	home = strings.TrimRight(home, string(os.PathSeparator))
	if home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if strings.HasPrefix(path, home+string(os.PathSeparator)) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}
