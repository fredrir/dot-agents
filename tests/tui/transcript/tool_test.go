package transcript_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func toolContext(width int) transcript.Context {
	th := theme.New(true)
	return transcript.Context{
		Width: width, Theme: th, Markdown: markdown.New(th),
		Now: time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC),
	}
}

func toolPlain(block transcript.Block, c transcript.Context) []string {
	lines := block.Render(c)
	for i := range lines {
		lines[i] = ansi.Strip(lines[i])
	}
	return lines
}

func toolJoined(block transcript.Block, c transcript.Context) string {
	return strings.Join(toolPlain(block, c), "\n")
}

func toolBool(value bool) *bool { return &value }

func toolRows60() string {
	var b strings.Builder
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&b, "row-%02d\n", i)
	}
	return b.String()
}

func toolGutter(line string) string { return ansi.Truncate(line, 2, "") }

func TestToolCategoriesUseFixedGutters(t *testing.T) {
	c := toolContext(80)
	cases := []struct {
		name string
		cat  transcript.Category
		icon string
	}{
		{"bash", transcript.CategoryShell, "$"},
		{"shell", transcript.CategoryShell, "$"},
		{"read", transcript.CategoryRead, "→"},
		{"grep", transcript.CategorySearch, "⌕"},
		{"glob", transcript.CategorySearch, "⌕"},
		{"list", transcript.CategorySearch, "⌕"},
		{"edit", transcript.CategoryEdit, "✎"},
		{"write", transcript.CategoryEdit, "✎"},
		{"subagent", transcript.CategorySubagent, "◆"},
		{"subagent_fork", transcript.CategorySubagent, "◆"},
		{"send_message", transcript.CategorySubagent, "◆"},
		{"interrupt_agent", transcript.CategorySubagent, "◆"},
		{"wait_agent", transcript.CategoryWait, "◷"},
		{"team_task_create", transcript.CategoryTask, "☰"},
		{"team_task_update", transcript.CategoryTask, "☰"},
		{"pin", transcript.CategoryPin, "⌖"},
		{"mcp__other__tool", transcript.CategoryUnknown, "•"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.cat, transcript.ToolCategory(tc.name))
			tool := &transcript.Tool{Name: tc.name, Summary: "ok"}
			line := toolPlain(tool, c)[0]
			want := tc.icon + " "
			if ansi.StringWidth(tc.icon) >= 2 {
				want = tc.icon
			}
			require.True(t, strings.HasPrefix(line, want), "header %q starts with %q", line, want)
			require.Equal(t, 2, ansi.StringWidth(toolGutter(line)), "gutter of %q", line)
			require.Contains(t, line, tc.name)
		})
	}
	require.Equal(t, "shell", transcript.CategoryShell.String())
	require.Equal(t, "unknown", transcript.Category(-1).String())
}

func TestGuttersAlignAcrossBlocks(t *testing.T) {
	c := toolContext(60)
	blocks := []transcript.Block{
		&transcript.User{Text: "hi"},
		&transcript.Thinking{Text: "hm"},
		&transcript.Tool{Name: "read", Label: "a.go"},
		&transcript.Notice{Text: "quiet", Quiet: true},
		&transcript.Failure{Text: "boom"},
	}
	for _, block := range blocks {
		line := toolPlain(block, c)[0]
		require.Equal(t, 2, ansi.StringWidth(toolGutter(line)), "gutter of %T %q", block, line)
	}
}

func TestToolNameUsesCategoryColor(t *testing.T) {
	c := toolContext(80)
	colored := func(tool *transcript.Tool, style lipgloss.Style, name string) {
		t.Helper()
		require.Contains(t, strings.Join(tool.Render(c), "\n"), style.Render(name))
	}
	colored(&transcript.Tool{Name: "bash"}, c.Theme.Accent, "bash")
	colored(&transcript.Tool{Name: "read"}, c.Theme.Muted, "read")
	colored(&transcript.Tool{Name: "grep"}, c.Theme.Muted, "grep")
	colored(&transcript.Tool{Name: "edit", Summary: "done"}, c.Theme.Success, "edit")
	colored(&transcript.Tool{Name: "subagent"}, c.Theme.Agent, "subagent")
}

