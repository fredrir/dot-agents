// Package welcome renders the empty-conversation screen and the setup hint
// shown when no model is configured. It is pure rendering: the app supplies
// the status, the available controls and the area to fill.
package welcome

import (
	"fmt"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const (
	// maxWidth keeps prose readable on very wide terminals.
	maxWidth = 84
	// labelWidth aligns the keys of the status rows.
	labelWidth = 10
	// columnGap separates control columns.
	columnGap = 2
	// controlIndent keeps the control grid clear of the block edge.
	controlIndent = 2
	// maxControlColumns keeps the controls to a compact grid when there is room.
	maxControlColumns = 3
	// minInlineLabel is the narrowest label worth placing beside a key chip.
	minInlineLabel = 8
)

// Status describes what the welcome screen should say. Empty optional fields
// are omitted rather than rendered as blanks.
type Status struct {
	Model      string
	Thinking   string
	Provider   string
	Cwd        string
	ConfigPath string
	Problem    string
	Session    string
	Agent      string
	Version    string
	Configured bool
	Providers  int
	Models     int
	Working    bool
	Warnings   []string
}

// Control is one discoverable key binding.
type Control struct {
	Keys  string
	Label string
}

// DefaultControls lists the shortcuts a new user needs. The app may pass a
// filtered or overridden list to Render.
func DefaultControls() []Control {
	return []Control{
		{Keys: "enter", Label: "send"},
		{Keys: "/", Label: "commands"},
		{Keys: "?", Label: "help"},
		{Keys: "ctrl+f", Label: "search"},
		{Keys: "ctrl+g", Label: "agents"},
		{Keys: "ctrl+,", Label: "preferences"},
	}
}

// Render draws the welcome screen into width columns and height rows.
//
// The whole screen is vertically centered when it fits. When height is too
// small the top summary is kept and lower sections (fix instructions, controls,
// hint) are dropped; if even the summary does not fit its first lines are kept.
// Every returned line is at most width visible cells; lines are always ANSI
// safe and the result has exactly max(height, 0) lines. A nil theme or a
// non-positive width returns nil.
func Render(t *theme.Theme, st Status, width, height int, controls []Control) []string {
	if t == nil || width <= 0 || height <= 0 {
		return nil
	}
	measure := min(width, maxWidth)
	sections := build(t, st, measure, controls)
	lines := pack(sections, height)

	pad := max((width-measure)/2, 0)
	prefix := strings.Repeat(" ", pad)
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
		out = append(out, fit(prefix+line, width))
	}
	for len(out) < height {
		out = append(out, "")
	}
	return out
}

type section []string

func build(t *theme.Theme, st Status, width int, controls []Control) []section {
	sections := []section{top(t, st, width)}
	if !st.Configured {
		sections = append(sections, fix(t, width))
	}
	if list := controlsSection(t, controls, width); len(list) > 0 {
		sections = append(sections, list)
	}
	sections = append(sections, section{hint(t, st)})
	return sections
}

func top(t *theme.Theme, st Status, width int) section {
	lines := section{header(t, st)}
	if body := summary(t, st, width); len(body) > 0 {
		lines = append(lines, "")
		lines = append(lines, body...)
	}
	return lines
}

func header(t *theme.Theme, st Status) string {
	line := t.Accent.Bold(true).Render("dot-agents")
	if version := strings.TrimSpace(st.Version); version != "" {
		line += "  " + t.Faint.Render(version)
	}
	if st.Working {
		line += "  " + t.Success.Render("● working")
	}
	return line
}

func summary(t *theme.Theme, st Status, width int) section {
	var lines section
	if !st.Configured {
		lines = append(lines, t.Error.Bold(true).Render("No model configured"))
		lines = append(lines, row(t, width, "config", st.ConfigPath, t.Muted)...)
		problem := strings.TrimSpace(st.Problem)
		if problem == "" {
			problem = "no provider or model is configured"
		}
		lines = append(lines, row(t, width, "problem", problem, t.Warning)...)
		if st.Cwd != "" {
			lines = append(lines, row(t, width, "cwd", shortenHome(st.Cwd), t.Muted)...)
		}
	} else {
		lines = append(lines, configured(t, st, width)...)
	}
	lines = append(lines, warnings(t, width, st.Warnings)...)
	return lines
}

