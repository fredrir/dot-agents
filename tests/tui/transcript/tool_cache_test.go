package transcript_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/diff"
	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

// These tests pin the tool body cache: a collapsed tool may only build its
// preview (never the whole output), repeated frames and resizes must reuse the
// cache, and every key change must invalidate it.

func cacheRows(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "row-%04d output line\n", i)
	}
	return b.String()
}

func cacheDiff(hunks int) string {
	var b strings.Builder
	b.WriteString("edited internal/tui/transcript/big.go\n\n")
	b.WriteString("--- a/internal/tui/transcript/big.go\n")
	b.WriteString("+++ b/internal/tui/transcript/big.go\n")
	for i := 0; i < hunks; i++ {
		fmt.Fprintf(&b, "@@ -%d,2 +%d,2 @@\n", i*3+1, i*3+1)
		fmt.Fprintf(&b, " context line %03d\n", i)
		fmt.Fprintf(&b, "-old value %03d\n", i)
		fmt.Fprintf(&b, "+new value %03d\n", i)
	}
	return b.String()
}

func TestToolCacheCollapsedBuildsOnlyPreview(t *testing.T) {
	c := toolContext(100)
	output := cacheRows(10_000)
	tool := &transcript.Tool{Name: "bash", Label: "bench", Output: output, Summary: "exit 0"}

	lines := toolPlain(tool, c)
	require.Len(t, lines, 1+8+1)
	require.Contains(t, strings.Join(lines, "\n"), "row-0000")
	require.NotContains(t, strings.Join(lines, "\n"), "row-0100")
	require.Contains(t, lines[len(lines)-1], "… 9992 more lines")

	info := tool.CacheInfo()
	require.Equal(t, 1, info.Misses)
	require.Equal(t, 0, info.Hits)
	require.True(t, info.Cached)
	require.Equal(t, 8, info.Lines, "a collapsed tool caches only the preview")
	require.Less(t, info.Bytes, len(output)/10, "cached body is the preview, not the output")

	for i := 0; i < 4; i++ {
		tool.Render(c)
	}
	info = tool.CacheInfo()
	require.Equal(t, 4, info.Hits)
	require.Equal(t, 1, info.Misses, "repeat frames reuse the preview")
}

func TestToolCacheRunningFramesHitCache(t *testing.T) {
	c := toolContext(100)
	c.Frame = 1
	tool := &transcript.Tool{
		Name: "bash", Label: "bench", Running: true, Started: c.Now.Add(-3 * time.Second),
		Output: cacheRows(10_000),
	}
	tool.Render(c)
	require.Equal(t, 1, tool.CacheInfo().Misses)

	for frame := 1; frame <= 10; frame++ {
		c.Frame = frame
		c.Now = c.Now.Add(80 * time.Millisecond)
		lines := tool.Render(c)
		require.Contains(t, lines[0], transcript.Spinner(frame))
		require.Contains(t, lines[0], "3s")
	}
	info := tool.CacheInfo()
	require.Equal(t, 10, info.Hits)
	require.Equal(t, 1, info.Misses, "an animated tool must not rebuild its body every frame")
}

func TestToolCacheExpandedAndKeyInvalidation(t *testing.T) {
	c := toolContext(100)
	open := true
	tool := &transcript.Tool{Name: "read", Label: "rows", Output: cacheRows(2000), Open: &open}

	lines := tool.Render(c)
	require.Len(t, lines, 2001)
	info := tool.CacheInfo()
	require.Equal(t, 1, info.Misses)
	require.Equal(t, 2000, info.Lines, "an expanded body is cached whole")

	tool.Render(c)
	require.Equal(t, 1, tool.CacheInfo().Hits)

	// A width change invalidates; the body is rebuilt once for the new width.
	c.Width = 60
	lines = tool.Render(c)
	require.Len(t, lines, 2001)
	info = tool.CacheInfo()
	require.Equal(t, 2, info.Misses)
	tool.Render(c)
	require.Equal(t, 2, tool.CacheInfo().Hits)

	// A theme change invalidates too, even at the same width and version.
	c.Theme = theme.New(false)
	tool.Render(c)
	require.Equal(t, 3, tool.CacheInfo().Misses)

	// Collapsing switches to the preview body.
	tool.Toggle(c)
	tool.Render(c)
	info = tool.CacheInfo()
	require.Equal(t, 4, info.Misses)
	require.Equal(t, 8, info.Lines)
}

func TestToolCacheFinishInvalidates(t *testing.T) {
	c := toolContext(100)
	tool := &transcript.Tool{Name: "bash", Label: "job", Running: true, Started: c.Now}
	lines := tool.Render(c)
	require.Len(t, lines, 1)
	require.True(t, tool.CacheInfo().Cached)

	tool.Finish(cacheRows(500), "done", false)
	lines = toolPlain(tool, c)
	require.Len(t, lines, 1+8+1)
	require.Contains(t, strings.Join(lines, "\n"), "row-0000")
	require.Contains(t, lines[0], "✓ done")
	require.Equal(t, 2, tool.CacheInfo().Misses, "Finish bumps the version and drops the cache")

	tool.Render(c)
	require.Equal(t, 1, tool.CacheInfo().Hits)
}

