package bench_test

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/fredrir/dot-agents/internal/tui/find"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
	"github.com/fredrir/dot-agents/internal/tui/ui"
)

func benchDraw(v *transcript.Viewport, scr *lipgloss.Canvas, blocks []transcript.Block, ctx transcript.Context, width, height int) {
	v.Draw(scr, ui.Area(0, 0, width, height), blocks, ctx)
}

// BenchmarkTranscriptViewportUser2000 draws the steady-state window of 2000
// user blocks. Only the visible tail is rendered after the first frame.
func BenchmarkTranscriptViewportUser2000(b *testing.B) {
	t := benchTheme()
	ctx := benchTranscriptContext(t, benchWidth)
	blocks := benchUserBlocks(2000)
	v := transcript.NewViewport()
	scr := benchCanvas(benchWidth, benchHeight)
	benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)
		benchSinkInt = v.CacheSize()
	}
}

// BenchmarkTranscriptViewportUser2000Cold discards the viewport cache every
// iteration, measuring the first frame of a session (or a full reset).
func BenchmarkTranscriptViewportUser2000Cold(b *testing.B) {
	t := benchTheme()
	ctx := benchTranscriptContext(t, benchWidth)
	blocks := benchUserBlocks(2000)
	scr := benchCanvas(benchWidth, benchHeight)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		v := transcript.NewViewport()
		benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)
		benchSinkInt = v.CacheSize()
	}
}

// BenchmarkTranscriptViewportMixed500 draws 250 prose blocks and 250 tool
// blocks (half expanded) in follow mode.
func BenchmarkTranscriptViewportMixed500(b *testing.B) {
	t := benchTheme()
	ctx := benchTranscriptContext(t, benchWidth)
	blocks := benchMixedBlocks(500)
	v := transcript.NewViewport()
	scr := benchCanvas(benchWidth, benchHeight)
	benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)
		benchSinkInt = v.CacheSize()
	}
}

// BenchmarkTranscriptViewportTool10kCold draws a 10k-line expanded tool with an
// empty cache, which is what opening a large tool output costs today.
func BenchmarkTranscriptViewportTool10kCold(b *testing.B) {
	t := benchTheme()
	ctx := benchTranscriptContext(t, benchWidth)
	open := true
	tool := &transcript.Tool{
		Name: "bash", Label: "seq 1 10000",
		Output: benchLargeToolOutput(10_000), Open: &open,
	}
	blocks := []transcript.Block{tool}
	scr := benchCanvas(benchWidth, benchHeight)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		v := transcript.NewViewport()
		benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)
		benchSinkInt = v.CacheSize()
	}
}

// BenchmarkTranscriptViewportTool10kCached draws the same expanded tool from a
// warm cache, isolating window composition from body rendering.
func BenchmarkTranscriptViewportTool10kCached(b *testing.B) {
	t := benchTheme()
	ctx := benchTranscriptContext(t, benchWidth)
	open := true
	blocks := []transcript.Block{&transcript.Tool{
		Name: "bash", Label: "seq 1 10000",
		Output: benchLargeToolOutput(10_000), Open: &open,
	}}
	v := transcript.NewViewport()
	scr := benchCanvas(benchWidth, benchHeight)
	benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)
		benchSinkBool = v.More()
	}
}

// BenchmarkTranscriptViewportAnchored draws 2000 user blocks while scrolled up,
// exercising the fromTop/fillAbove path instead of follow mode.
func BenchmarkTranscriptViewportAnchored(b *testing.B) {
	t := benchTheme()
	ctx := benchTranscriptContext(t, benchWidth)
	blocks := benchUserBlocks(2000)
	v := transcript.NewViewport()
	scr := benchCanvas(benchWidth, benchHeight)
	benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)
	v.Page(-20)
	benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)
		benchSinkBool = v.More()
	}
}

