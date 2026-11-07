package transcript_test

import (
	"fmt"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
	"github.com/fredrir/dot-agents/internal/tui/ui"
)

// This file holds the viewport's cache and steady-state draw benchmarks, plus
// the cache-policy tests that pin their behavior. Keeping them together makes it
// hard to lose the allocation and eviction guarantees while changing the cache.

func vbContext(width int) transcript.Context {
	t := theme.New(true)
	return transcript.Context{
		Width: width, Theme: t, Markdown: markdown.New(t),
		Now: time.Unix(1_700_000_000, 0),
	}
}

// vbFake is a block with no rendering logic, so cache tests and benchmarks can
// count renders and control line count without paying for markdown or styling.
type vbFake struct {
	lines    []string
	version  uint64
	compact  bool
	animated bool
	renders  int
}

func (b *vbFake) Render(transcript.Context) []string { b.renders++; return b.lines }
func (b *vbFake) Version() uint64                    { return b.version }
func (b *vbFake) Animated() bool                     { return b.animated }
func (b *vbFake) Compact() bool                      { return b.compact }

func vbFakes(n int) []transcript.Block {
	blocks := make([]transcript.Block, n)
	for i := range blocks {
		blocks[i] = &vbFake{lines: []string{fmt.Sprintf("b%d", i)}, compact: true}
	}
	return blocks
}

func vbRenders(blocks []transcript.Block) int {
	total := 0
	for _, block := range blocks {
		if fake, ok := block.(*vbFake); ok {
			total += fake.renders
		}
	}
	return total
}

func vbUsers(n int) []transcript.Block {
	blocks := make([]transcript.Block, n)
	for i := range blocks {
		blocks[i] = &transcript.User{
			Text: fmt.Sprintf("message %d: please inspect the benchmark fixture and its output", i),
		}
	}
	return blocks
}

func vbDraw(v *transcript.Viewport, scr *lipgloss.Canvas, blocks []transcript.Block, ctx transcript.Context, width, height int) {
	v.Draw(scr, ui.Area(0, 0, width, height), blocks, ctx)
}

var vbSink int

// BenchmarkViewportWarm100x30 measures a steady-state frame of a typical
// 100x30 transcript window over 2000 user blocks. Only the visible tail is
// rendered; every other block stays in the cache.
func BenchmarkViewportWarm100x30(b *testing.B) {
	ctx := vbContext(100)
	blocks := vbUsers(2000)
	v := transcript.NewViewport()
	scr := lipgloss.NewCanvas(100, 30)
	vbDraw(v, scr, blocks, ctx, 100, 30)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		vbDraw(v, scr, blocks, ctx, 100, 30)
		vbSink = v.CacheSize()
	}
}

// BenchmarkViewportWarmFake100x30 draws cached one-line blocks, isolating row
// composition and drawing from block rendering.
func BenchmarkViewportWarmFake100x30(b *testing.B) {
	ctx := vbContext(100)
	blocks := vbFakes(2000)
	v := transcript.NewViewport()
	scr := lipgloss.NewCanvas(100, 30)
	vbDraw(v, scr, blocks, ctx, 100, 30)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		vbDraw(v, scr, blocks, ctx, 100, 30)
		vbSink = v.CacheSize()
	}
}

// BenchmarkViewportResizeWidthHeight alternates widths and heights. Cached
// renders are keyed by width, so after the first cycle every frame is warm and
// a height change never invalidates anything.
func BenchmarkViewportResizeWidthHeight(b *testing.B) {
	ctx := vbContext(100)
	blocks := vbFakes(500)
	v := transcript.NewViewport()
	scr := lipgloss.NewCanvas(160, 60)

	widths := [...]int{80, 100, 120, 140}
	heights := [...]int{24, 32, 40, 52}
	// Warm every width/height combination the loop will ask for.
	for i := range widths {
		c := ctx
		c.Width = widths[i]
		vbDraw(v, scr, blocks, c, widths[i], heights[i])
	}

	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		width, height := widths[i%len(widths)], heights[i%len(heights)]
		c := ctx
		c.Width = width
		vbDraw(v, scr, blocks, c, width, height)
		vbSink = v.CacheSize()
		i++
	}
}

// BenchmarkViewportResizeHeightOnly changes only the window height. It must not
// re-render or drop cached blocks.
func BenchmarkViewportResizeHeightOnly(b *testing.B) {
	ctx := vbContext(100)
	blocks := vbFakes(500)
	v := transcript.NewViewport()
	scr := lipgloss.NewCanvas(100, 60)
	vbDraw(v, scr, blocks, ctx, 100, 52)

	heights := [...]int{24, 32, 40, 52}
	b.ReportAllocs()
	b.ResetTimer()
	i, misses := 0, 0
	for b.Loop() {
		before := v.Stats().Misses
		vbDraw(v, scr, blocks, ctx, 100, heights[i%len(heights)])
		misses += v.Stats().Misses - before
		i++
	}
	b.ReportMetric(float64(misses)/float64(b.N), "misses/op")
}

