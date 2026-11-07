package export

import (
	"strings"

	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func renderText(blocks []transcript.Block, e env) string {
	var j joiner
	header := e.title()
	if underline := strings.Repeat("=", min(xansi.StringWidth(header), e.width)); underline != "" {
		header += "\n" + underline
	}
	if cwd := oneLine(e.opts.Cwd); cwd != "" {
		header += "\ncwd: " + cwd
	}
	j.add(header)

	for _, b := range blocks {
		j.add(textBlock(b, e))
	}
	return j.String()
}

func textBlock(b transcript.Block, e env) string {
	if nilBlock(b) {
		return ""
	}
	switch b := b.(type) {
	case *transcript.Thinking:
		if !e.opts.IncludeThinking {
			return ""
		}
	case *transcript.Tool:
		if !e.opts.IncludeTools {
			return ""
		}
		return textTool(b, e)
	}
	return strings.Join(trimRightLines(safeRender(b, e.ctx)), "\n")
}

// textTool renders the collapsed tool header exactly like the viewport and
// then appends the complete (untruncated), wrapped and ANSI-free output.
func textTool(b *transcript.Tool, e env) string {
	ctx := e.ctx
	ctx.Tools = false
	header := trimRightLines(safeRender(b, ctx))
	if len(header) == 0 {
		name := oneLine(b.Name)
		if name == "" {
			name = "tool"
		}
		header = []string{"▸ " + name}
	}
	output := strings.TrimRight(clean(b.Output), "\n")
	if strings.TrimSpace(output) == "" {
		return strings.Join(header, "\n")
	}
	output = strings.ReplaceAll(output, "\t", "    ")
	wrapped := strings.Split(xansi.Wrap(output, max(e.width-2, 1), ""), "\n")
	lines := append(header, indent(wrapped, "  ")...)
	return strings.Join(lines, "\n")
}
