package bench_test

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/fredrir/dot-agents/internal/tui/export"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func benchExportBlocks(n int) []transcript.Block {
	blocks := make([]transcript.Block, 0, n)
	for i := 0; i < n; i++ {
		switch i % 10 {
		case 0:
			blocks = append(blocks, &transcript.User{Text: fmt.Sprintf("user request %d: review the change and summarise risks", i)})
		case 5, 6:
			blocks = append(blocks, &transcript.Tool{
				Name: "bash", Label: fmt.Sprintf("go test ./internal/pkg%d", i),
				Output:  benchLargeToolOutput(20),
				Summary: "ok",
			})
		case 7:
			blocks = append(blocks, &transcript.Thinking{Text: strings.Repeat("weigh the tradeoff between clarity and speed. ", 4)})
		case 8:
			blocks = append(blocks, &transcript.Notice{Sender: "lead", Text: fmt.Sprintf("notice %d: delegated work is still running", i)})
		case 9:
			blocks = append(blocks, &transcript.Marker{Text: fmt.Sprintf("turn %d", i)})
		default:
			blocks = append(blocks, &transcript.Prose{Text: fmt.Sprintf(
				"## Result %d\n\nA paragraph with **bold** and `code`.\n\n- first\n- second\n", i)})
		}
	}
	return blocks
}

func BenchmarkExportWrite1000Blocks(b *testing.B) {
	t := benchTheme()
	blocks := benchExportBlocks(1000)
	ctx := benchTranscriptContext(t, 100)
	base := export.Options{
		Title: "Benchmark transcript", Width: 100, IncludeThinking: true,
		IncludeTools: true, Theme: t, Cwd: "/tmp/project", Now: benchNow,
	}
	for _, format := range []struct {
		name string
		kind export.Format
	}{
		{"markdown", export.Markdown},
		{"html", export.HTML},
		{"text", export.Text},
	} {
		b.Run(format.name, func(b *testing.B) {
			options := base
			options.Format = format.kind
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if err := export.Write(io.Discard, blocks, ctx, options); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