func TestToolHeaderStates(t *testing.T) {
	c := toolContext(80)
	c.Frame = 3
	now := c.Now
	running := &transcript.Tool{Name: "bash", Label: "long-job", Running: true, Started: now.Add(-2 * time.Second)}
	line := toolPlain(running, c)[0]
	require.Contains(t, line, transcript.Spinner(3))
	require.Contains(t, line, "2s")
	require.Contains(t, line, "bash")
	require.Contains(t, line, "long-job")
	require.True(t, running.IsRunning())
	require.True(t, running.Animated())

	c.Frame = 0
	require.True(t, strings.HasPrefix(toolPlain(running, c)[0], "… bash"), "static first frame uses an ellipsis")

	completed := &transcript.Tool{Name: "read", Label: "main.go", Output: "1\ta\n2\tb\n"}
	require.Contains(t, toolPlain(completed, c)[0], "✓ 2 lines")
	require.False(t, completed.IsRunning())

	withSummary := &transcript.Tool{Name: "bash", Summary: "exit 0"}
	require.Contains(t, toolPlain(withSummary, c)[0], "✓ exit 0")

	interrupted := &transcript.Tool{Name: "bash", Summary: "aborted", Failed: true}
	raw := strings.Join(interrupted.Render(c), "\n")
	require.Contains(t, toolPlain(interrupted, c)[0], "⏸ interrupted")
	require.NotContains(t, toolPlain(interrupted, c)[0], "✗")
	require.Contains(t, raw, c.Theme.Muted.Render("⏸ interrupted"))
	require.NotContains(t, raw, c.Theme.Error.Render("✗"))

	failed := &transcript.Tool{Name: "bash", Summary: "exit 127", Failed: true, Output: "command not found"}
	raw = strings.Join(failed.Render(c), "\n")
	require.Contains(t, toolPlain(failed, c)[0], "✗ exit 127")
	require.Contains(t, raw, c.Theme.Error.Render("✗ exit 127"))
	require.Contains(t, toolJoined(failed, c), "command not found")

	derived := &transcript.Tool{Name: "bash", Failed: true, Output: "first line\nsecond"}
	require.Contains(t, toolPlain(derived, c)[0], "✗ first line")
}

func TestCollapsedPreviewAndFullExpansion(t *testing.T) {
	c := toolContext(80)
	tool := &transcript.Tool{Name: "bash", Label: "seq", Output: toolRows60(), Summary: "exit 0"}

	lines := toolPlain(tool, c)
	require.Len(t, lines, 1+8+1)
	joined := strings.Join(lines, "\n")
	require.Contains(t, joined, "row-00")
	require.Contains(t, joined, "row-07")
	require.NotContains(t, joined, "row-08")
	require.Contains(t, joined, "… 52 more lines, ctrl+x open, click to expand")

	tool.Open = toolBool(true)
	lines = toolPlain(tool, c)
	require.Len(t, lines, 61, "expanded output is never capped")
	joined = strings.Join(lines, "\n")
	for i := 0; i < 60; i++ {
		require.Contains(t, joined, fmt.Sprintf("row-%02d", i))
	}
	require.NotContains(t, joined, "more lines")

	tool.Open = nil
	c.Tools = true
	require.Len(t, toolPlain(tool, c), 61, "global Tools expansion also shows everything")

	tool.Open = toolBool(false)
	require.Len(t, toolPlain(tool, c), 1+8+1, "an explicit collapse overrides the global setting")
}

func TestCompactPreviewKeepsState(t *testing.T) {
	c := toolContext(80)
	c.Compact = true
	tool := &transcript.Tool{Name: "read", Label: "a.go", Output: toolRows60(), Summary: "60 lines"}
	lines := toolPlain(tool, c)
	require.Len(t, lines, 1+4+1)
	require.Contains(t, lines[0], "✓ 60 lines")
	require.Contains(t, strings.Join(lines, "\n"), "… 56 more lines")
	require.Len(t, tool.PreviewLines(80, c), 4)

	c.Compact = false
	require.Len(t, tool.PreviewLines(80, c), 8)
}

