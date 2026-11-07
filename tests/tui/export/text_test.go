package export_test

import (
	"fmt"
	"strings"
	"testing"

	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/export"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

// TestTextHasNoViewportAffordances pins the plain-text contract: no user bar,
// no tool preview, no expand hint and no ANSI styling.
func TestTextHasNoViewportAffordances(t *testing.T) {
	out, err := export.String(fixture(), testContext(), testOptions(export.Text))
	require.NoError(t, err)

	for _, banned := range []string{
		"ctrl+x", "click to expand", "more lines",
		"▍", "▸", "▾", "⠋", "✓", "✗", "◆", "○",
		"\x1b", "\t",
	} {
		require.NotContains(t, out, banned)
	}
}

// TestTextToolOutputAppearsExactlyOnce guards the duplication bug: the old
// exporter rendered a preview (with hint) and then appended the whole output.
func TestTextToolOutputAppearsExactlyOnce(t *testing.T) {
	var lines []string
	for i := 1; i <= 30; i++ {
		lines = append(lines, fmt.Sprintf("unique-output-line-%02d", i))
	}
	blocks := []transcript.Block{
		&transcript.Tool{
			Name: "bash", Label: "make", Summary: "exit 2", Failed: true,
			Output: strings.Join(lines, "\n"),
		},
	}
	out, err := export.String(blocks, testContext(), testOptions(export.Text))
	require.NoError(t, err)
	for _, line := range lines {
		require.Equal(t, 1, strings.Count(out, line), "line %q must appear once", line)
	}
	require.Contains(t, out, "bash  make — exit 2 — failed")
	// A long tool is the case where the viewport adds a preview + hint. Neither
	// may leak into the export.
	for _, banned := range []string{"ctrl+x", "click to expand", "more lines", "…"} {
		require.NotContains(t, out, banned)
	}
}

// TestTextShape documents the human-readable layout: role labels, raw
// Markdown, a thinking label, tool headers and plain notices/errors.
func TestTextShape(t *testing.T) {
	blocks := []transcript.Block{
		&transcript.User{Text: "hello\nworld"}, &transcript.Prose{Text: "## Heading\n\nA **bold** claim."},
		&transcript.Thinking{Text: "reasoning here"},
		&transcript.Tool{Name: "read", Label: "a.txt", Summary: "3 lines", Output: "one\ntwo\nthree"},
		&transcript.Notice{Sender: "lead", Text: "ping"},
		&transcript.Failure{Text: "boom"},
		&transcript.Marker{Text: "turn 2"},
	}
	out, err := export.String(blocks, testContext(), testOptions(export.Text))
	require.NoError(t, err)
	want := "You\n" +
		"hello\nworld\n\n" +
		"## Heading\n\nA **bold** claim.\n\n" +
		"Thinking\nreasoning here\n\n" +
		"read  a.txt — 3 lines\none\ntwo\nthree\n\n" +
		"lead: ping\n\n" +
		"Error: boom\n\n" +
		"turn 2\n"
	require.True(t, strings.HasSuffix(out, want), "got:\n%s", out)
	opts := testOptions(export.Text)
	opts.Title = "Transcript"
	head, err := export.String(nil, testContext(), opts)
	require.NoError(t, err)
	require.Contains(t, head, "Transcript\n==========")
}

func TestTextCleansNoticeFailureAndMarker(t *testing.T) {
	blocks := []transcript.Block{
		&transcript.Notice{Sender: "a\x1b[31mb", Text: "x\x1b]8;;https://example.com\x1b\\y\x1b]8;;\x1b\\"},
		&transcript.Failure{Text: "\x1b[31mboom\x1b[0m"},
		&transcript.Marker{Text: "\x1b[2mturn\x1b[0m"},
	}
	out, err := export.String(blocks, testContext(), testOptions(export.Text))
	require.NoError(t, err)
	require.Contains(t, out, "ab: xy")
	require.Contains(t, out, "Error: boom")
	require.Contains(t, out, "turn")
	require.NotContains(t, out, "\x1b")
	require.NotContains(t, out, "]8;;")
}

func TestTextAttachmentsAreNamedNotDumped(t *testing.T) {
	blocks := []transcript.Block{
		&transcript.User{
			Text: "look",
			Attachments: []transcript.Attachment{
				{Name: "shot.png", IsImage: true, URL: "data:image/png;base64,AAAA"},
				{Name: "notes.txt", IsImage: false, URL: "https://example.com/private"},
			},
		},
	}
	out, err := export.String(blocks, testContext(), testOptions(export.Text))
	require.NoError(t, err)
	require.Contains(t, out, "[image: shot.png]")
	require.Contains(t, out, "[attachment: notes.txt]")
	require.NotContains(t, out, "base64")
	require.NotContains(t, out, "https://")
}

func TestTextIncludeFlagsOmitBlocks(t *testing.T) {
	opts := testOptions(export.Text)
	opts.IncludeThinking = false
	opts.IncludeTools = false
	out, err := export.String(fixture(), testContext(), opts)
	require.NoError(t, err)
	require.NotContains(t, out, "Thinking")
	require.NotContains(t, out, "compare the two approaches")
	require.NotContains(t, out, "bash")
	require.NotContains(t, out, "FAIL")
	require.NotContains(t, out, "read  README.md")
	// Other blocks stay.
	require.Contains(t, out, "Please review")
	require.Contains(t, out, "connection reset by peer")
}

// TestTextWrapsToWidth verifies every content line fits the requested width,
// including wide CJK text.
func TestTextWrapsToWidth(t *testing.T) {
	blocks := []transcript.Block{
		&transcript.User{Text: strings.Repeat("user words ", 40)},
		&transcript.Prose{Text: strings.Repeat("prose words ", 40) + "\n- " + strings.Repeat("list item ", 30)},
		&transcript.Thinking{Text: strings.Repeat("thought ", 60)},
		&transcript.Tool{Name: "bash", Output: strings.Repeat("tool output ", 40) + "\n" + strings.Repeat("日本語", 40)},
		&transcript.Notice{Sender: "lead", Text: strings.Repeat("notice words ", 30)},
		&transcript.Failure{Text: strings.Repeat("failure words ", 30)},
	}
	opts := testOptions(export.Text)
	opts.Width = 40
	out, err := export.String(blocks, testContext(), opts)
	require.NoError(t, err)
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		require.LessOrEqual(t, xansi.StringWidth(line), 40, "line %q is too wide", line)
	}
	require.Contains(t, out, "日本語")
}

