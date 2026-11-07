package markdown

import (
	"strings"

	xansi "github.com/charmbracelet/x/ansi"
)

// renderStreaming is the fast path for growing prose. It walks the document
// once, styles the common block and inline constructs, and wraps to the target
// width. It is not a Markdown parser: tables are flattened, nested structures
// are simplified and syntax highlighting is deferred to the committed render.
// Its job is to keep streaming smooth without showing raw Markdown markers.
func (r *Renderer) renderStreaming(text string, width int) []string {
	width = max(width, 10)
	sourceLines := strings.Split(text, "\n")
	lines := make([]string, 0, len(sourceLines)+4)

	var paragraph strings.Builder
	flushParagraph := func() {
		if paragraph.Len() == 0 {
			return
		}
		lines = append(lines, r.paragraph(paragraph.String(), width, baseText, "", "")...)
		paragraph.Reset()
	}

	var (
		inFence      bool
		fenceChar    byte
		fenceLen     int
		continuation string // prefix for a wrapped list item's later lines
	)

	for _, raw := range sourceLines {
		line := expandTabs(raw)
		trimmed := strings.TrimSpace(line)

		if inFence {
			if closesFence(trimmed, fenceChar, fenceLen) {
				inFence = false
				continue
			}
			lines = append(lines, r.codeLine(line, width))
			continue
		}

		if trimmed == "" {
			flushParagraph()
			continuation = ""
			if n := len(lines); n > 0 && lines[n-1] != "" {
				lines = append(lines, "")
			}
			continue
		}

		if fence, length, ok := opensFence(trimmed); ok {
			flushParagraph()
			inFence, fenceChar, fenceLen = true, fence, length
			continuation = ""
			continue
		}

		if isHorizontalRule(trimmed) {
			flushParagraph()
			lines = append(lines, r.inline.rule.Render(strings.Repeat("─", min(width, 8))))
			continuation = ""
			continue
		}

		if level, content, ok := heading(trimmed); ok {
			flushParagraph()
			lines = append(lines, r.headingLines(level, r.plainInline(content, baseText), width)...)
			continuation = ""
			continue
		}

		if isTableRow(trimmed) {
			flushParagraph()
			if !isTableSeparator(trimmed) {
				if cells, ok := tableCells(trimmed); ok {
					lines = append(lines, r.tableLine(cells, width)...)
				}
			}
			continuation = ""
			continue
		}

		if depth, content, ok := blockQuote(trimmed); ok {
			flushParagraph()
			prefix := strings.Repeat("│ ", depth)
			lines = append(lines, r.paragraph(content, width, baseMuted, prefix, prefix)...)
			continuation = ""
			continue
		}

		indent := leadingSpaces(line)
		if item, ok := listItem(trimmed); ok {
			flushParagraph()
			indentText := strings.Repeat("  ", min(indent/2, max(width/2, 0)))
			first, rest := r.listPrefix(indentText, item)
			lines = append(lines, r.paragraph(item.content, width, baseText, first, rest)...)
			continuation = rest
			continue
		}

		if continuation != "" && indent > 0 {
			flushParagraph()
			lines = append(lines, r.paragraph(trimmed, width, baseText, continuation, continuation)...)
			continue
		}

		if indent >= 4 {
			flushParagraph()
			lines = append(lines, r.codeLine(strings.TrimPrefix(line, "    "), width))
			continuation = ""
			continue
		}

		continuation = ""
		if paragraph.Len() > 0 {
			paragraph.WriteByte(' ')
		}
		paragraph.WriteString(trimmed)
	}
	flushParagraph()

	lines = trimBlank(lines)
	for i, line := range lines {
		if xansi.StringWidth(line) > width {
			lines[i] = truncateANSI(line, width)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return lines
}

func (r *Renderer) paragraph(text string, width int, base baseStyle, firstPrefix, restPrefix string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		if firstPrefix == "" {
			return nil
		}
		return []string{truncateANSI(strings.TrimRight(firstPrefix, " "), width)}
	}
	prefixWidth := max(xansi.StringWidth(firstPrefix), xansi.StringWidth(restPrefix))
	bodyWidth := max(width-prefixWidth, 1)

	var body []string
	if hasInlineMarkup(text) {
		body = strings.Split(xansi.Wrap(r.renderInlineANSI(text, base, bodyWidth), bodyWidth, ""), "\n")
	} else {
		body = strings.Split(xansi.Wrap(text, bodyWidth, ""), "\n")
		style := r.inline.style(base, 0)
		for i := range body {
			body[i] = style.Render(strings.TrimRight(body[i], " "))
		}
	}
	return prefixLines(body, firstPrefix, restPrefix)
}

func (r *Renderer) headingLines(level int, text string, width int) []string {
	style := r.inline.heading[min(max(level-1, 0), len(r.inline.heading)-1)]
	if text == "" {
		return []string{style.Render("")}
	}
	wrapped := strings.Split(xansi.Wrap(text, width, ""), "\n")
	for i := range wrapped {
		wrapped[i] = style.Render(strings.TrimRight(wrapped[i], " "))
	}
	return wrapped
}

func (r *Renderer) codeLine(line string, width int) string {
	line = strings.TrimRight(line, " \t")
	if line == "" {
		return ""
	}
	content := xansi.Truncate(line, max(width-2, 1), "")
	return "  " + r.inline.code.Render(content)
}

func (r *Renderer) tableLine(cells []string, width int) []string {
	if len(cells) == 0 {
		return nil
	}
	var b strings.Builder
	for i, cell := range cells {
		if i > 0 {
			b.WriteString(r.inline.bullet.Render(" │ "))
		}
		b.WriteString(r.plainInline(cell, baseText))
	}
	if b.Len() == 0 {
		return nil
	}
	wrapped := strings.Split(xansi.Wrap(b.String(), width, ""), "\n")
	for i := range wrapped {
		wrapped[i] = r.inline.style(baseText, 0).Render(strings.TrimRight(wrapped[i], " "))
	}
	return wrapped
}

type listEntry struct {
	marker  string
	content string
	task    int // 0 none, 1 unchecked, 2 checked
}

func (r *Renderer) listPrefix(indent string, item listEntry) (first, rest string) {
	var marker string
	switch item.task {
	case 1:
		marker = r.inline.taskTodo.Render("○ ")
	case 2:
		marker = r.inline.taskDone.Render("✓ ")
	default:
		marker = r.inline.bullet.Render(item.marker)
	}
	first = indent + marker
	rest = indent + strings.Repeat(" ", max(xansi.StringWidth(marker), 1))
	return first, rest
}

func listItem(text string) (listEntry, bool) {
	if text == "" {
		return listEntry{}, false
	}
	switch text[0] {
	case '-', '*', '+':
		if len(text) == 1 {
			return listEntry{marker: "• "}, true
		}
		if text[1] != ' ' {
			return listEntry{}, false
		}
		content := strings.TrimLeft(text[2:], " ")
		content, task := taskContent(content)
		return listEntry{marker: "• ", content: content, task: task}, true
	}
	index := 0
	for index < len(text) && text[index] >= '0' && text[index] <= '9' {
		index++
	}
	if index == 0 || index >= len(text) || (text[index] != '.' && text[index] != ')') {
		return listEntry{}, false
	}
	if index+1 >= len(text) || text[index+1] != ' ' {
		return listEntry{}, false
	}
	marker := text[:index+1] + " "
	content := strings.TrimLeft(text[index+2:], " ")
	content, task := taskContent(content)
	return listEntry{marker: marker, content: content, task: task}, true
}

func taskContent(content string) (string, int) {
	if len(content) < 3 || content[0] != '[' || content[2] != ']' {
		return content, 0
	}
	switch content[1] {
	case ' ':
		return strings.TrimLeft(content[3:], " "), 1
	case 'x', 'X':
		return strings.TrimLeft(content[3:], " "), 2
	}
	return content, 0
}

func heading(text string) (int, string, bool) {
	level := 0
	for level < len(text) && text[level] == '#' {
		level++
	}
	if level == 0 || level > 6 {
		return 0, "", false
	}
	if level < len(text) && text[level] != ' ' && text[level] != '\t' {
		return 0, "", false
	}
	content := strings.TrimSpace(text[level:])
	if strings.HasSuffix(content, "#") {
		trimmed := strings.TrimRight(content, "#")
		if trimmed != content && strings.HasSuffix(trimmed, " ") {
			content = strings.TrimSpace(trimmed)
		}
	}
	return level, content, true
}

func blockQuote(text string) (int, string, bool) {
	depth := 0
	for strings.HasPrefix(text, ">") {
		depth++
		text = strings.TrimSpace(text[1:])
	}
	if depth == 0 {
		return 0, "", false
	}
	return depth, text, true
}

func opensFence(text string) (byte, int, bool) {
	if len(text) < 3 {
		return 0, 0, false
	}
	marker := text[0]
	if marker != '`' && marker != '~' {
		return 0, 0, false
	}
	length := 0
	for length < len(text) && text[length] == marker {
		length++
	}
	if length < 3 {
		return 0, 0, false
	}
	return marker, length, true
}

func closesFence(text string, marker byte, length int) bool {
	if len(text) < length {
		return false
	}
	count := 0
	for count < len(text) && text[count] == marker {
		count++
	}
	if count < length {
		return false
	}
	return strings.TrimSpace(text[count:]) == ""
}

func isHorizontalRule(text string) bool {
	if len(text) < 3 {
		return false
	}
	var marker byte
	count := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case ' ', '\t':
			continue
		case '-', '*', '_':
			if marker == 0 {
				marker = text[i]
			} else if text[i] != marker {
				return false
			}
			count++
		default:
			return false
		}
	}
	return count >= 3
}

