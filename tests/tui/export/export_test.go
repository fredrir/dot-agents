package export_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/export"
	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

var exportedAt = time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)

func testContext() transcript.Context {
	t := theme.New(true)
	return transcript.Context{Width: 72, Theme: t, Markdown: markdown.New(t), Now: exportedAt}
}

func testOptions(format export.Format) export.Options {
	return export.Options{
		Title:           "Review & merge <now>",
		Width:           72,
		IncludeThinking: true,
		IncludeTools:    true,
		Theme:           theme.New(true),
		Format:          format,
		Cwd:             "/tmp/project",
		Now:             exportedAt,
	}
}

func fixture() []transcript.Block {
	return []transcript.Block{
		&transcript.User{Text: "Please review <script>alert(1)</script> & tell me"},
		&transcript.Prose{Text: "## Findings\n\n- **bold** item\n- second"},
		&transcript.Thinking{Text: "compare the two approaches", Took: 2 * time.Second},
		&transcript.Tool{
			Name: "bash", Label: "go test ./...", Summary: "exit 1", Failed: true,
			Output: "\x1b[31mFAIL\x1b[0m\nline two",
		},
		&transcript.Tool{
			Name: "edit", Label: "main.go",
			Output: "--- a/main.go\n+++ b/main.go\n@@ -1,2 +1,2 @@\n-old\n+new\n context",
		},
		&transcript.Tool{Name: "read", Label: "README.md", Output: "hello\nthere"},
		&transcript.Notice{Sender: "lead", Text: "please check the diff"},
		&transcript.Failure{Text: "connection reset by peer"},
		&transcript.Marker{Text: "turn 2"},
	}
}

func TestParseFormat(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want export.Format
	}{
		{"md", export.Markdown},
		{"MARKDOWN", export.Markdown},
		{".md", export.Markdown},
		{"txt", export.Text},
		{" text ", export.Text},
		{"html", export.HTML},
		{"HTM", export.HTML},
	} {
		got, err := export.ParseFormat(tc.in)
		require.NoError(t, err, tc.in)
		require.Equal(t, tc.want, got, tc.in)
	}
	for _, bad := range []string{"", "pdf", "docx"} {
		_, err := export.ParseFormat(bad)
		require.Error(t, err)
	}
}

func TestMarkdown(t *testing.T) {
	out, err := export.String(fixture(), testContext(), testOptions(export.Markdown))
	require.NoError(t, err)

	for _, want := range []string{
		"# Review &amp; merge &lt;now&gt;",
		"> **You**",
		"Please review <script>alert(1)</script> & tell me",
		"## Findings",
		"**bold** item",
		"<details>",
		"<summary>Thinking (2s)</summary>",
		"> *compare the two approaches*",
		"**bash** go test ./... — exit 1 — **failed**",
		"```bash",
		"FAIL",
		"**edit** main.go",
		"```diff",
		"+new",
		"**read** README.md",
		"```text",
		"> lead: please check the diff",
		"**Error:** connection reset by peer",
		"*turn 2*",
		"`/tmp/project`",
	} {
		require.Contains(t, out, want)
	}
	require.True(t, strings.HasSuffix(out, "\n"), "Markdown ends with a newline")
	require.NotContains(t, out, "\x1b")
	require.Equal(t, out, xansi.Strip(out))
}

func TestMarkdownEscapesFencesInToolOutput(t *testing.T) {
	blocks := []transcript.Block{
		&transcript.Tool{Name: "read", Output: "```\ncode\n```"},
	}
	out, err := export.String(blocks, testContext(), testOptions(export.Markdown))
	require.NoError(t, err)
	require.Contains(t, out, "````text")
	require.Contains(t, out, "````text")
	require.Contains(t, out, "````\n")
	require.NotContains(t, out, "```\n````text", "the opening fence must be longer than the content fence")
}

func TestText(t *testing.T) {
	out, err := export.String(fixture(), testContext(), testOptions(export.Text))
	require.NoError(t, err)

	for _, want := range []string{
		"Review & merge <now>",
		"Please review <script>alert(1)</script> & tell me",
		"Findings",
		"compare the two approaches",
		"FAIL",
		"line two",
		"-old",
		"+new",
		"please check the diff",
		"connection reset by peer",
		"turn 2",
		"cwd: /tmp/project",
		// Source-level shape: raw Markdown, role/thinking labels and one plain
		// header for each tool (no viewport bar, preview or expand hint).
		"## Findings",
		"You\nPlease review",
		"Thinking (2s)",
		"bash  go test ./... — exit 1 — failed",
	} {
		require.Contains(t, out, want)
	}
	require.Contains(t, out, "\n\n", "sections are separated by blank lines")
	require.True(t, strings.HasSuffix(out, "\n"))
	require.NotContains(t, out, "\x1b")
	require.Equal(t, out, xansi.Strip(out), "plain text contains no ANSI escapes")
	require.NotContains(t, out, "▍", "no user bar glyph")
	require.NotContains(t, out, "ctrl+x")
	require.NotContains(t, out, "click to expand")
}