func configured(t *theme.Theme, st Status, width int) section {
	var lines section
	if problem := strings.TrimSpace(st.Problem); problem != "" {
		lines = append(lines, row(t, width, "problem", problem, t.Warning)...)
	}
	if st.Model != "" {
		lines = append(lines, row(t, width, "model", st.Model, t.Accent.Bold(true))...)
	}
	if st.Provider != "" {
		lines = append(lines, row(t, width, "provider", st.Provider, t.Text)...)
	}
	if st.Thinking != "" {
		lines = append(lines, row(t, width, "thinking", st.Thinking, t.Text)...)
	}
	if st.Session != "" {
		lines = append(lines, row(t, width, "session", shortID(st.Session), t.Muted)...)
	}
	if st.Agent != "" {
		lines = append(lines, row(t, width, "agent", st.Agent, t.Agent)...)
	}
	if st.Providers > 0 || st.Models > 0 {
		catalog := plural(st.Providers, "provider") + " · " + plural(st.Models, "model")
		lines = append(lines, row(t, width, "catalog", catalog, t.Muted)...)
	}
	if st.Cwd != "" {
		lines = append(lines, row(t, width, "cwd", shortenHome(st.Cwd), t.Muted)...)
	}
	if st.ConfigPath != "" {
		lines = append(lines, row(t, width, "config", st.ConfigPath, t.Muted)...)
	}
	return lines
}

func warnings(t *theme.Theme, width int, values []string) section {
	clean := make([]string, 0, len(values))
	for _, warning := range values {
		if strings.TrimSpace(warning) != "" {
			clean = append(clean, warning)
		}
	}
	if len(clean) == 0 {
		return nil
	}
	label := "warnings"
	if len(clean) == 1 {
		label = "warning"
	}
	var lines section
	for i, warning := range clean {
		current := label
		if i > 0 {
			current = ""
		}
		lines = append(lines, row(t, width, current, warning, t.Warning)...)
	}
	return lines
}

func fix(t *theme.Theme, width int) section {
	lines := make(section, 0, 4)
	lines = append(lines, t.Muted.Bold(true).Render("To fix"))
	text := "Press ctrl+, to add a provider, or run dot-agents setup. Or add one to the config file:"
	for _, line := range wrap(text, width) {
		lines = append(lines, t.Text.Render(line))
	}
	lines = append(lines, snippet(t, width)...)
	return lines
}

func snippet(t *theme.Theme, width int) section {
	code := []string{
		`{"model": "provider/model", "providers": {"provider": {`,
		`  "api": "openai-completions", "baseUrl": "https://api.example.com/v1",`,
		`  "apiKey": "$OPENAI_API_KEY", "models": [{"id": "model"}]}}}`,
	}
	block := 0
	for _, line := range code {
		block = max(block, xansi.StringWidth(line))
	}
	if width < block+4 {
		block = max(width-4, 1)
	}
	lines := make(section, 0, len(code))
	for _, line := range code {
		if xansi.StringWidth(line) > block {
			line = xansi.Truncate(line, block, "…")
		}
		line += strings.Repeat(" ", max(block-xansi.StringWidth(line), 0))
		lines = append(lines, "  "+t.Surface.Render(" "+line+" "))
	}
	return lines
}

func controlsSection(t *theme.Theme, controls []Control, width int) section {
	items := make([]Control, 0, len(controls))
	for _, control := range controls {
		keys := strings.TrimSpace(control.Keys)
		label := strings.Join(strings.Fields(control.Label), " ")
		if keys == "" || label == "" {
			continue
		}
		items = append(items, Control{Keys: keys, Label: label})
	}
	if len(items) == 0 {
		return nil
	}

	keyWidth := 0
	for _, item := range items {
		keyWidth = max(keyWidth, xansi.StringWidth(item.Keys))
	}
	chipWidth := keyWidth + 2

	columns, widths := controlLayout(items, chipWidth, max(width-controlIndent, 1))
	if columns == 1 && widths[0]-chipWidth-1 < minInlineLabel {
		return stackedControls(t, items, chipWidth, width)
	}
	rows := (len(items) + columns - 1) / columns
	lines := section{t.Muted.Bold(true).Render("Controls")}
	for row := range rows {
		cells := make([][]string, columns)
		rowHeight := 1
		for column := range columns {
			index := row*columns + column
			if index >= len(items) {
				continue
			}
			labelWidth := max(widths[column]-chipWidth-1, 1)
			cells[column] = controlCell(t, items[index], chipWidth, labelWidth)
			rowHeight = max(rowHeight, len(cells[column]))
		}
		for line := range rowHeight {
			var text strings.Builder
			text.WriteString(strings.Repeat(" ", controlIndent))
			for column := range columns {
				if column > 0 {
					text.WriteString(strings.Repeat(" ", columnGap))
				}
				var content string
				if line < len(cells[column]) {
					content = cells[column][line]
				}
				text.WriteString(content)
				text.WriteString(strings.Repeat(" ", max(widths[column]-xansi.StringWidth(content), 0)))
			}
			lines = append(lines, strings.TrimRight(text.String(), " "))
		}
	}
	return lines
}

