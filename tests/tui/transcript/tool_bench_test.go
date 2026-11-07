package transcript_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/fredrir/dot-agents/internal/textsafe"
	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

// This file holds the tool body render benchmarks. A running tool is animated,
// so the viewport asks it to Render on every frame even when nothing changed;
// these benchmarks pin the cost of that steady state for a large output.
//
// The *Cold benchmarks build a fresh Tool inside the loop, so they measure the
// first render of a body (cache miss). The plain benchmarks warm the cache
// first and then measure the per-frame cost (header plus cached body).

const (
	toolBenchLines = 10_000
	toolBenchWidth = 100
)

var toolBenchSink int

func toolBenchContext() transcript.Context {
	t := theme.New(true)
	return transcript.Context{
		Width: toolBenchWidth, Theme: t, Markdown: markdown.New(t),
		Now: time.Unix(1_700_000_000, 0),
	}
}

// toolBenchOutput builds a realistic large shell output: numbered progress
// lines, a few tabs and overlong lines that must be wrapped.
func toolBenchOutput() string {
	var b strings.Builder
	b.Grow(toolBenchLines * 64)
	for i := 0; i < toolBenchLines; i++ {
		switch i % 97 {
		case 13:
			fmt.Fprintf(&b, "  %05d\tcompiling pkg/%04d with a moderately long description\n", i, i)
		case 61:
			fmt.Fprintf(&b, "%05d %s\n", i, strings.Repeat("long-output-", 14))
		default:
			fmt.Fprintf(&b, "%05d ok package/%04d 1.23s\n", i, i)
		}
	}
	return b.String()
}

// toolBenchDiff builds a single-hunk unified diff with lines changed. It is the
// edit tool output shape: an "edited" line, the file headers and a hunk.
func toolBenchDiff() string {
	var b strings.Builder
	b.Grow(toolBenchLines * 48)
	b.WriteString("edited internal/tui/transcript/big.go\n\n--- a/internal/tui/transcript/big.go\n+++ b/internal/tui/transcript/big.go\n")
	fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", toolBenchLines)
	for i := 0; i < toolBenchLines; i++ {
		fmt.Fprintf(&b, "+func generated%05d() { return %d }\n", i, i)
	}
	return b.String()
}

// BenchmarkSanitize10kOutput isolates the plain-text fast path of the
// sanitizer over the same 10k-line output the tool benchmarks use. Plain
// output has no escapes, so this is the added cost of one cold body build.
func BenchmarkSanitize10kOutput(b *testing.B) {
	output := toolBenchOutput()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		toolBenchSink = len(textsafe.Sanitize(output))
	}
}

// BenchmarkToolRender10kCold measures the first collapsed render of a fresh
// 10k-line tool: the body preview is built and cached.
func BenchmarkToolRender10kCold(b *testing.B) {
	ctx := toolBenchContext()
	output := toolBenchOutput()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tool := &transcript.Tool{Name: "bash", Label: "bench", Output: output, Summary: "exit 0"}
		toolBenchSink = len(tool.Render(ctx))
	}
}

// BenchmarkToolRender10kCollapsed measures a steady-state collapsed tool. The
// body cache makes every frame after the first one cheap.
func BenchmarkToolRender10kCollapsed(b *testing.B) {
	ctx := toolBenchContext()
	tool := &transcript.Tool{Name: "bash", Label: "bench", Output: toolBenchOutput(), Summary: "exit 0"}
	tool.Render(ctx)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		toolBenchSink = len(tool.Render(ctx))
	}
}

// BenchmarkToolRender10kRunning measures a running (animated) tool, the
// viewport's worst case: the header redraws with a new spinner frame while the
// body stays cached.
func BenchmarkToolRender10kRunning(b *testing.B) {
	ctx := toolBenchContext()
	ctx.Frame = 1
	tool := &transcript.Tool{
		Name: "bash", Label: "bench", Running: true, Started: ctx.Now.Add(-time.Second),
		Output: toolBenchOutput(),
	}
	tool.Render(ctx)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ctx.Frame++
		ctx.Now = ctx.Now.Add(time.Millisecond)
		toolBenchSink = len(tool.Render(ctx))
	}
}

// BenchmarkToolRender10kExpandedCold measures the first render of an expanded
// tool: the whole body is built and cached once.
func BenchmarkToolRender10kExpandedCold(b *testing.B) {
	ctx := toolBenchContext()
	output := toolBenchOutput()
	open := true
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tool := &transcript.Tool{Name: "bash", Label: "bench", Output: output, Summary: "exit 0", Open: &open}
		toolBenchSink = len(tool.Render(ctx))
	}
}

// BenchmarkToolRender10kExpanded measures the steady state of an expanded tool
// whose body is already cached.
func BenchmarkToolRender10kExpanded(b *testing.B) {
	ctx := toolBenchContext()
	open := true
	tool := &transcript.Tool{Name: "bash", Label: "bench", Output: toolBenchOutput(), Summary: "exit 0", Open: &open}
	tool.Render(ctx)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		toolBenchSink = len(tool.Render(ctx))
	}
}

// BenchmarkToolRender10kCached repeats a cached render, isolating the header
// and assembly cost that remains after the body cache is warm.
func BenchmarkToolRender10kCached(b *testing.B) {
	ctx := toolBenchContext()
	tool := &transcript.Tool{Name: "bash", Label: "bench", Output: toolBenchOutput(), Summary: "exit 0"}
	tool.Render(ctx)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for range 4 {
			toolBenchSink = len(tool.Render(ctx))
		}
	}
}

// BenchmarkDiffTool10kColdCollapsed measures the first collapsed render of a
// 10k-line edit diff. Only the preview slice may be parsed and rendered.
func BenchmarkDiffTool10kColdCollapsed(b *testing.B) {
	ctx := toolBenchContext()
	output := toolBenchDiff()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tool := &transcript.Tool{Name: "edit", Label: "big.go", Output: output, Summary: "1 replacement"}
		toolBenchSink = len(tool.Render(ctx))
	}
}

// BenchmarkDiffTool10kCollapsed measures the steady state of a collapsed diff.
func BenchmarkDiffTool10kCollapsed(b *testing.B) {
	ctx := toolBenchContext()
	tool := &transcript.Tool{Name: "edit", Label: "big.go", Output: toolBenchDiff(), Summary: "1 replacement"}
	tool.Render(ctx)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		toolBenchSink = len(tool.Render(ctx))
	}
}

// BenchmarkDiffTool10kExpandedCold measures the full parse and render of the
// same diff, the cost the collapsed preview must avoid.
func BenchmarkDiffTool10kExpandedCold(b *testing.B) {
	ctx := toolBenchContext()
	output := toolBenchDiff()
	open := true
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tool := &transcript.Tool{Name: "edit", Label: "big.go", Output: output, Summary: "1 replacement", Open: &open}
		toolBenchSink = len(tool.Render(ctx))
	}
}