func TestFailedBodyIsNeverSilentlyHidden(t *testing.T) {
	c := toolContext(80)
	tool := &transcript.Tool{Name: "bash", Failed: true, Summary: "exit 1", Output: toolRows60()}
	joined := toolJoined(tool, c)
	require.Contains(t, joined, "✗ exit 1")
	require.Contains(t, joined, "row-00")
	require.Contains(t, joined, "… 52 more lines")

	tool.Open = toolBool(true)
	joined = toolJoined(tool, c)
	require.Contains(t, joined, "row-59")
	require.NotContains(t, joined, "more lines")
}

func TestEmptyAndWhitespaceOutput(t *testing.T) {
	c := toolContext(60)
	empty := &transcript.Tool{Name: "bash"}
	require.Len(t, toolPlain(empty, c), 1)
	require.False(t, empty.Viewable())
	require.Nil(t, empty.PreviewLines(60, c))
	require.False(t, empty.IsRunning())

	blank := &transcript.Tool{Name: "bash", Output: " \n\t\n"}
	require.Len(t, toolPlain(blank, c), 1)
	require.False(t, blank.Viewable())

	viewable := &transcript.Tool{Name: "bash", Output: "output"}
	require.True(t, viewable.Viewable())
}

func TestBashPreservesOutputWhitespace(t *testing.T) {
	c := toolContext(80)
	tool := &transcript.Tool{Name: "bash", Output: "    leading\n\tTabbed\ntrailing   spaces", Summary: "exit 0"}
	plain := toolJoined(tool, c)
	require.Contains(t, plain, "    leading")
	require.Contains(t, plain, "    Tabbed")
	require.Contains(t, plain, "trailing   spaces")
	require.Contains(t, plain, "✓ exit 0")
}

const editDiffOutput = `edited main.go

--- a/main.go
+++ b/main.go
@@ -1,2 +1,2 @@
 package main
-import "os"
+import "fmt"
`

func TestEditRendersParsedDiff(t *testing.T) {
	c := toolContext(100)
	tool := &transcript.Tool{Name: "edit", Label: "main.go", Output: editDiffOutput, Summary: "1 replacement"}
	raw := tool.Render(c)
	lines := toolPlain(tool, c)
	require.Len(t, lines, 5, "header plus hunk, context, deletion and addition")
	require.Contains(t, lines[0], "✎ edit")
	require.Contains(t, lines[0], "main.go")
	require.Contains(t, lines[0], "✓ +1 −1")
	require.Equal(t, "  @@ -1,2 +1,2 @@", lines[1])
	require.Equal(t, "  1 1   package main", lines[2], "aligned old/new line numbers on context")
	require.Equal(t, "  2   - import \"os\"", lines[3], "aligned old line number on deletion")
	require.Equal(t, "    2 + import \"fmt\"", lines[4], "aligned new line number on addition")
	require.Contains(t, strings.Join(lines, "\n"), "package main")

	joined := strings.Join(raw, "\n")
	require.Contains(t, joined, c.Theme.Faint.Render("@@ -1,2 +1,2 @@"))
	require.Contains(t, joined, c.Theme.Faint.Render("package main"))
	require.Contains(t, joined, c.Theme.Error.Render("-"))
	require.Contains(t, joined, c.Theme.Success.Render("+"))
	require.NotContains(t, joined, "--- a/main.go")
	require.NotContains(t, joined, "+++ b/main.go")
}

func TestDiffPreviewUsesStandardHint(t *testing.T) {
	var b strings.Builder
	b.WriteString("edited big.go\n\n--- a/big.go\n+++ b/big.go\n@@ -1 +1,30 @@\n")
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&b, "+line-%02d\n", i)
	}
	c := toolContext(100)
	tool := &transcript.Tool{Name: "edit", Label: "big.go", Output: b.String()}
	lines := toolPlain(tool, c)
	require.Len(t, lines, 1+8+1)
	require.Contains(t, strings.Join(lines, "\n"), "… 23 more lines, ctrl+x open, click to expand")

	tool.Open = toolBool(true)
	lines = toolPlain(tool, c)
	require.Len(t, lines, 1+31)
	require.Contains(t, strings.Join(lines, "\n"), "line-29")
}