// controlLayout picks the widest grid that fits, falling back to one column
// with wrapped labels when nothing else does.
func controlLayout(items []Control, chipWidth, width int) (int, []int) {
	for columns := min(len(items), maxControlColumns); columns >= 1; columns-- {
		widths := make([]int, columns)
		for i, item := range items {
			column := i % columns
			widths[column] = max(widths[column], chipWidth+1+xansi.StringWidth(item.Label))
		}
		total := columnGap * (columns - 1)
		for _, columnWidth := range widths {
			total += columnWidth
		}
		if total <= width {
			return columns, widths
		}
	}
	labelWidth := max(width-chipWidth-1, 1)
	return 1, []int{chipWidth + 1 + labelWidth}
}

// stackedControls puts every key chip above its wrapped label. It is used
// when the available width cannot give a label a readable column beside a key.
func stackedControls(t *theme.Theme, items []Control, chipWidth, width int) section {
	indent := min(controlIndent, max(width-chipWidth, 0))
	available := max(width-indent, 1)
	lines := section{t.Muted.Bold(true).Render("Controls")}
	for _, item := range items {
		indentText := strings.Repeat(" ", indent)
		lines = append(lines, indentText+controlChip(t, item, min(chipWidth, available)))
		for _, label := range wrap(item.Label, available) {
			lines = append(lines, indentText+t.Muted.Render(label))
		}
	}
	return lines
}

func controlCell(t *theme.Theme, control Control, chipWidth, labelWidth int) []string {
	chip := controlChip(t, control, chipWidth)
	labels := wrap(control.Label, max(labelWidth, 1))
	if len(labels) == 0 {
		return []string{chip}
	}
	lines := make([]string, 0, len(labels))
	for i, label := range labels {
		if i == 0 {
			lines = append(lines, chip+" "+t.Muted.Render(label))
			continue
		}
		lines = append(lines, strings.Repeat(" ", chipWidth+1)+t.Muted.Render(label))
	}
	return lines
}

func controlChip(t *theme.Theme, control Control, chipWidth int) string {
	inner := max(chipWidth-2, 0)
	key := control.Keys
	if xansi.StringWidth(key) > inner {
		key = xansi.Truncate(key, inner, "")
	}
	key += strings.Repeat(" ", max(inner-xansi.StringWidth(key), 0))
	return t.Selected.Render(" " + key + " ")
}

func hint(t *theme.Theme, st Status) string {
	text := "Type a message below to begin."
	if !st.Configured {
		text = "Once configured, type a message below to begin."
	}
	return t.Faint.Render(text)
}

func row(t *theme.Theme, width int, label, value string, style lipgloss.Style) []string {
	value = strings.Join(strings.Fields(value), " ")
	if value == "" {
		return nil
	}
	label = strings.TrimSpace(label)

	if width <= labelWidth+8 {
		var lines []string
		if label != "" {
			lines = append(lines, t.Faint.Render(label))
		}
		for _, part := range wrap(value, width) {
			lines = append(lines, style.Render(part))
		}
		return lines
	}

	parts := wrap(value, width-labelWidth)
	lines := make([]string, 0, len(parts))
	for i, part := range parts {
		prefix := strings.Repeat(" ", labelWidth)
		if i == 0 && label != "" {
			prefix = t.Faint.Render(paddedLabel(label))
		}
		lines = append(lines, prefix+style.Render(part))
	}
	return lines
}

func paddedLabel(label string) string {
	label = xansi.Truncate(label, labelWidth, "")
	label += strings.Repeat(" ", max(labelWidth-xansi.StringWidth(label), 0))
	return label
}

func wrap(text string, width int) []string {
	if width < 1 {
		width = 1
	}
	var lines []string
	for _, line := range strings.Split(xansi.Wrap(strings.TrimSpace(text), width, ""), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// pack adds whole sections while they fit. When the first section alone is
// taller than height, its non-blank leading lines are kept so the summary wins
// over lower sections.
func pack(sections []section, height int) []string {
	lines := make([]string, 0, height)
	for _, current := range sections {
		if len(current) == 0 {
			continue
		}
		gap := 0
		if len(lines) > 0 {
			gap = 1
		}
		if len(lines)+gap+len(current) <= height {
			if gap > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, current...)
			continue
		}
		if len(lines) == 0 {
			lines = append(lines, clip(current, height)...)
		}
		break
	}
	return lines
}

func clip(current section, limit int) []string {
	lines := make([]string, 0, limit)
	for _, line := range current {
		if line == "" {
			continue
		}
		if len(lines) == limit {
			break
		}
		lines = append(lines, line)
	}
	return lines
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

func shortID(id string) string {
	runes := []rune(strings.TrimSpace(id))
	if len(runes) > 8 {
		runes = runes[:8]
	}
	return string(runes)
}

func plural(count int, noun string) string {
	if count == 1 {
		return fmt.Sprintf("1 %s", noun)
	}
	return fmt.Sprintf("%d %ss", count, noun)
}