// TestTextPreservesToolOutputVerbatim checks diff signs and indentation: hard
// wrapping may split a line but must not reorder or drop characters.
func TestTextPreservesToolOutputVerbatim(t *testing.T) {
	output := "--- a/main.go\n+++ b/main.go\n@@ -1,2 +1,2 @@\n-old\n+new\n context\n\tindented"
	want := strings.ReplaceAll(output, "\t", "    ")
	blocks := []transcript.Block{&transcript.Tool{Name: "edit", Label: "main.go", Output: output}}
	opts := testOptions(export.Text)
	opts.Width = 200
	out, err := export.String(blocks, testContext(), opts)
	require.NoError(t, err)
	require.Contains(t, out, want)
}

// TestText2000Bounded is the regression guard for the audit: a 2000-block
// export must stay small and contain no interactive hints. Timing lives in
// BenchmarkText2000, which makes the goal measurable without a flaky test.
func TestText2000Bounded(t *testing.T) {
	blocks := benchBlocks()
	out, err := export.String(blocks, testContext(), benchOptions(export.Text))
	require.NoError(t, err)
	require.Less(t, len(out), 5<<20, "2000-block text export must stay under 5MB")
	require.NotContains(t, out, "ctrl+x")
	require.NotContains(t, out, "click to expand")
	require.NotContains(t, out, "\x1b")
	// Every fixture tool body appears once per tool call.
	require.Equal(t, 400, strings.Count(out, "export_test.go:42"))
	require.Equal(t, 400, strings.Count(out, "export_test.go:43"))
}

func TestText2000ProseBounded(t *testing.T) {
	out, err := export.String(proseBlocks(2000), testContext(), benchOptions(export.Text))
	require.NoError(t, err)
	require.Less(t, len(out), 5<<20)
	require.NotContains(t, out, "\x1b")
}
