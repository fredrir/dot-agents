package bench_test

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

const (
	benchWidth  = 120
	benchHeight = 40
)

// benchNow is fixed so renders never depend on wall-clock time. Streaming
// benchmarks advance a local copy instead of reading time.Now.
var benchNow = time.Date(2026, 2, 3, 14, 5, 6, 0, time.UTC)

// Sinks keep compiler optimization from dropping the work under test. They are
// written from benchmark loops and read by TestBenchSmoke.
var (
	benchSinkLines  []string
	benchSinkString string
	benchSinkInt    int
	benchSinkBool   bool
)

func benchTheme() *theme.Theme { return theme.New(true) }

// benchTranscriptContext builds a rendering context around one theme and one
// markdown renderer. Reuse the returned value across a benchmark: the viewport
// cache is keyed by the theme pointer.
func benchTranscriptContext(t *theme.Theme, width int) transcript.Context {
	return transcript.Context{
		Width: width, Theme: t, Markdown: markdown.New(t), Now: benchNow,
	}
}

func benchUserBlocks(n int) []transcript.Block {
	blocks := make([]transcript.Block, n)
	for i := range blocks {
		blocks[i] = &transcript.User{Text: fmt.Sprintf("message %d: please inspect the benchmark fixture", i)}
	}
	return blocks
}

// benchMixedBlocks alternates prose and finished tool calls. Half the tools are
// expanded, so both the preview and the full-body paths are exercised.
func benchMixedBlocks(n int) []transcript.Block {
	blocks := make([]transcript.Block, 0, n)
	for i := 0; i < n; i++ {
		if i%2 == 0 {
			blocks = append(blocks, &transcript.Prose{Text: fmt.Sprintf(
				"## Finding %d\n\nA paragraph with **bold**, `code`, and a [link](https://example.test/%d).\n\n- one\n- two\n",
				i, i)})
			continue
		}
		open := i%4 == 1
		blocks = append(blocks, &transcript.Tool{
			Name: "bash", Label: fmt.Sprintf("go test ./pkg/%d", i),
			Output:  benchToolOutput(12, i),
			Summary: "ok", Open: &open,
		})
	}
	return blocks
}

func benchToolOutput(lines, seed int) string {
	var b strings.Builder
	b.Grow(lines * 72)
	for i := 0; i < lines; i++ {
		fmt.Fprintf(&b, "%03d/%03d  ok  github.com/fredrir/dot-agents/pkg/%d  %.2fms\n", i+1, lines, seed, float64(i)*0.25)
	}
	return b.String()
}

// benchCanvas is the screen the transcript viewport draws into. lipgloss.Canvas
// implements ui.Screen; recreating it per iteration would measure allocation
// rather than drawing.
func benchCanvas(width, height int) *lipgloss.Canvas {
	return lipgloss.NewCanvas(width, height)
}