func TestTextIncludesCompleteToolOutput(t *testing.T) {
	var lines []string
	for i := 0; i < 80; i++ {
		lines = append(lines, fmt.Sprintf("output line %02d", i))
	}
	blocks := []transcript.Block{
		&transcript.Tool{Name: "bash", Output: strings.Join(lines, "\n")},
	}
	out, err := export.String(blocks, testContext(), testOptions(export.Text))
	require.NoError(t, err)
	for _, line := range lines {
		require.Equal(t, 1, strings.Count(out, line), "line %q must appear exactly once", line)
	}
	require.Contains(t, out, "output line 79", "text export is not truncated at the viewport preview size")
	require.NotContains(t, out, "ctrl+x")
	require.NotContains(t, out, "click to expand")
}

func TestIncludeFlags(t *testing.T) {
	ctx := testContext()
	ctx.Thinking = true
	ctx.Tools = true
	for _, format := range []export.Format{export.Markdown, export.Text, export.HTML} {
		opts := testOptions(format)
		opts.IncludeThinking = false
		opts.IncludeTools = false
		out, err := export.String(fixture(), ctx, opts)
		require.NoError(t, err)
		require.NotContains(t, out, "compare the two approaches", format.String())
		require.NotContains(t, out, "FAIL", format.String())
		require.NotContains(t, out, "main.go", format.String())
		require.NotContains(t, out, "<details>", format.String())
	}
}

func TestHTML(t *testing.T) {
	out, err := export.String(fixture(), testContext(), testOptions(export.HTML))
	require.NoError(t, err)

	for _, want := range []string{
		"<!DOCTYPE html>",
		"<html lang=\"en\">",
		"</html>\n",
		"<meta charset=\"utf-8\">",
		"<style>",
		"color-scheme:dark",
		"<title>Review &amp; merge &lt;now&gt;</title>",
		"cwd: <code>/tmp/project</code>",
		"Exported 2024-01-02 03:04:05 UTC",
		`class="block user"`,
		`class="block assistant"`,
		`class="block tool`,
		`class="block error"`,
		`class="block thinking"`,
		`<details class="block thinking">`,
		`<span class="status failed">failed</span>`,
		`<pre class="diff">`,
		`<span class="meta">--- a/main.go</span>`,
		`<span class="hunk">@@ -1,2 +1,2 @@</span>`,
		`<span class="del">-old</span>`,
		`<span class="add">+new</span>`,
		"Please review &lt;script&gt;alert(1)&lt;/script&gt; &amp; tell me",
		"<strong>lead</strong>",
		"connection reset by peer",
	} {
		require.Contains(t, out, want)
	}
	require.NotContains(t, out, "<script")
	require.NotContains(t, out, "http://")
	require.NotContains(t, out, "https://")
	require.NotContains(t, out, "\x1b")
	require.Equal(t, out, xansi.Strip(out))
}

func TestHTMLLightAndDark(t *testing.T) {
	dark, err := export.String(nil, testContext(), testOptions(export.HTML))
	require.NoError(t, err)
	opts := testOptions(export.HTML)
	opts.Theme = theme.New(false)
	light, err := export.String(nil, testContext(), opts)
	require.NoError(t, err)

	require.Contains(t, dark, "color-scheme:dark")
	require.Contains(t, light, "color-scheme:light")
	require.NotEqual(t, dark, light)
}

func TestEmptyTranscriptAndNilBlocks(t *testing.T) {
	blocks := []transcript.Block{nil, (*transcript.User)(nil), (*transcript.Prose)(nil)}
	for _, format := range []export.Format{export.Markdown, export.Text, export.HTML} {
		opts := testOptions(format)
		opts.Title = ""
		out, err := export.String(blocks, transcript.Context{}, opts)
		require.NoError(t, err, format.String())
		require.NotEmpty(t, out, format.String())
		require.True(t, strings.HasSuffix(out, "\n"), format.String())
	}
	md, _ := export.String(nil, transcript.Context{}, export.Options{})
	require.Contains(t, md, "# Transcript")
	require.Contains(t, md, "\n", "empty Markdown still has a title and newline")
	page, _ := export.String(nil, transcript.Context{}, export.Options{Format: export.HTML})
	require.Contains(t, page, "<!DOCTYPE html>")
	require.Contains(t, page, "<main>")
}

type customBlock struct{}

func (*customBlock) Render(transcript.Context) []string {
	return []string{"\x1b[32mcustom fallback\x1b[0m"}
}
func (*customBlock) Version() uint64 { return 1 }
func (*customBlock) Animated() bool  { return false }
func (*customBlock) Compact() bool   { return false }

