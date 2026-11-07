package bench_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/fredrir/dot-agents/internal/tui/diff"
)

// benchDiffText builds a 5k-body-line unified diff made of 50 hunks. Each hunk
// has 50 context lines, 25 additions and 25 deletions.
func benchDiffText(bodyLines int) string {
	const perHunk = 100
	var b strings.Builder
	b.WriteString("diff --git a/internal/big.go b/internal/big.go\n")
	b.WriteString("index 1111111..2222222 100644\n")
	b.WriteString("--- a/internal/big.go\n")
	b.WriteString("+++ b/internal/big.go\n")
	oldStart, newStart := 1, 1
	hunks := (bodyLines + perHunk - 1) / perHunk
	for hunk := 0; hunk < hunks; hunk++ {
		fmt.Fprintf(&b, "@@ -%d,75 +%d,75 @@ func hunk%d() {\n", oldStart, newStart, hunk)
		for i := 0; i < perHunk; i++ {
			switch i % 4 {
			case 0:
				fmt.Fprintf(&b, "+added line %d/%d with some payload text\n", hunk, i)
			case 1:
				fmt.Fprintf(&b, "-removed line %d/%d with some payload text\n", hunk, i)
			default:
				fmt.Fprintf(&b, " context line %d/%d with some payload text\n", hunk, i)
			}
		}
		oldStart += 75
		newStart += 75
	}
	return b.String()
}

func benchDiffOptions() diff.Options {
	return diff.Options{LineNumbers: true, ShowStats: true}
}

func BenchmarkDiffParse5k(b *testing.B) {
	text := benchDiffText(5_000)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		file := diff.ParseWithPath(text, "internal/big.go")
		benchSinkInt = len(file.Lines)
	}
}

func BenchmarkDiffRender5k(b *testing.B) {
	text := benchDiffText(5_000)
	file := diff.ParseWithPath(text, "internal/big.go")
	options := benchDiffOptions()
	theme := benchTheme()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		benchSinkLines = diff.Render(theme, file, benchWidth, options)
	}
}

// BenchmarkDiffPreview5k renders a 20-line preview of a 5k-line diff, the form
// used inline in a collapsed edit tool block.
func BenchmarkDiffPreview5k(b *testing.B) {
	text := benchDiffText(5_000)
	file := diff.ParseWithPath(text, "internal/big.go")
	options := benchDiffOptions()
	options.Preview = 20
	theme := benchTheme()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		benchSinkLines = diff.Render(theme, file, benchWidth, options)
	}
}