func TestWriteDiffAndHeaderOnly(t *testing.T) {
	c := toolContext(100)
	write := &transcript.Tool{Name: "write", Label: "main.go", Output: editDiffOutput, Summary: "wrote file"}
	lines := toolPlain(write, c)
	require.Contains(t, lines[0], "✎ write")
	require.Contains(t, lines[0], "✓ +1 −1", "diff stats win over the tool summary")
	require.Contains(t, strings.Join(lines, "\n"), "@@ -1,2 +1,2 @@")

	headerOnly := &transcript.Tool{Name: "write", Label: "notes.txt", Output: "edited notes.txt\n\n", Summary: "wrote 3 lines"}
	lines = toolPlain(headerOnly, c)
	require.Len(t, lines, 1)
	require.Contains(t, lines[0], "notes.txt")
	require.Contains(t, lines[0], "✓ wrote 3 lines")
}

func TestEditFallsBackToPlainOutput(t *testing.T) {
	c := toolContext(80)
	tool := &transcript.Tool{Name: "edit", Label: "a.go", Output: "not a diff\njust text"}
	lines := toolPlain(tool, c)
	require.Len(t, lines, 3)
	joined := strings.Join(lines, "\n")
	require.Contains(t, joined, "not a diff")
	require.Contains(t, joined, "just text")
	require.NotContains(t, joined, "@@")
}

func TestWidthSafetyWithLongAndANSIOutput(t *testing.T) {
	long := strings.Repeat("x", 500)
	ansiLine := "\x1b[31m" + strings.Repeat("r", 120) + "\x1b[0m tail"
	tool := &transcript.Tool{
		Name: "bash", Label: long, Summary: strings.Repeat("s", 120),
		Output: long + "\n" + ansiLine + "\n\tindented\n    four spaces",
	}

	for _, width := range []int{10, 20, 40, 80} {
		c := toolContext(width)
		for i, line := range tool.Render(c) {
			require.LessOrEqual(t, ansi.StringWidth(line), width, "width %d line %d %q", width, i, ansi.Strip(line))
		}
	}

	tool.Open = toolBool(true)
	c := toolContext(80)
	plain := toolJoined(tool, c)
	require.Contains(t, plain, "    indented")
	require.Contains(t, plain, "    four spaces")
	require.Contains(t, plain, "rrrr")
	require.NotContains(t, plain, "\x1b")
	require.NotContains(t, strings.Join(tool.Render(c), "\n"), "\x1b[31m",
		"tool-program ANSI is stripped before the theme styles the line")
	require.Contains(t, plain, "tail", "visible text after the escape survives")
}

func TestContextCompactAndHighlightHooks(t *testing.T) {
	c := toolContext(80)
	tool := &transcript.Tool{Name: "read", Output: "hello"}
	c.Compact = true
	require.True(t, c.Compact)

	called := 0
	c.Highlight = func(block transcript.Block, line int, text string) string {
		called++
		require.Same(t, tool, block)
		require.Equal(t, 0, line)
		return "[" + text + "]"
	}
	lines := tool.Render(c)
	require.Zero(t, called, "blocks leave search highlighting to the viewport")
	require.NotContains(t, strings.Join(lines, "\n"), "[hello]")
	require.Equal(t, "[hello]", c.Highlight(tool, 0, "hello"))
	require.Equal(t, 1, called)
}

func TestUserAttachmentsRenderAsChips(t *testing.T) {
	c := toolContext(60)
	image := llm.ImagePart("image.png", "image/png", []byte{1, 2, 3})
	message := llm.UserContent(llm.OriginTyped, "",
		llm.Part{Kind: llm.PartText, Text: "look at this"},
		image,
	)
	feed := transcript.NewFeed()
	feed.Commit(message)
	blocks := feed.Blocks()
	require.Len(t, blocks, 1)
	user := blocks[0].(*transcript.User)
	require.Len(t, user.Attachments, 1)
	attachment := user.Attachments[0]
	require.True(t, attachment.IsImage)
	require.Equal(t, "image.png", attachment.Name)
	require.Equal(t, "image/png", attachment.MIMEType)
	require.Contains(t, attachment.URL, "data:image/png;base64,")
	require.Greater(t, attachment.Size, int64(0))
	require.Equal(t, int64(3), attachment.Size)

	lines := toolPlain(user, c)
	require.Equal(t, "▍ look at this", lines[0])
	require.Equal(t, "▍ ▧ image.png", lines[1])
	joined := strings.Join(lines, "\n")
	require.NotContains(t, joined, "base64")
	require.NotContains(t, joined, "data:")

	// No attachments keeps the historical rendering.
	plain := &transcript.User{Text: "hello"}
	require.Equal(t, []string{"▍ hello"}, toolPlain(plain, c))
}