func TestToolCacheDetectsDirectOutputWrite(t *testing.T) {
	c := toolContext(100)
	tool := &transcript.Tool{Name: "bash", Output: "old output", Summary: "exit 0"}
	require.Contains(t, toolJoined(tool, c), "old output")

	// The app and benchmarks occasionally replace Output directly (without
	// Finish). The cheap output-length identity must not serve stale lines.
	tool.Output = "new output with a different length"
	joined := toolJoined(tool, c)
	require.Contains(t, joined, "new output")
	require.NotContains(t, joined, "old output")
}

func TestToolCachePreviewLinesShareBody(t *testing.T) {
	c := toolContext(80)
	tool := &transcript.Tool{Name: "bash", Output: cacheRows(100), Summary: "exit 0"}
	lines := tool.Render(c)
	require.Equal(t, 1, tool.CacheInfo().Misses)

	preview := tool.PreviewLines(80, c)
	require.Equal(t, lines[1:9], preview, "PreviewLines serves the cached collapsed body")
	require.Equal(t, 1, tool.CacheInfo().Misses)
	require.Equal(t, 1, tool.CacheInfo().Hits)

	// Opening renders the full body; PreviewLines goes back to the preview.
	open := true
	tool.Open = &open
	tool.Render(c)
	require.Equal(t, 2, tool.CacheInfo().Misses)
	require.Len(t, tool.PreviewLines(80, c), 8)
	require.Equal(t, 3, tool.CacheInfo().Misses)
}

func TestToolCollapsedNarrowAndCompactWidths(t *testing.T) {
	for _, compact := range []bool{false, true} {
		c := toolContext(24)
		c.Compact = compact
		tool := &transcript.Tool{Name: "bash", Label: strings.Repeat("label", 8), Output: cacheRows(500), Summary: "exit 0"}
		want := 1 + 8 + 1
		if compact {
			want = 1 + 4 + 1
		}
		lines := tool.Render(c)
		require.Len(t, lines, want)
		for i, line := range lines {
			require.LessOrEqual(t, ansi.StringWidth(line), 24, "compact=%v line %d %q", compact, i, ansi.Strip(line))
		}

		// A resize away and back produces the same narrow render.
		wide := c
		wide.Width = 120
		wide.Compact = compact
		tool.Render(wide)
		require.Equal(t, lines, tool.Render(c))
	}
}

func TestToolWidthGuardForTinyWidths(t *testing.T) {
	output := cacheRows(100)
	for _, width := range []int{1, 2, 3} {
		c := toolContext(width)
		for _, open := range []bool{false, true} {
			tool := &transcript.Tool{Name: "bash", Label: "job", Output: output, Summary: "exit 0"}
			if open {
				value := true
				tool.Open = &value
			}
			for i, line := range tool.Render(c) {
				require.LessOrEqual(t, ansi.StringWidth(line), width,
					"width %d open %v line %d %q", width, open, i, ansi.Strip(line))
			}
		}
	}
}

func TestToolCacheOversizedBodyIsNotRetained(t *testing.T) {
	c := toolContext(40)
	output := strings.Repeat(strings.Repeat("x", 120)+"\n", 9000)
	open := true
	tool := &transcript.Tool{Name: "bash", Output: output, Open: &open}
	lines := tool.Render(c)
	require.Greater(t, len(lines), 9000)
	info := tool.CacheInfo()
	require.False(t, info.Cached, "a body above the cache budget is not pinned")
	require.Zero(t, info.Lines)

	tool.Render(c)
	require.Equal(t, 2, tool.CacheInfo().Misses, "an uncached body renders again")
}

func TestDiffCollapsedPreviewMatchesExpanded(t *testing.T) {
	c := toolContext(100)
	tool := &transcript.Tool{Name: "edit", Label: "big.go", Output: cacheDiff(50), Summary: "50 replacements"}

	collapsed := toolPlain(tool, c)
	require.Len(t, collapsed, 1+8+1)
	require.Contains(t, collapsed[0], "✓ +50 −50", "collapsed header keeps the full diff stats")
	require.Contains(t, collapsed[len(collapsed)-1], "… 192 more lines")
	require.Contains(t, strings.Join(collapsed, "\n"), "new value 000")
	require.NotContains(t, strings.Join(collapsed, "\n"), "new value 020")

	info := tool.CacheInfo()
	require.Equal(t, 8, info.Lines, "only the preview slice is rendered")

	open := true
	tool.Open = &open
	expanded := toolPlain(tool, c)
	require.Contains(t, expanded[0], "✓ +50 −50")
	require.Equal(t, collapsed[0], expanded[0], "header is identical collapsed and expanded")
	// The line-number gutter width is derived from the whole file, so a
	// collapsed prefix may pad its gutter narrower than the expanded body
	// (whitespace only, the numbers and content are identical). Compare the
	// previewed content with runs of spaces normalized.
	normalize := func(line string) string {
		return strings.Join(strings.Fields(ansi.Strip(line)), " ")
	}
	for i := range collapsed[:len(collapsed)-1] {
		require.Equal(t, normalize(expanded[i]), normalize(collapsed[i]),
			"collapsed preview line %d matches the expanded body prefix", i)
	}
	require.Equal(t, len(expanded)-1-8, 192, "fixture sanity: hidden count is the body minus the preview")

	full := diff.ParseWithPath(tool.Output, tool.Label)
	require.Equal(t, 50, full.Added)
	require.Equal(t, 50, full.Removed)
}

