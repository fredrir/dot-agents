package markdown_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

var benchSinkLines []string

// benchDocument builds a document of at least target bytes containing prose,
// lists, a table and a fenced code block in every section.
func benchDocument(target int) string {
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

func BenchmarkMarkdownCold(b *testing.B) {
	t := theme.New(true)
	r := markdown.New(t)
	for _, size := range []int{1 << 10, 10 << 10, 100 << 10} {
		doc := benchDocument(size)
		b.Run(fmt.Sprintf("%dKB", size>>10), func(b *testing.B) {
			b.SetBytes(int64(len(doc)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				r.ResetCache()
				benchSinkLines = r.Render(doc, 100)
			}
		})
	}
}

func BenchmarkMarkdownHot(b *testing.B) {
	t := theme.New(true)
	r := markdown.New(t)
	for _, size := range []int{1 << 10, 10 << 10, 100 << 10} {
		doc := benchDocument(size)
		benchSinkLines = r.Render(doc, 100)
		b.Run(fmt.Sprintf("%dKB", size>>10), func(b *testing.B) {
			b.SetBytes(int64(len(doc)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				benchSinkLines = r.Render(doc, 100)
			}
			b.StopTimer()
			stats := r.CacheStats()
			if stats.Hits == 0 {
				b.Fatalf("benchmark did not hit the document cache: %+v", stats)
			}
		})
	}
}

// BenchmarkMarkdownStreamingAppend measures one append plus a streaming render
// at a fixed 8 KB base, the path used while an assistant message grows.
func BenchmarkMarkdownStreamingAppend(b *testing.B) {
	base := benchDocument(8 << 10)
	for _, delta := range []int{32, 512, 4096} {
		b.Run(fmt.Sprintf("Append%dB", delta), func(b *testing.B) {
			t := theme.New(true)
			r := markdown.New(t)
			chunk := strings.Repeat("x", max(delta-1, 1)) + " "
			b.SetBytes(int64(delta))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				benchSinkLines = r.RenderStreaming(base+chunk, 100)
			}
		})
	}
}

// BenchmarkMarkdownStreamingSequence simulates a message growing from 1 KB to
// 9 KB in 128 B deltas, re-rendering the whole document on each delta.
func BenchmarkMarkdownStreamingSequence(b *testing.B) {
	t := theme.New(true)
	r := markdown.New(t)
	chunk := strings.Repeat("token ", 21) // ~128 B
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		text := benchDocument(1 << 10)
		for len(text) < 9<<10 {
			text += chunk
			benchSinkLines = r.RenderStreaming(text, 100)
		}
	}
}

func BenchmarkMarkdownCacheEviction(b *testing.B) {
	t := theme.New(true)
	r := markdown.New(t)
	r.SetCacheLimits(16, 1<<20)
	docs := make([]string, 64)
	for i := range docs {
		docs[i] = benchDocument(1<<10) + fmt.Sprintf("\n\nunique %d", i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		benchSinkLines = r.Render(docs[i%len(docs)], 100)
	}
	b.StopTimer()
	if stats := r.CacheStats(); stats.Evictions == 0 {
		b.Fatalf("no evictions: %+v", stats)
	}
}

func BenchmarkMarkdownConcurrent10KB(b *testing.B) {
	t := theme.New(true)
	r := markdown.New(t)
	doc := benchDocument(10 << 10)
	benchSinkLines = r.Render(doc, 100)
	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			benchSinkLines = r.Render(doc, 100)
		}
	})
}

func BenchmarkProseStreaming8KB(b *testing.B) {
	t := theme.New(true)
	r := markdown.New(t)
	prose := &transcript.Prose{Streaming: true}
	ctx := transcript.Context{Width: 100, Theme: t, Markdown: r, Now: time.Unix(100, 0)}
	base := benchDocument(8 << 10)
	chunk := strings.Repeat("x", 31) + " "
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		prose.Text = base
		prose.Append(chunk)
		ctx.Now = time.Unix(100, 0).Add(time.Duration(i+1) * time.Second)
		benchSinkLines = prose.Render(ctx)
	}
}