// BenchmarkTranscriptViewportResize alternates terminal widths and heights,
// invalidating cached renders and walking the resize/fillAbove path.
func BenchmarkTranscriptViewportResize(b *testing.B) {
	t := benchTheme()
	ctx := benchTranscriptContext(t, benchWidth)
	blocks := benchMixedBlocks(500)
	v := transcript.NewViewport()
	scr := benchCanvas(160, 60)
	benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)

	widths := [...]int{80, 100, 120, 140}
	heights := [...]int{24, 32, 40, 52}
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		width, height := widths[i%len(widths)], heights[i%len(heights)]
		ctx.Width = width
		benchDraw(v, scr, blocks, ctx, width, height)
		benchSinkInt = v.CacheSize()
		i++
	}
}

// BenchmarkTranscriptViewportSelectionReveal jumps the selection between the
// start and end of 2000 blocks, forcing a reveal on every frame.
func BenchmarkTranscriptViewportSelectionReveal(b *testing.B) {
	t := benchTheme()
	ctx := benchTranscriptContext(t, benchWidth)
	blocks := benchUserBlocks(2000)
	v := transcript.NewViewport()
	scr := benchCanvas(benchWidth, benchHeight)
	benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)

	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		target := blocks[5]
		if i%2 == 1 {
			target = blocks[1995]
		}
		v.ClearSelection()
		v.Select(target)
		benchSinkBool = v.Reveal(target)
		benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)
		benchSinkInt = v.SelectedIndex()
		i++
	}
}

// BenchmarkTranscriptViewportHighlightActive draws with a search highlighter
// installed. The callback matches each rendered line and splices styles back in,
// which is the hot path while transcript search is open.
func BenchmarkTranscriptViewportHighlightActive(b *testing.B) {
	t := benchTheme()
	ctx := benchTranscriptContext(t, benchWidth)
	blocks := benchUserBlocks(2000)
	for i := 0; i < len(blocks); i += 5 {
		blocks[i].(*transcript.User).Text += " needle"
	}
	query, err := find.Compile("needle", false, false)
	if err != nil {
		b.Fatal(err)
	}
	ctx.Highlight = func(_ transcript.Block, _ int, text string) string {
		return find.Highlight(text, query.Match(text), t.Selected)
	}
	v := transcript.NewViewport()
	scr := benchCanvas(benchWidth, benchHeight)
	benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)
		benchSinkBool = v.More()
	}
}

// BenchmarkTranscriptStreamingTool redraws a running tool while its output is
// appended, which invalidates the cache every frame.
func BenchmarkTranscriptStreamingTool(b *testing.B) {
	t := benchTheme()
	ctx := benchTranscriptContext(t, benchWidth)
	tool := &transcript.Tool{Name: "bash", Label: "stream", Running: true, Started: benchNow}
	blocks := []transcript.Block{tool}
	v := transcript.NewViewport()
	scr := benchCanvas(benchWidth, benchHeight)

	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		ctx.Frame = i
		tool.Output = benchLargeToolOutput(20 + i%50)
		benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)
		benchSinkInt = v.CacheSize()
		i++
	}
}

// BenchmarkTranscriptAppendBlock measures appending one block and redrawing in
// follow mode, the common streaming path.
func BenchmarkTranscriptAppendBlock(b *testing.B) {
	t := benchTheme()
	ctx := benchTranscriptContext(t, benchWidth)
	v := transcript.NewViewport()
	scr := benchCanvas(benchWidth, benchHeight)
	blocks := benchUserBlocks(100)
	benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		blocks = append(blocks, &transcript.Prose{Text: "one more streamed paragraph"})
		benchDraw(v, scr, blocks, ctx, benchWidth, benchHeight)
		v.Bottom()
		benchSinkInt = len(blocks)
	}
}

func benchLargeToolOutput(lines int) string {
	var b strings.Builder
	b.Grow(lines * 64)
	for i := 0; i < lines; i++ {
		fmt.Fprintf(&b, "%05d  %s\n", i+1, strings.Repeat("abcdefgh", 5))
	}
	return b.String()
}