func TestEditFallsBackToPlainWhenNotADiff(t *testing.T) {
	c := toolContext(80)
	for _, output := range []string{"edited \njust text", "edited weird\njust text"} {
		tool := &transcript.Tool{Name: "edit", Label: "a.go", Output: output}
		joined := toolJoined(tool, c)
		require.Contains(t, joined, "just text", "output %q renders as plain text", output)
		require.NotContains(t, joined, "more lines")
	}
}

func TestDiffCollapsedWorksWithoutLabel(t *testing.T) {
	c := toolContext(100)
	tool := &transcript.Tool{Name: "edit", Output: editDiffOutput}
	lines := toolPlain(tool, c)
	require.Contains(t, lines[0], "main.go", "collapsed prefix parse recovers the diff path")
	require.Contains(t, lines[0], "✓ +1 −1")
}

func TestCollapsedBodyUsesOnlyPreviewWork(t *testing.T) {
	c := toolContext(100)
	output := cacheRows(5000)
	collapsedAllocs := testing.AllocsPerRun(3, func() {
		tool := &transcript.Tool{Name: "bash", Output: output, Summary: "exit 0"}
		tool.Render(c)
	})
	expandedAllocs := testing.AllocsPerRun(3, func() {
		open := true
		tool := &transcript.Tool{Name: "bash", Output: output, Summary: "exit 0", Open: &open}
		tool.Render(c)
	})
	require.Less(t, collapsedAllocs, expandedAllocs/10,
		"collapsed render must not build all body lines: %v allocs vs %v", collapsedAllocs, expandedAllocs)

	diffOutput := cacheDiff(2000)
	diffCollapsed := testing.AllocsPerRun(2, func() {
		tool := &transcript.Tool{Name: "edit", Label: "big.go", Output: diffOutput}
		tool.Render(c)
	})
	diffExpanded := testing.AllocsPerRun(2, func() {
		open := true
		tool := &transcript.Tool{Name: "edit", Label: "big.go", Output: diffOutput, Open: &open}
		tool.Render(c)
	})
	require.Less(t, diffCollapsed, diffExpanded/10,
		"collapsed diff must not parse and render the whole diff: %v allocs vs %v", diffCollapsed, diffExpanded)
}

func TestZeroContextBlocksRender(t *testing.T) {
	blocks := []transcript.Block{
		&transcript.User{Text: "hello"},
		&transcript.User{Text: "attachment only", Attachments: []transcript.Attachment{{Name: "notes.txt"}}},
		&transcript.Prose{Text: "# title\n\nsome **bold** prose"},
		&transcript.Prose{Text: "streaming prose", Streaming: true},
		&transcript.Thinking{Text: "thinking it over"},
		&transcript.Notice{Sender: "shell", Text: "note"},
		&transcript.Notice{Quiet: true, Text: "quiet note"},
		&transcript.Failure{Text: "boom"},
		&transcript.Marker{Text: "interrupted"},
		&transcript.Tool{Name: "bash", Output: "line one\nline two", Summary: "exit 0"},
		&transcript.Tool{Name: "bash"},
		&transcript.Tool{Name: "edit", Label: "main.go", Output: editDiffOutput, Summary: "1 replacement"},
	}
	for _, block := range blocks {
		t.Run(fmt.Sprintf("%T", block), func(t *testing.T) {
			lines := block.Render(transcript.Context{Width: 40})
			require.NotEmpty(t, lines)
			for i, line := range lines {
				require.LessOrEqual(t, ansi.StringWidth(line), 40, "line %d %q", i, ansi.Strip(line))
			}
		})
	}
}

func TestBlocksRenderWithoutMarkdown(t *testing.T) {
	c := transcript.Context{Width: 40, Theme: theme.New(true)}
	require.NotEmpty(t, (&transcript.Prose{Text: "some prose"}).Render(c))
	require.NotEmpty(t, (&transcript.Notice{Text: "note"}).Render(c))
	require.NotEmpty(t, (&transcript.Tool{Name: "bash", Output: "output"}).Render(c))
}