func TestUserFileAttachmentsAndAttachmentOnly(t *testing.T) {
	c := toolContext(40)
	file := llm.Part{Kind: "file", Name: "notes.txt", MIMEType: "text/plain", Text: "https://example.test/notes.txt"}
	feed := transcript.NewFeed()
	feed.Commit(llm.UserContent(llm.OriginUser, "", file))
	user := feed.Blocks()[0].(*transcript.User)
	require.Len(t, user.Attachments, 1)
	require.False(t, user.Attachments[0].IsImage)
	require.Equal(t, "notes.txt", user.Attachments[0].Name)
	joined := toolJoined(user, c)
	require.Contains(t, joined, "▤ notes.txt")
	require.NotContains(t, joined, "https://example.test")

	// An attachment-only message renders its chip without an empty text bar.
	feed.Reset([]llm.Message{llm.UserContent(llm.OriginTyped, "", llm.ImagePart("solo.png", "", []byte{9}))})
	user = feed.Blocks()[0].(*transcript.User)
	lines := toolPlain(user, c)
	require.Len(t, lines, 1)
	require.Equal(t, "▍ ▧ solo.png", lines[0])
}

func TestAssistantImagesAreIgnored(t *testing.T) {
	feed := transcript.NewFeed()
	feed.Commit(llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopEnd, Parts: []llm.Part{
		{Kind: llm.PartImage, Name: "chart.png", MIMEType: "image/png", Text: "data:image/png;base64,AAAA"},
	}})
	require.Empty(t, feed.Blocks())
}

func TestFeedAppendAndAppendTool(t *testing.T) {
	c := toolContext(80)
	feed := transcript.NewFeed()
	feed.Commit(llm.UserText(llm.OriginTyped, "", "first"))
	feed.Queue("queued")
	feed.Append(&transcript.Notice{Sender: "shell", Text: "note"})
	tool := feed.AppendTool("bash", "!ls", "a\nb", "exit 0", false)

	blocks := feed.Blocks()
	require.Len(t, blocks, 4)
	require.Same(t, tool, blocks[2])
	require.False(t, tool.Running)
	require.Equal(t, "bash", tool.Name)
	require.Equal(t, "!ls", tool.Label)
	require.Equal(t, "exit 0", tool.Summary)
	require.Contains(t, toolJoined(tool, c), "✓ exit 0")
	require.Contains(t, toolJoined(tool, c), "a")
	require.Contains(t, toolJoined(tool, c), "b")
	require.True(t, blocks[3].(*transcript.User).Pending, "queued input stays last")

	failed := feed.AppendTool("bash", "!false", "boom", "exit 1", true)
	require.Contains(t, toolJoined(failed, c), "✗ exit 1")
	require.Contains(t, toolJoined(failed, c), "boom")

	before := len(feed.Blocks())
	feed.Append(nil)
	require.Len(t, feed.Blocks(), before)
}

func TestReadPreservesNumberedContent(t *testing.T) {
	c := toolContext(80)
	tool := &transcript.Tool{Name: "read", Label: "main.go", Output: "1\tpackage main\n2\t\n3\tfunc main() {}", Summary: "3 lines"}
	lines := toolPlain(tool, c)
	require.Contains(t, lines[0], "→ read")
	require.Contains(t, lines[0], "main.go")
	require.Contains(t, lines[0], "✓ 3 lines")
	joined := strings.Join(lines, "\n")
	require.Contains(t, joined, "1   package main", "numbered content keeps its line numbering")
	require.Contains(t, joined, "3   func main() {}")
}
