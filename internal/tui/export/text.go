package export

import (
	"strings"
	"unicode/utf8"

	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

// textBuf is a reusable output buffer. Unlike strings.Builder.Reset, which
// drops its backing array, Reset keeps the capacity: a 2000-block export
// writes every section through this one buffer.
type textBuf struct{ b []byte }

func (t *textBuf) Reset()                 { t.b = t.b[:0] }
func (t *textBuf) Bytes() []byte          { return t.b }
func (t *textBuf) WriteByte(c byte) error { t.b = append(t.b, c); return nil }
func (t *textBuf) WriteString(s string) (int, error) {
	t.b = append(t.b, s...)
	return len(s), nil
}

// renderText serialises blocks as human-readable plain text.
//
// Unlike the viewport renderer it never draws interactive affordances (the
// user bar, tool previews, "ctrl+x" hints) and never truncates tool output.
// Blocks are read from their source fields, so no Markdown goes through
// glamour and no terminal styling is emitted; the result is meant to be read,
// searched and pasted outside the terminal.
func renderText(blocks []transcript.Block, e env) string {
	width := max(e.width, 1)
	var j joiner
	j.b.Grow(textEstimate(blocks, e, width))
	var scratch textBuf

	title := e.title()
	if underline := strings.Repeat("=", min(xansi.StringWidth(title), width)); underline != "" {
		title += "\n" + underline
	}
	scratch.WriteString(title)
	if cwd := oneLine(e.opts.Cwd); cwd != "" {
		scratch.WriteByte('\n')
		writeTextLines(&scratch, "cwd: "+cwd, width, true)
	}
	j.addBytes(scratch.Bytes())

	for _, block := range blocks {
		// Reuse one scratch buffer for every section: clear it, then hand the
		// finished bytes to the joiner (which copies them immediately).
		scratch.Reset()
		writeTextBlock(&scratch, block, e, width)
		j.addBytes(scratch.Bytes())
	}
	return j.String()
}

// textEstimate approximates the final byte size from the blocks' source
// fields. Growing the output builder once avoids the repeated doubling (and
// copying) that dominates a large export.
func textEstimate(blocks []transcript.Block, e env, width int) int {
	size := len(e.title()) + len(e.opts.Cwd) + 64
	for _, block := range blocks {
		if nilBlock(block) {
			continue
		}
		switch b := block.(type) {
		case *transcript.User:
			size += len(b.Text) + 8
			for _, attachment := range b.Attachments {
				size += len(attachment.Name) + 16
			}
		case *transcript.Prose:
			size += len(b.Text) + 2
		case *transcript.Thinking:
			if e.opts.IncludeThinking {
				size += len(b.Text) + 24
			}
		case *transcript.Tool:
			if !e.opts.IncludeTools {
				continue
			}
			size += len(b.Name) + len(b.Label) + len(b.Summary) + 24
			size += len(b.Output) + len(b.Output)/width + 1
		case *transcript.Notice:
			size += len(b.Sender) + len(b.Text) + 8
		case *transcript.Failure:
			size += len(b.Text) + 8
		case *transcript.Marker:
			size += len(b.Text) + 2
		default:
			size += 64
		}
	}
	return size
}

func writeTextBlock(out *textBuf, block transcript.Block, e env, width int) {
	if nilBlock(block) {
		return
	}
	switch b := block.(type) {
	case *transcript.User:
		writeTextUser(out, b, width)
	case *transcript.Prose:
		writeTextProse(out, b, width)
	case *transcript.Thinking:
		if e.opts.IncludeThinking {
			writeTextThinking(out, b, width)
		}
	case *transcript.Tool:
		if e.opts.IncludeTools {
			writeTextTool(out, b, width)
		}
	case *transcript.Notice:
		writeTextNotice(out, b, width)
	case *transcript.Failure:
		writeTextFailure(out, b, width)
	case *transcript.Marker:
		writeTextMarker(out, b, width)
	default:
		// Unknown blocks fall back to their rendered text so custom block
		// types still appear in exports. safeRender strips ANSI/control
		// sequences and recovers from panics.
		for _, line := range safeRender(block, e.ctx) {
			writeTextLine(out, line, width, true)
		}
	}
}

func writeTextUser(out *textBuf, b *transcript.User, width int) {
	out.WriteString("You\n")
	if text := strings.Trim(clean(b.Text), "\n"); strings.TrimSpace(text) != "" {
		writeTextLines(out, text, width, true)
	}
	for _, attachment := range b.Attachments {
		writeTextLine(out, attachmentChip(attachment), width, true)
	}
}

// attachmentChip names an attachment without revealing its URL (which may be
// a large data URL or a private reference).
func attachmentChip(a transcript.Attachment) string {
	name := oneLine(a.Name)
	if a.IsImage {
		if name == "" {
			name = "image"
		}
		return "[image: " + name + "]"
	}
	if name == "" {
		name = "attachment"
	}
	return "[attachment: " + name + "]"
}

func writeTextProse(out *textBuf, b *transcript.Prose, width int) {
	writeTextLines(out, b.Text, width, true)
}

func writeTextThinking(out *textBuf, b *transcript.Thinking, width int) {
	label := "Thinking"
	if d := duration(b.Took); d != "" {
		label += " (" + d + ")"
	}
	writeTextLine(out, label, width, true)
	if text := strings.Trim(clean(b.Text), "\n"); strings.TrimSpace(text) != "" {
		writeTextLines(out, text, width, true)
	}
}

// writeTextTool writes a single plain header line followed by the complete
// tool output, verbatim. The viewport preview ("... N more lines · ctrl+x
// open · click to expand") is deliberately not used: its lines would duplicate
// the output and it is meaningless in a file.
func writeTextTool(out *textBuf, b *transcript.Tool, width int) {
	writeTextLine(out, textToolHeader(b), width, true)
	output := strings.TrimRight(clean(b.Output), "\n")
	if strings.TrimSpace(output) == "" {
		return
	}
	// Hard wrapping keeps every source character in order: diff signs, column
	// alignment and generated text are not reflowed.
	writeTextLines(out, output, width, false)
}

func textToolHeader(b *transcript.Tool) string {
	name := oneLine(b.Name)
	if name == "" {
		name = "tool"
	}
	var out strings.Builder
	out.WriteString(name)
	if label := oneLine(b.Label); label != "" {
		out.WriteString("  ")
		out.WriteString(label)
	}
	if summary := oneLine(b.Summary); summary != "" {
		out.WriteString(" — ")
		out.WriteString(summary)
	}
	if state := textToolState(b); state != "" {
		out.WriteString(" — ")
		out.WriteString(state)
	}
	return out.String()
}

func textToolState(b *transcript.Tool) string {
	switch {
	case b.Running:
		return "running"
	case interruptedSummary(b.Summary):
		return "interrupted"
	case b.Failed:
		return "failed"
	default:
		return ""
	}
}

// interruptedSummary mirrors the viewport: an abort is not a failure even when
// the kernel marks the call failed.
func interruptedSummary(summary string) bool {
	s := strings.ToLower(strings.TrimSpace(summary))
	return strings.HasPrefix(s, "aborted") || strings.HasPrefix(s, "interrupted") ||
		s == "cancelled" || s == "canceled"
}

func writeTextNotice(out *textBuf, b *transcript.Notice, width int) {
	sender := oneLine(b.Sender)
	if sender == "" {
		sender = "notice"
	}
	line := sender + ":"
	if text := strings.Trim(clean(b.Text), "\n"); strings.TrimSpace(text) != "" {
		line += " " + text
	}
	writeTextLines(out, line, width, true)
}

func writeTextFailure(out *textBuf, b *transcript.Failure, width int) {
	line := "Error:"
	if text := strings.Trim(clean(b.Text), "\n"); strings.TrimSpace(text) != "" {
		line += " " + text
	}
	writeTextLines(out, line, width, true)
}

func writeTextMarker(out *textBuf, b *transcript.Marker, width int) {
	writeTextLines(out, strings.Trim(clean(b.Text), "\n"), width, true)
}

// writeTextLines writes text as wrapped lines. Source line breaks are
// preserved; every line is stripped of escape/control sequences, tabs are
// expanded and trailing spaces are trimmed. wordWrap reflows words, while
// hard wrapping (used for tool output) cuts at the width without moving
// characters.
func writeTextLines(out *textBuf, text string, width int, wordWrap bool) {
	text = expandTabs(clean(text), 4)
	if text == "" {
		return
	}
	for {
		line, rest, more := cutLine(text)
		writeTextLine(out, line, width, wordWrap)
		if !more {
			return
		}
		text = rest
	}
}

func cutLine(s string) (line, rest string, more bool) {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i], s[i+1:], true
	}
	return s, "", false
}