type brokenBlock struct{}

func (*brokenBlock) Render(transcript.Context) []string { panic("boom") }
func (*brokenBlock) Version() uint64                    { return 1 }
func (*brokenBlock) Animated() bool                     { return false }
func (*brokenBlock) Compact() bool                      { return false }

func TestUnknownBlockFallsBackToRenderedText(t *testing.T) {
	blocks := []transcript.Block{&customBlock{}}
	for _, format := range []export.Format{export.Markdown, export.Text, export.HTML} {
		out, err := export.String(blocks, testContext(), testOptions(format))
		require.NoError(t, err, format.String())
		require.Contains(t, out, "custom fallback", format.String())
		require.NotContains(t, out, "\x1b", format.String())
	}
}

func TestBrokenBlockDoesNotPanic(t *testing.T) {
	blocks := []transcript.Block{&brokenBlock{}, &transcript.User{Text: "still here"}}
	for _, format := range []export.Format{export.Markdown, export.Text, export.HTML} {
		require.NotPanics(t, func() {
			out, err := export.String(blocks, testContext(), testOptions(format))
			require.NoError(t, err)
			require.Contains(t, out, "still here")
		}, format.String())
	}
}

func TestControlSequencesAreRemoved(t *testing.T) {
	blocks := []transcript.Block{
		&transcript.Tool{
			Name: "bash",
			Output: "\x1b[31mred\x1b[0m\n" +
				"\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\\n" +
				"bell\x07 and \x00nul",
		},
	}
	for _, format := range []export.Format{export.Markdown, export.Text, export.HTML} {
		out, err := export.String(blocks, testContext(), testOptions(format))
		require.NoError(t, err, format.String())
		require.Contains(t, out, "red", format.String())
		require.Contains(t, out, "link", format.String())
		require.NotContains(t, out, "\x1b", format.String())
		require.NotContains(t, out, "\x07", format.String())
		require.NotContains(t, out, "\x00", format.String())
		require.NotContains(t, out, "]8;;", format.String())
	}
}

func TestLongLinesAndUnicode(t *testing.T) {
	long := strings.Repeat("lorem ipsum ", 2000) + "日本語"
	blocks := []transcript.Block{
		&transcript.User{Text: long},
		&transcript.Prose{Text: long},
		&transcript.Tool{Name: "read", Output: long},
	}
	for _, format := range []export.Format{export.Markdown, export.Text, export.HTML} {
		require.NotPanics(t, func() {
			out, err := export.String(blocks, testContext(), testOptions(format))
			require.NoError(t, err)
			require.Contains(t, out, "日本語")
		}, format.String())
	}
}

func TestFilename(t *testing.T) {
	at := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	require.Equal(t, "hello-world-2024-20240102-030405.md", export.Filename("Hello, World! / 2024", export.Markdown, at))
	require.Equal(t, "transcript-20240102-030405.txt", export.Filename("", export.Text, at))
	require.Equal(t, "transcript-20240102-030405.html", export.Filename("!!!", export.HTML, at))
	require.Equal(t, "x-20240102-030405.txt", export.Filename("x", export.Format(42), at))
	require.Equal(t, "etc-passwd-20240102-030405.md", export.Filename("../../etc/passwd", export.Markdown, at))
	require.Equal(t, "a-b-20240102-030405.md", export.Filename("a...b", export.Markdown, at))
	require.NotContains(t, export.Filename("a/b\\c", export.Markdown, at), "/")
	require.NotContains(t, export.Filename("a/b\\c", export.Markdown, at), "\\")

	long := export.Filename(strings.Repeat("a", 100), export.Markdown, at)
	require.True(t, strings.HasPrefix(long, strings.Repeat("a", 48)+"-"), long)
	require.LessOrEqual(t, len(long), 48+1+len("20240102-030405")+len(".md"))
}

type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestWriteAndErrors(t *testing.T) {
	var b strings.Builder
	opts := testOptions(export.HTML)
	require.NoError(t, export.Write(&b, fixture(), testContext(), opts))
	want, err := export.String(fixture(), testContext(), opts)
	require.NoError(t, err)
	require.Equal(t, want, b.String())

	var out strings.Builder
	require.NoError(t, export.Export(&out, export.Text, fixture(), testContext(), export.Options{}))
	require.Contains(t, out.String(), "connection reset by peer")

	require.Error(t, export.Write(nil, fixture(), testContext(), opts))
	require.Error(t, export.Write(errWriter{}, fixture(), testContext(), opts))
	_, err = export.String(nil, testContext(), export.Options{Format: export.Format(42)})
	require.Error(t, err)
}

func TestZeroFormatIsMarkdown(t *testing.T) {
	out, err := export.String(fixture(), testContext(), export.Options{Title: "T"})
	require.NoError(t, err)
	require.Contains(t, out, "# T")
}
