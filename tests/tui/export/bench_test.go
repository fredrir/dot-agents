package export_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/fredrir/dot-agents/internal/tui/export"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

// benchBlocks builds a realistic 2000-block transcript: user prompts, Markdown
// prose, thinking and tool calls with multi-line output. It is shared by the
// bench and the regression test so both exercise the same shape.
func benchBlocks() []transcript.Block {
	prose := strings.Repeat("The assistant explains a design trade-off at some length. ", 5) +
		"\n\n- first point\n- second point\n\n```go\nfunc main() {}\n```"
	thinking := strings.Repeat("weigh the alternatives and pick the simpler one. ", 3)
	toolOutput := strings.Join([]string{
		"$ go test ./...",
		"ok  \tgithub.com/fredrir/dot-agents/internal/tui/export\t0.012s",
		"ok  \tgithub.com/fredrir/dot-agents/internal/tui/transcript\t0.031s",
		"FAIL\tgithub.com/fredrir/dot-agents/internal/tui/app\t0.102s",
		"",
		"    export_test.go:42: want 3 blocks, got 2",
		"    export_test.go:43: unexpected duplicate tool output",
		"--- FAIL: TestExport (0.10s)",
		"FAIL",
		"exit status 1",
	}, "\n")

	blocks := make([]transcript.Block, 0, 2000)
	for i := range 2000 {
		switch i % 5 {
		case 0:
			blocks = append(blocks, &transcript.User{
				Text: fmt.Sprintf("Please look at change %d and tell me what breaks.", i),
			})
		case 1:
			blocks = append(blocks, &transcript.Prose{Text: prose})
		case 2:
			blocks = append(blocks, &transcript.Tool{
				Name: "bash", Label: fmt.Sprintf("go test ./pkg/%d/...", i),
				Summary: "exit 1", Failed: true, Output: toolOutput,
			})
		case 3:
			blocks = append(blocks, &transcript.Thinking{Text: thinking, Took: 2 * time.Second})
		default:
			blocks = append(blocks, &transcript.Notice{
				Sender: "lead", Text: fmt.Sprintf("agent %d finished the review", i),
			})
		}
	}
	return blocks
}

func benchOptions(format export.Format) export.Options {
	opts := testOptions(format)
	opts.Now = exportedAt
	return opts
}

func BenchmarkText2000(b *testing.B) {
	blocks := benchBlocks()
	ctx, opts := testContext(), benchOptions(export.Text)
	sample, err := export.String(blocks, ctx, opts)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportMetric(float64(len(sample)), "out-bytes/op")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		out, err := export.String(blocks, ctx, opts)
		if err != nil {
			b.Fatal(err)
		}
		if len(out) == 0 {
			b.Fatal("empty export")
		}
	}
}

func BenchmarkMarkdown2000(b *testing.B) {
	blocks := benchBlocks()
	ctx, opts := testContext(), benchOptions(export.Markdown)
	sample, err := export.String(blocks, ctx, opts)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportMetric(float64(len(sample)), "out-bytes/op")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := export.String(blocks, ctx, opts); err != nil {
			b.Fatal(err)
		}
	}
}

// proseBlocks is the audit shape: every block is Markdown prose, so the old
// text exporter ran every block through glamour.
func proseBlocks(n int) []transcript.Block {
	text := strings.Repeat("A paragraph of assistant prose with **emphasis** and a [link](https://example.com). ", 4)
	blocks := make([]transcript.Block, 0, n)
	for range n {
		blocks = append(blocks, &transcript.Prose{Text: text})
	}
	return blocks
}

func BenchmarkText2000Prose(b *testing.B) {
	blocks := proseBlocks(2000)
	ctx, opts := testContext(), benchOptions(export.Text)
	sample, err := export.String(blocks, ctx, opts)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportMetric(float64(len(sample)), "out-bytes/op")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := export.String(blocks, ctx, opts); err != nil {
			b.Fatal(err)
		}
	}
}
