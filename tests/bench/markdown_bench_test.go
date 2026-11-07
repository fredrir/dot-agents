package bench_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

// benchMarkdownDocument builds a document of at least target bytes containing
// prose, lists, a table and a fenced code block in every section.
func benchMarkdownDocument(target int) string {
	var b strings.Builder
	b.Grow(target + 512)
	for section := 0; b.Len() < target; section++ {
		fmt.Fprintf(&b, "## Section %d\n\n", section)
		b.WriteString("A paragraph with **bold**, *emphasis*, `inline code`, and a [link](https://example.test/path). ")
		b.WriteString("It has enough words to wrap across a couple of lines at a typical terminal width.\n\n")
		b.WriteString("- first item\n- second item with `code`\n- third item\n\n")
		b.WriteString("| Column A | Column B | Column C |\n|---|---|---|\n| 1 | 2 | 3 |\n| alpha | beta | gamma |\n\n")
		fmt.Fprintf(&b, "```go\nfunc section%d(v int) int {\n\treturn v * %d\n}\n```\n\n", section, section+1)
	}
	return b.String()
}

func benchMarkdownRender(b *testing.B, doc string, cold bool) {
	b.Helper()
	t := benchTheme()
	renderer := markdown.New(t)
	if !cold {
		benchSinkLines = renderer.Render(doc, 100)
	}
	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if cold {
			renderer.ResetCache()
		}
		benchSinkLines = renderer.Render(doc, 100)
	}
	b.StopTimer()
	stats := renderer.CacheStats()
	if cold && stats.Hits != 0 {
		b.Fatalf("cold benchmark hit the document cache: %+v", stats)
	}
	if !cold && stats.Hits != uint64(b.N) {
		b.Fatalf("hot benchmark hits=%d, want %d", stats.Hits, b.N)
	}
}

func BenchmarkMarkdownRender1KB(b *testing.B) {
	benchMarkdownRender(b, benchMarkdownDocument(1<<10), true)
}

func BenchmarkMarkdownRender10KB(b *testing.B) {
	benchMarkdownRender(b, benchMarkdownDocument(10<<10), true)
}

func BenchmarkMarkdownRender100KB(b *testing.B) {
	benchMarkdownRender(b, benchMarkdownDocument(100<<10), true)
}

// The hot benchmarks measure redrawing an unchanged committed document, which
// is what resizing, toggling a theme or scrolling back to prose costs with the
// document cache warm.
func BenchmarkMarkdownRenderHot1KB(b *testing.B) {
	benchMarkdownRender(b, benchMarkdownDocument(1<<10), false)
}

func BenchmarkMarkdownRenderHot10KB(b *testing.B) {
	benchMarkdownRender(b, benchMarkdownDocument(10<<10), false)
}

func BenchmarkMarkdownRenderHot100KB(b *testing.B) {
	benchMarkdownRender(b, benchMarkdownDocument(100<<10), false)
}

// BenchmarkMarkdownStreaming measures one append plus a streaming re-render at
// a fixed 8 KB base. The append size changes, mirroring token deltas arriving
// while a prose block streams.
func BenchmarkMarkdownStreaming(b *testing.B) {
	base := benchMarkdownDocument(8 << 10)
	for _, delta := range []int{32, 512, 4096} {
		b.Run(fmt.Sprintf("Append%dB", delta), func(b *testing.B) {
			t := benchTheme()
			renderer := markdown.New(t)
			prose := &transcript.Prose{Streaming: true}
			chunk := strings.Repeat("x", max(delta-1, 1)) + " "
			ctx := transcript.Context{Width: 100, Theme: t, Markdown: renderer, Now: benchNow}
			b.ReportAllocs()
			b.ResetTimer()
			i := 0
			for b.Loop() {
				prose.Text = base
				prose.Append(chunk)
				ctx.Now = benchNow.Add(time.Duration(i+1) * time.Second)
				benchSinkLines = prose.Render(ctx)
				i++
			}
		})
	}
}
