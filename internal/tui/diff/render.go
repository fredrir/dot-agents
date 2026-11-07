package diff

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/textsafe"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

type Options struct {
	LineNumbers bool
	Preview int
	ShowStats bool
	TabWidth int
}

const defaultTabWidth = 4

func Render(t *theme.Theme, f File, width int, opts Options) []string {
	if width <= 0 {
		return nil
	}
	if t == nil {
		t = &theme.Theme{}
	}
	tabWidth := opts.TabWidth
	if tabWidth <= 0 {
		tabWidth = defaultTabWidth
	}
	tabWidth = min(tabWidth, 32)

	out := make([]string, 0, len(f.Lines)+2)
	if header := renderHeader(t, f, width, opts); header != "" {
		out = append(out, header)
	}

	body := visible(f.Lines)
	hidden := 0
	if opts.Preview > 0 && len(body) > opts.Preview {
		hidden = len(body) - opts.Preview
		body = body[:opts.Preview]
	}

	numWidth := numberWidth(f.Lines)
	numbers := opts.LineNumbers && numWidth*2+4 < width
	for _, line := range body {
		out = append(out, renderLine(t, line, width, numbers, numWidth, tabWidth)...)
	}
	if hidden > 0 {
		marker := fmt.Sprintf("… %d more %s", hidden, plural(hidden, "line", "lines"))
		out = append(out, xansi.Truncate(t.Faint.Render(marker), width, ""))
	}

	for i := range out {
		out[i] = xansi.Truncate(out[i], width, "")
	}
	return out
}

func visible(lines []Line) []Line {
	out := make([]Line, 0, len(lines))
	for _, line := range lines {
		line.Text = textsafe.Sanitize(line.Text)
		if line.Kind == Header && redundantHeader(line.Text) {
			continue
		}
		out = append(out, line)
	}
	return out
}

func redundantHeader(text string) bool {
	return hasPrefix(text, "diff --git ", "diff --cc ", "diff --combined ", "index ", "--- ", "+++ ")
}

func numberWidth(lines []Line) int {
	digits := 1
	for _, line := range lines {
		if line.HasOld {
			digits = max(digits, len(strconv.Itoa(line.OldNo)))
		}
		if line.HasNew {
			digits = max(digits, len(strconv.Itoa(line.NewNo)))
		}
	}
	return digits
}

func renderHeader(t *theme.Theme, f File, width int, opts Options) string {
	stats := ""
	if opts.ShowStats && (f.Added > 0 || f.Removed > 0) {
		stats = t.Success.Render("+"+strconv.Itoa(f.Added)) + " " + t.Error.Render("-"+strconv.Itoa(f.Removed))
	}
	switch {
	case f.Path == "" && stats == "":
		return ""
	case f.Path == "":
		return xansi.Truncate(stats, width, "")
	}

	room := width
	if stats != "" {
		room -= xansi.StringWidth(stats) + 2
	}
	if room < 1 {
		return xansi.Truncate(stats, width, "")
	}
	path := xansi.Truncate(textsafe.OneLine(f.Path), room, "…")
	header := t.Text.Render(path)
	if stats != "" {
		header += "  " + stats
	}
	return xansi.Truncate(header, width, "")
}

func renderLine(t *theme.Theme, line Line, width int, numbers bool, numWidth, tabWidth int) []string {
	text := expandTabs(line.Text, tabWidth)
	switch line.Kind {
	case Hunk:
		return styledWrap(t.Faint, text, width)
	case Meta:
		return styledWrap(t.Muted, text, width)
	case Header:
		return styledWrap(t.Faint, text, width)
	default:
		return renderContent(t, line, text, width, numbers, numWidth)
	}
}

func renderContent(t *theme.Theme, line Line, text string, width int, numbers bool, numWidth int) []string {
	style, sign := t.Faint, " "
	switch line.Kind {
	case Add:
		style, sign = t.Success, "+"
	case Del:
		style, sign = t.Error, "-"
	default:
	}

	prefixWidth := 2
	var prefix strings.Builder
	if numbers {
		prefixWidth = numWidth*2 + 4
		prefix.WriteString(t.Faint.Render(fmt.Sprintf("%*s %*s ", numWidth, oldCell(line), numWidth, newCell(line))))
	}
	if text == "" {
		prefix.WriteString(style.Render(sign))
		return []string{prefix.String()}
	}
	prefix.WriteString(style.Render(sign))
	prefix.WriteString(" ")

	available := width - prefixWidth
	if available < 1 {
		plain := sign + " " + text
		return []string{xansi.Truncate(style.Render(plain), width, "")}
	}

	parts := wrapText(text, available)
	out := make([]string, 0, len(parts))
	for i, part := range parts {
		if i == 0 {
			out = append(out, prefix.String()+style.Render(part))
			continue
		}
		out = append(out, strings.Repeat(" ", prefixWidth)+style.Render(part))
	}
	return out
}

func oldCell(line Line) string {
	if !line.HasOld {
		return ""
	}
	return strconv.Itoa(line.OldNo)
}

func newCell(line Line) string {
	if !line.HasNew {
		return ""
	}
	return strconv.Itoa(line.NewNo)
}

func styledWrap(style lipgloss.Style, text string, width int) []string {
	parts := wrapText(text, width)
	out := make([]string, len(parts))
	for i, part := range parts {
		if part == "" {
			out[i] = ""
			continue
		}
		out[i] = style.Render(part)
	}
	return out
}

func wrapText(text string, width int) []string {
	var out []string
	for _, raw := range strings.Split(text, "\n") {
		raw = strings.TrimSuffix(raw, "\r")
		if width < 1 || xansi.StringWidth(raw) <= width {
			out = append(out, raw)
			continue
		}
		wrapped := xansi.Wrap(raw, width, "")
		out = append(out, strings.Split(wrapped, "\n")...)
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

func expandTabs(text string, width int) string {
	if width < 1 || !strings.ContainsRune(text, '\t') {
		return text
	}
	var buf strings.Builder
	column := 0
	for _, r := range text {
		if r == '\t' {
			spaces := width - column%width
			buf.WriteString(strings.Repeat(" ", spaces))
			column += spaces
			continue
		}
		if r == '\n' {
			buf.WriteRune(r)
			column = 0
			continue
		}
		buf.WriteRune(r)
		column += xansi.StringWidth(string(r))
	}
	return buf.String()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