func isTableRow(text string) bool {
	return strings.HasPrefix(text, "|") || (strings.HasSuffix(text, "|") && strings.Count(text, "|") >= 2)
}

func isTableSeparator(text string) bool {
	if !strings.Contains(text, "|") {
		return false
	}
	hasDash := false
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '|', ':', '-', ' ', '\t':
			if text[i] == '-' {
				hasDash = true
			}
		default:
			return false
		}
	}
	return hasDash
}

func tableCells(text string) ([]string, bool) {
	text = strings.TrimSpace(text)
	if len(text) < 2 {
		return nil, false
	}
	text = strings.TrimPrefix(text, "|")
	text = strings.TrimSuffix(text, "|")
	if text == "" {
		return nil, false
	}
	parts := strings.Split(text, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts, true
}

func prefixLines(lines []string, first, rest string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		prefix := rest
		if i == 0 {
			prefix = first
		}
		out[i] = prefix + line
	}
	return out
}

// truncateANSI clips a styled line without leaving a style open. xansi.Truncate
// stops copying before it reaches the closing escapes, so a truncated styled
// line would otherwise bleed colour into the next transcript row.
func truncateANSI(line string, width int) string {
	if xansi.StringWidth(line) <= width {
		return line
	}
	truncated := xansi.Truncate(line, width, "")
	if strings.IndexByte(line, 0x1b) >= 0 && !strings.HasSuffix(truncated, "\x1b[0m") {
		truncated += "\x1b[0m"
	}
	return truncated
}

func leadingSpaces(line string) int {
	n := 0
	for n < len(line) && line[n] == ' ' {
		n++
	}
	return n
}

func expandTabs(text string) string {
	if strings.IndexByte(text, '\t') < 0 {
		return text
	}
	return strings.ReplaceAll(text, "\t", "    ")
}