// BenchmarkViewportAppendStream appends one block per iteration to a 2000-block
// session and redraws in follow mode. This is the normal streaming path: one new
// render, a cache hit for everything already visible, and bounded eviction.
func BenchmarkViewportAppendStream(b *testing.B) {
	ctx := vbContext(100)
	blocks := vbFakes(2000)
	v := transcript.NewViewport()
	scr := lipgloss.NewCanvas(100, 30)
	vbDraw(v, scr, blocks, ctx, 100, 30)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		blocks = append(blocks, &vbFake{lines: []string{"one more streamed line"}, compact: true})
		vbDraw(v, scr, blocks, ctx, 100, 30)
		vbSink = v.CacheSize()
	}
}

// BenchmarkViewportAppend1000 appends 1000 blocks sequentially to a long
// session. ns/append is the per-append cost; allocs/op covers all 1000 appends.
func BenchmarkViewportAppend1000(b *testing.B) {
	ctx := vbContext(100)
	scr := lipgloss.NewCanvas(100, 30)

	b.ReportAllocs()
	b.ResetTimer()
	var total time.Duration
	for b.Loop() {
		blocks := vbFakes(1000)
		v := transcript.NewViewport()
		vbDraw(v, scr, blocks, ctx, 100, 30)

		start := time.Now()
		for i := 0; i < 1000; i++ {
			blocks = append(blocks, &vbFake{lines: []string{"streamed"}, compact: true})
			vbDraw(v, scr, blocks, ctx, 100, 30)
		}
		total += time.Since(start)
		vbSink = v.CacheSize()
	}
	b.ReportMetric(float64(total.Nanoseconds())/float64(b.N*1000), "ns/append")
}

// BenchmarkViewportHighlightActive installs a highlighter that usually finds no
// match, the common case while transcript search is open. Highlighting is
// applied per draw and must not invalidate the raw line cache.
func BenchmarkViewportHighlightActive(b *testing.B) {
	ctx := vbContext(100)
	blocks := vbUsers(2000)
	ctx.Highlight = func(_ transcript.Block, _ int, text string) string { return text }
	v := transcript.NewViewport()
	scr := lipgloss.NewCanvas(100, 30)
	vbDraw(v, scr, blocks, ctx, 100, 30)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		vbDraw(v, scr, blocks, ctx, 100, 30)
		vbSink = v.CacheSize()
	}
}

func vpBenchCanvas(width, height int) *lipgloss.Canvas { return lipgloss.NewCanvas(width, height) }

// BenchmarkViewportHighlightToggle alternates between a frame with transcript
// search highlighting and one without. Highlighting is per draw, so toggling it
// must not invalidate the raw render cache.
func BenchmarkViewportHighlightToggle(b *testing.B) {
	ctx := vbContext(100)
	blocks := vbUsers(2000)
	on := ctx
	on.Highlight = func(_ transcript.Block, _ int, text string) string { return text }
	v := transcript.NewViewport()
	scr := lipgloss.NewCanvas(100, 30)
	vbDraw(v, scr, blocks, on, 100, 30)
	vbDraw(v, scr, blocks, ctx, 100, 30)

	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		c := ctx
		if i%2 == 0 {
			c = on
		}
		vbDraw(v, scr, blocks, c, 100, 30)
		vbSink = v.CacheSize()
		i++
	}
}

func TestViewportCacheCountsHitsAndMisses(t *testing.T) {
	ctx := vbContext(40)
	v := transcript.NewViewport()
	blocks := vbFakes(40)
	scr := vpBenchCanvas(40, 10)

	vbDraw(v, scr, blocks, ctx, 40, 10)
	first := v.Stats()
	require.Equal(t, 10, first.Misses, "a screenful is rendered on the first frame")
	require.Zero(t, first.Hits)

	vbDraw(v, scr, blocks, ctx, 40, 10)
	second := v.Stats()
	require.Zero(t, second.Misses-first.Misses, "an unchanged frame renders nothing")
	require.Equal(t, 10, second.Hits-first.Hits, "every visible block is a cache hit")
}

func TestViewportHeightResizeKeepsEveryCachedRender(t *testing.T) {
	ctx := vbContext(40)
	v := transcript.NewViewport()
	blocks := vbFakes(60)
	scr := vpBenchCanvas(40, 14)

	// Start tall so the shorter windows only ask for already-cached blocks.
	vbDraw(v, scr, blocks, ctx, 40, 14)
	tall := v.Stats()
	cached := v.CacheSize()
	require.Equal(t, 14, tall.Misses)

	for _, height := range []int{6, 10, 12, 14, 5} {
		vbDraw(v, scr, blocks, ctx, 40, height)
	}
	after := v.Stats()
	require.Zero(t, after.Misses-tall.Misses, "resizing height must not re-render cached blocks")
	require.Equal(t, cached, v.CacheSize(), "height changes keep cache entries")
	require.LessOrEqual(t, v.CacheSize(), v.CacheLimit())
}

