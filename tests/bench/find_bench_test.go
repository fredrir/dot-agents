package bench_test

import (
	"fmt"
	"testing"

	"github.com/fredrir/dot-agents/internal/tui/find"
)

const benchFindLongQuery = "needle-in-a-very-long-query-that-does-not-appear-often"

// benchFindLines produces 10k lines; every third is ANSI styled, every seventh
// contains the short needle, and every eleventh contains the long query.
const benchFindLineCount = 10_000

func benchFindLines() []string {
	lines := make([]string, benchFindLineCount)
	for i := range lines {
		line := fmt.Sprintf("line %05d: the quick brown fox jumps over the lazy dog", i)
		if i%7 == 0 {
			line += " needle"
		}
		if i%11 == 0 {
			line += " " + benchFindLongQuery
		}
		if i%3 == 0 {
			line = "\x1b[2m" + line + "\x1b[0m"
		}
		lines[i] = line
	}
	return lines
}

func benchFindSearch(b *testing.B, lines []string, query string) {
	b.Helper()
	state := find.State{Query: find.Query{Text: query}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		state.Search(lines)
		benchSinkInt = len(state.Matches)
	}
}

func BenchmarkFindSearch10k(b *testing.B) {
	benchFindSearch(b, benchFindLines(), "needle")
}

func BenchmarkFindSearch10kLongQuery(b *testing.B) {
	benchFindSearch(b, benchFindLines(), benchFindLongQuery)
}

func BenchmarkFindSearch10kNoMatch(b *testing.B) {
	benchFindSearch(b, benchFindLines(), "zzzz-not-present-anywhere")
}

// BenchmarkFindSearchAndHighlight searches 10k lines and splices highlight ANSI
// into every matched line, as the output viewer does for visible matches.
func BenchmarkFindSearchAndHighlight10k(b *testing.B) {
	lines := benchFindLines()
	state := find.State{Query: find.Query{Text: "needle"}}
	style := benchTheme().Selected
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		state.Search(lines)
		total := 0
		for i, line := range lines {
			if spans := state.Spans(i); len(spans) > 0 {
				total += len(find.Highlight(line, spans, style))
			}
		}
		benchSinkInt = total
	}
}

// BenchmarkFindNext steps through a large match set and reads the current match,
// the path used by n/N navigation.
func BenchmarkFindNext(b *testing.B) {
	lines := benchFindLines()
	state := find.State{Query: find.Query{Text: "the"}}
	state.Search(lines)
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		state.Next(1)
		match, ok := state.CurrentMatch()
		benchSinkInt = match.Line
		benchSinkBool = ok
		i++
	}
}

// BenchmarkFindSpans measures the per-line span lookup used by every rendered
// output-viewer row.
func BenchmarkFindSpans(b *testing.B) {
	lines := benchFindLines()
	state := find.State{Query: find.Query{Text: "needle"}}
	state.Search(lines)
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		spans := state.Spans((i * 7) % len(lines))
		benchSinkInt = len(spans)
		i++
	}
}
