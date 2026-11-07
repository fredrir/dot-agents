// Package welcome renders the empty-conversation screen and the setup hint
// shown when no model is configured. It is pure rendering: the app supplies
// the status, the available controls and the area to fill.
package welcome

import (
	"fmt"
	"os"
	"sort"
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
	// maxTightControls limits the controls shown when the screen is too short
	// for the full grid; one or two rows are enough to keep keys discoverable.
	maxTightControls = 2
)

// Weights used when the full layout does not fit. Higher weights survive
// tight heights; lines of equal weight keep their display order.
const (
	weightHeader       = 10000
	weightSummary      = 5000
	weightControl      = 720
	weightGuidance     = 700
	weightHint         = 560
	weightDetail       = 500
	weightControlTitle = 401
	weightFixTitle     = 400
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
// small the layout is recomputed from priorities instead of dropping whole
// lower sections: the headline and config are kept, then the first-run fix
// guidance, one or two control rows and the final hint. Blank separator lines
// and optional summary details go first. Every returned line is at most width
// visible cells; lines are always ANSI safe and the result has exactly
// max(height, 0) lines. A nil theme or a non-positive width returns nil.
func Render(t *theme.Theme, st Status, width, height int, controls []Control) []string {
	if t == nil || width <= 0 || height <= 0 {
		return nil
	}
	measure := min(width, maxWidth)
	sections := build(t, st, measure, controls)
	var lines []string
	if totalHeight(sections) <= height {
		lines = flatten(sections)
	} else {
		lines = packTight(tightLayout(t, st, measure, controls), height)
	}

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

type tightLine struct {
	text   string
	weight int
}

type tightPart []tightLine

func totalHeight(sections []section) int {
	total := 0
	for _, current := range sections {
		if len(current) == 0 {
			continue
		}
		if total > 0 {
			total++ // blank line between sections
		}
		total += len(current)
	}
	return total
}

func flatten(sections []section) []string {
	lines := make([]string, 0, totalHeight(sections))
	for _, current := range sections {
		if len(current) == 0 {
			continue
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, current...)
	}
	return lines
}

// tightLayout builds the priority layout used when the full screen does not
// fit. It keeps the summary, first-run guidance, compact controls and hint, and
// drops the config snippet and the rest of the controls grid.
func tightLayout(t *theme.Theme, st Status, width int, controls []Control) []tightPart {
	parts := []tightPart{tightTop(top(t, st, width))}
	if !st.Configured {
		parts = append(parts, tightFix(fixText(t, width)))
	}
	if list := compactControls(t, controls, width); len(list) > 0 {
		parts = append(parts, tightControls(list))
	}
	parts = append(parts, tightPart{{text: hint(t, st), weight: weightHint}})
	return parts
}

func tightTop(lines section) tightPart {
	out := make(tightPart, 0, len(lines))
	rank := 0
	for _, line := range lines {
		if line == "" {
			continue
		}
		weight := weightDetail
		switch rank {
		case 0:
			weight = weightHeader
		case 1:
			weight = weightSummary
		}
		out = append(out, tightLine{text: line, weight: weight})
		rank++
	}
	return out
}

func tightFix(lines section) tightPart {
	out := make(tightPart, 0, len(lines))
	for i, line := range lines {
		weight := weightGuidance
		if i == 0 {
			weight = weightFixTitle
		}
		out = append(out, tightLine{text: line, weight: weight})
	}
	return out
}

func tightControls(lines section) tightPart {
	out := make(tightPart, 0, len(lines))
	for i, line := range lines {
		weight := weightControl
		if i == 0 {
			weight = weightControlTitle
		}
		out = append(out, tightLine{text: line, weight: weight})
	}
	return out
}

func compactControls(t *theme.Theme, controls []Control, width int) section {
	items := make([]Control, 0, maxTightControls)
	for _, control := range controls {
		if strings.TrimSpace(control.Keys) == "" || strings.TrimSpace(control.Label) == "" {
			continue
		}
		items = append(items, control)
		if len(items) == maxTightControls {
			break
		}
	}
	return controlsSection(t, items, width)
}

// packTight selects lines by weight until height is full. It never leaves a
// blank row while a weighted line (including the final hint or a control row)
// could still fit.
func packTight(parts []tightPart, height int) []string {
	type candidate struct {
		part   int
		line   int
		weight int
	}
	var candidates []candidate
	for p, part := range parts {
		for l, line := range part {
			candidates = append(candidates, candidate{part: p, line: l, weight: line.weight})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].weight > candidates[j].weight })

	chosen := make([][]bool, len(parts))
	for p := range parts {
		chosen[p] = make([]bool, len(parts[p]))
	}
	for _, candidate := range candidates {
		chosen[candidate.part][candidate.line] = true
		if tightHeight(parts, chosen) > height {
			chosen[candidate.part][candidate.line] = false
		}
	}

	lines := make([]string, 0, height)
	for p := range parts {
		first := true
		for l := range parts[p] {
			if !chosen[p][l] {
				continue
			}
			if first && len(lines) > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, parts[p][l].text)
			first = false
		}
	}
	return lines
}

func tightHeight(parts []tightPart, chosen [][]bool) int {
	total, used := 0, 0
	for p := range parts {
		count := 0
		for l := range parts[p] {
			if chosen[p][l] {
				count++
			}
		}
		if count > 0 {
			total += count
			used++
		}
	}
	if used > 1 {
		total += used - 1
	}
	return total
}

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
		lines = append(lines, row(t, width, "config", shortenHome(st.ConfigPath), t.Muted)...)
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
		lines = append(lines, row(t, width, "config", shortenHome(st.ConfigPath), t.Muted)...)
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
	lines := fixText(t, width)
	return append(lines, snippet(t, width)...)
}

// fixText is the first-run guidance without the config snippet. It only names
// controls that exist: ctrl+, opens settings and /setup starts this wizard from
// the composer. The config path is shown in the summary above (and in the
// snippet).
func fixText(t *theme.Theme, width int) section {
	lines := make(section, 0, 3)
	lines = append(lines, t.Muted.Bold(true).Render("To fix"))
	text := "Press ctrl+, for settings, or type /setup in the composer. You can also add a provider to the config file."
	for _, line := range wrap(text, width) {
		lines = append(lines, t.Text.Render(line))
	}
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