func TestViewportWidthChangeOnlyRendersVisibleBlocks(t *testing.T) {
	ctx := vbContext(40)
	v := transcript.NewViewport()
	blocks := vbFakes(200)
	scr := vpBenchCanvas(40, 10)

	vbDraw(v, scr, blocks, ctx, 40, 10)
	wide := v.Stats()
	require.Equal(t, 10, wide.Misses)
	require.Equal(t, 10, vbRenders(blocks))

	narrow := ctx
	narrow.Width = 20
	vbDraw(v, scr, blocks, narrow, 20, 10)
	changed := v.Stats()
	require.Equal(t, 10, changed.Misses-wide.Misses, "only visible blocks re-render at the new width")
	require.Equal(t, 20, vbRenders(blocks), "history is never rendered")

	// The previous width's renders stayed cached, so switching back is free.
	vbDraw(v, scr, blocks, ctx, 40, 10)
	back := v.Stats()
	require.Zero(t, back.Misses-changed.Misses)
	require.Equal(t, 20, vbRenders(blocks))
}

func TestViewportHeightShrinkPrunesToBound(t *testing.T) {
	ctx := vbContext(40)
	v := transcript.NewViewport()
	blocks := vbFakes(600)
	scr := vpBenchCanvas(40, 40)

	// Fill a tall window's cache well past the short-window limit.
	vbDraw(v, scr, blocks, ctx, 40, 40)
	for i := 0; i < 12; i++ {
		v.Page(-1)
		vbDraw(v, scr, blocks, ctx, 40, 40)
	}
	require.Greater(t, v.CacheSize(), 64)
	before := v.Stats()

	vbDraw(v, scr, blocks, ctx, 40, 5)
	after := v.Stats()
	require.Zero(t, after.Misses-before.Misses, "the visible rows are still cached")
	require.LessOrEqual(t, v.CacheSize(), v.CacheLimit(), "shrinking height trims the cache")
	require.Greater(t, after.Evictions-before.Evictions, 0)
}

func TestViewportCacheBoundedAcrossWidths(t *testing.T) {
	ctx := vbContext(40)
	v := transcript.NewViewport()
	blocks := vbFakes(300)
	scr := vpBenchCanvas(80, 12)

	for i := 0; i < 60; i++ {
		width := 20 + (i%6)*7
		c := ctx
		c.Width = width
		vbDraw(v, scr, blocks, c, width, 12)
		require.LessOrEqual(t, v.CacheSize(), v.CacheLimit(), "width variants count against the entry bound")
	}
}

func TestViewportAppendDoesNotScanHistory(t *testing.T) {
	ctx := vbContext(40)
	v := transcript.NewViewport()
	blocks := vbFakes(300)
	scr := vpBenchCanvas(40, 5)

	vbDraw(v, scr, blocks, ctx, 40, 5)
	for i := 0; i < 100; i++ {
		v.Scroll(-1)
		vbDraw(v, scr, blocks, ctx, 40, 5)
	}
	require.LessOrEqual(t, v.CacheSize(), v.CacheLimit())

	v.Bottom()
	vbDraw(v, scr, blocks, ctx, 40, 5)
	before := v.Stats()
	rendered := vbRenders(blocks)

	for i := 0; i < 200; i++ {
		blocks = append(blocks, &vbFake{lines: []string{fmt.Sprintf("stream %d", i)}, compact: true})
		vbDraw(v, scr, blocks, ctx, 40, 5)
		v.Bottom()
	}
	after := v.Stats()
	require.Equal(t, 200, vbRenders(blocks)-rendered, "each append renders only the new block")
	require.Equal(t, 200, after.Misses-before.Misses, "one cache miss per appended block")
	require.LessOrEqual(t, v.CacheSize(), v.CacheLimit(), "the cache stays bounded")
	require.LessOrEqual(t, after.Evictions-before.Evictions, 200+v.CacheLimit(),
		"eviction is bounded by the entries appended, not by history depth")
}

func TestViewportHighlightDoesNotInvalidateRawCache(t *testing.T) {
	ctx := vbContext(40)
	v := transcript.NewViewport()
	blocks := vbFakes(10)
	scr := vpBenchCanvas(40, 10)

	vbDraw(v, scr, blocks, ctx, 40, 10)
	plain := v.Stats()

	calls := 0
	highlighted := ctx
	highlighted.Highlight = func(_ transcript.Block, _ int, text string) string {
		calls++
		return text
	}
	vbDraw(v, scr, blocks, highlighted, 40, 10)
	after := v.Stats()
	require.Zero(t, after.Misses-plain.Misses, "installing a highlighter must not re-render raw lines")
	require.Equal(t, 10, calls, "highlighting is still applied to every visible body row")

	// Turning search off draws the same immutable cached lines again.
	vbDraw(v, scr, blocks, ctx, 40, 10)
	require.Zero(t, v.Stats().Misses-after.Misses)
}
