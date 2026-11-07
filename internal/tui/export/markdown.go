package export

import (
	"html"
	"strings"

	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func renderMarkdown(blocks []transcript.Block, e env) string {
	var j joiner
	header := "# " + escapeMetadata(e.title())
	if cwd := oneLine(e.opts.Cwd); cwd != "" {
		header += "\n\n`" + strings.ReplaceAll(cwd, "`", "'") + "`"
	}
	j.add(header)

	for _, b := range blocks {
		j.add(markdownBlock(b, e))
	}
	return j.String()
}

func markdownBlock(b transcript.Block, e env) string {
	if nilBlock(b) {
		return ""
	}
	switch b := b.(type) {
	case *transcript.User:
		return markdownUser(b)
	case *transcript.Prose:
		return strings.TrimSpace(clean(b.Text))
	case *transcript.Thinking:
		if !e.opts.IncludeThinking {
			return ""
		}
		return markdownThinking(b)
	case *transcript.Tool:
		if !e.opts.IncludeTools {
			return ""
		}
		return markdownTool(b)
	case *transcript.Notice:
		return markdownNotice(b)
	case *transcript.Failure:
		return markdownFailure(b)
	case *transcript.Marker:
		text := strings.TrimSpace(clean(b.Text))
		if text == "" {
			return ""
		}
		return "*" + text + "*"
	default:
		// Unknown blocks fall back to their rendered text so custom block
		// types still appear in exports.
		return strings.Join(safeRender(b, e.ctx), "\n")
	}
}

func markdownUser(b *transcript.User) string {
	text := strings.TrimRight(clean(b.Text), "\n")
	if strings.TrimSpace(text) == "" {
		return "> **You**"
	}
	var out strings.Builder
	out.WriteString("> **You**\n>\n")
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			out.WriteByte('\n')
		}
		out.WriteByte('>')
		if line != "" {
			out.WriteByte(' ')
			out.WriteString(line)
		}
	}
	return out.String()
}

func markdownThinking(b *transcript.Thinking) string {
	summary := "Thinking"
	if d := duration(b.Took); d != "" {
		summary += " (" + d + ")"
	}
	text := strings.TrimSpace(clean(b.Text))
	if text == "" {
		return "<details>\n<summary>" + summary + "</summary>\n</details>"
	}
	var body strings.Builder
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			body.WriteString("\n>\n")
		}
		body.WriteString("> *")
		body.WriteString(html.EscapeString(line))
		body.WriteString("*")
	}
	return "<details>\n<summary>" + summary + "</summary>\n\n" + body.String() + "\n\n</details>"
}

func markdownTool(b *transcript.Tool) string {
	name := escapeMetadata(oneLine(b.Name))
	if name == "" {
		name = "tool"
	}
	var out strings.Builder
	out.WriteString("**")
	out.WriteString(name)
	out.WriteString("**")
	if label := escapeMetadata(oneLine(b.Label)); label != "" {
		out.WriteByte(' ')
		out.WriteString(label)
	}
	if summary := escapeMetadata(oneLine(b.Summary)); summary != "" {
		out.WriteString(" — ")
		out.WriteString(summary)
	}
	switch {
	case b.Failed:
		out.WriteString(" — **failed**")
	case b.Running:
		out.WriteString(" — running")
	}
	output := strings.TrimRight(clean(b.Output), "\n")
	if strings.TrimSpace(output) != "" {
		out.WriteString("\n\n")
		out.WriteString(fenced(output, languageHint(b.Name)))
	}
	return out.String()
}

func markdownNotice(b *transcript.Notice) string {
	sender := escapeMetadata(oneLine(b.Sender))
	if sender == "" {
		sender = "notice"
	}
	text := strings.TrimRight(clean(b.Text), "\n")
	if strings.TrimSpace(text) == "" {
		return "> " + sender + ":"
	}
	var out strings.Builder
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			out.WriteByte('\n')
		}
		if i == 0 {
			out.WriteString("> ")
			out.WriteString(sender)
			out.WriteString(": ")
		} else {
			out.WriteString("> ")
		}
		out.WriteString(line)
	}
	return out.String()
}

func markdownFailure(b *transcript.Failure) string {
	text := strings.TrimSpace(clean(b.Text))
	if text == "" {
		return "**Error:**"
	}
	return "**Error:** " + text
}

// escapeMetadata escapes the characters that can start raw HTML in Markdown
// metadata such as a document title, tool name, label or summary. Prose and
// fenced tool output are deliberately left as the author wrote them.
func escapeMetadata(s string) string { return metadataEscaper.Replace(s) }

var metadataEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// fenced wraps content in a backtick fence that is longer than any run of
// backticks in the content, so tool output cannot terminate its own fence.
func fenced(content, hint string) string {
	content = strings.TrimRight(content, "\n")
	longest, run := 0, 0
	for _, r := range content {
		if r == '`' {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	width := 3
	if longest >= width {
		width = longest + 1
	}
	fence := strings.Repeat("`", width)
	var out strings.Builder
	out.WriteString(fence)
	out.WriteString(hint)
	out.WriteByte('\n')
	out.WriteString(content)
	if content != "" {
		out.WriteByte('\n')
	}
	out.WriteString(fence)
	return out.String()
}

func languageHint(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "bash", "sh":
		return "bash"
	case "edit":
		return "diff"
	default:
		return "text"
	}
}