func writeTextLine(out *textBuf, line string, width int, wordWrap bool) {
	line = strings.TrimRight(line, " ")
	if line == "" {
		out.WriteByte('\n')
		return
	}
	if cellWidth(line) <= width {
		out.WriteString(line)
		out.WriteByte('\n')
		return
	}
	if wordWrap {
		writeWordWrapped(out, line, width)
		return
	}
	writeHardWrapped(out, line, width)
}

// writeWordWrapped reflows one long line on word boundaries. Leading
// indentation is kept and Markdown list/quote markers get a hanging indent so
// their continuation lines stay aligned.
func writeWordWrapped(out *textBuf, line string, width int) {
	start := leadingSpaces(line)
	if start >= width {
		start = 0
	}
	lead, prefix := line[:start], textIndent(line)
	cont := start
	if len(prefix) < width {
		cont = len(prefix)
	} else {
		prefix = lead
	}
	rest := line[start:]
	out.WriteString(lead)
	col := start
	first := true
	for rest != "" {
		for rest != "" && rest[0] == ' ' {
			rest = rest[1:]
		}
		if rest == "" {
			break
		}
		word := rest
		if i := strings.IndexByte(rest, ' '); i >= 0 {
			word, rest = rest[:i], rest[i:]
		} else {
			rest = ""
		}
		if !first {
			if col+1+cellWidth(word) <= width {
				out.WriteByte(' ')
				col++
			} else {
				out.WriteByte('\n')
				out.WriteString(prefix)
				col = cont
			}
		}
		for word != "" {
			room := width - col
			if room < 1 {
				out.WriteByte('\n')
				out.WriteString(prefix)
				col = cont
				room = width - col
			}
			head, tail := cutCells(word, room)
			if head == "" {
				head, tail = firstCluster(word)
			}
			out.WriteString(head)
			col += cellWidth(head)
			word = tail
			if word != "" {
				out.WriteByte('\n')
				out.WriteString(prefix)
				col = cont
			}
		}
		first = false
	}
	out.WriteByte('\n')
}

// writeHardWrapped cuts one long line at exactly width cells and repeats its
// leading indentation on continuation lines. Characters are never reordered
// or dropped.
func writeHardWrapped(out *textBuf, line string, width int) {
	lead := leadingSpaces(line)
	if lead >= width {
		lead = 0
	}
	prefix := line[:lead]
	rest := line[lead:]
	out.WriteString(prefix)
	col := lead
	for rest != "" {
		room := width - col
		if room < 1 {
			out.WriteByte('\n')
			out.WriteString(prefix)
			col = lead
			room = width - col
		}
		head, tail := cutCells(rest, room)
		if head == "" {
			head, tail = firstCluster(rest)
		}
		out.WriteString(head)
		rest = tail
		if rest != "" {
			out.WriteByte('\n')
			out.WriteString(prefix)
			col = lead
		}
	}
	out.WriteByte('\n')
}

// textIndent returns the continuation prefix for a wrapped prose line. Bullet
// lists, blockquotes and ordered lists keep their content aligned under the
// first character after the marker.
func textIndent(line string) string {
	i := leadingSpaces(line)
	if i >= len(line) {
		return line[:i]
	}
	switch line[i] {
	case '-', '*', '+', '>':
		if i+1 < len(line) && line[i+1] == ' ' {
			return strings.Repeat(" ", i+2)
		}
	}
	j := i
	for j < len(line) && line[j] >= '0' && line[j] <= '9' {
		j++
	}
	if j > i && j+1 < len(line) && line[j] == '.' && line[j+1] == ' ' {
		return strings.Repeat(" ", j+2)
	}
	return line[:i]
}

func leadingSpaces(s string) int {
	i := 0
	for i < len(s) && s[i] == ' ' {
		i++
	}
	return i
}

// cellWidth reports the display width of an ANSI-free string. Printable ASCII
// is measured in bytes, which is exact and avoids grapheme segmentation on the
// common path.
func cellWidth(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return xansi.StringWidth(s)
		}
	}
	return len(s)
}

// cutCells splits an ANSI-free string at limit cells, preferring an ASCII
// prefix fast path. It always makes progress when limit is positive.
func cutCells(s string, limit int) (head, rest string) {
	if limit <= 0 {
		return "", s
	}
	n := min(limit, len(s))
	for i := 0; i < n; i++ {
		if s[i] >= 0x80 {
			return cutGraphemes(s, limit)
		}
	}
	if len(s) <= limit {
		return s, ""
	}
	return s[:limit], s[limit:]
}

func cutGraphemes(s string, limit int) (head, rest string) {
	width := 0
	for i := 0; i < len(s); {
		cluster, w := xansi.FirstGraphemeCluster(s[i:], xansi.GraphemeWidth)
		if cluster == "" {
			// Malformed UTF-8: consume one byte so wrapping always advances.
			_, size := utf8.DecodeRuneInString(s[i:])
			size = max(size, 1)
			cluster, w = s[i:i+size], 1
		}
		if width+w > limit {
			return s[:i], s[i:]
		}
		width += w
		i += len(cluster)
	}
	return s, ""
}

func firstCluster(s string) (head, rest string) {
	cluster, _ := xansi.FirstGraphemeCluster(s, xansi.GraphemeWidth)
	if cluster == "" {
		_, size := utf8.DecodeRuneInString(s)
		size = max(size, 1)
		return s[:size], s[size:]
	}
	return cluster, s[len(cluster):]
}

// expandTabs expands tabs on fixed-width stops (newlines reset the column).
// Text without tabs is returned as-is.
func expandTabs(s string, tabWidth int) string {
	if tabWidth < 1 || !strings.ContainsRune(s, '\t') {
		return s
	}
	var out strings.Builder
	out.Grow(len(s) + 8)
	col := 0
	for _, r := range s {
		switch r {
		case '\n':
			out.WriteByte('\n')
			col = 0
		case '\t':
			spaces := tabWidth - col%tabWidth
			out.WriteString(strings.Repeat(" ", spaces))
			col += spaces
		default:
			out.WriteRune(r)
			if r < utf8.RuneSelf {
				col++
			} else {
				col += xansi.StringWidth(string(r))
			}
		}
	}
	return out.String()
}
