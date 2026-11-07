package input_test

// Benchmarks for the draft load path. Loading a draft replaces the whole
// composer value and restores the saved cursor; the restore must not walk the
// textarea's visual rows one step at a time (that is quadratic in the line
// count: 100 KiB took over two seconds). These benchmarks mirror the
// persistence bench in tests/bench but sit next to the input package so the
// hot path can be profiled directly.

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/fredrir/dot-agents/internal/tui/input"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// draftBenchLine is 124 bytes, so even a 1 MiB draft stays below the
// textarea's 10k logical line cap (a value past the cap is truncated, which
// is a different code path).
const draftBenchLine = "draft prose draft prose draft prose draft prose draft prose draft prose draft prose draft prose draft prose draft prose end\n"

// draftBenchValue builds a realistic multi-line draft of about size bytes:
// prose lines that wrap in a normal composer width.
func draftBenchValue(size int) string {
	var b strings.Builder
	b.Grow(size + len(draftBenchLine))
	for b.Len() < size {
		b.WriteString(draftBenchLine)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// benchDraftFile writes value as the draft for key and returns the directory
// and the value that LoadDraft must restore.
func benchDraftFile(b *testing.B, size, row, col int) (string, string) {
	b.Helper()
	value := draftBenchValue(size)
	dir := b.TempDir()
	writer := input.New(theme.New(true))
	writer.SetDraftDir(dir)
	writer.SetDraftKey("lead")
	if err := writer.SaveDraftValue("lead", value, row, col); err != nil {
		b.Fatal(err)
	}
	return dir, value
}

// clampPosition returns the position LoadDraft restores for a saved (row, col)
// on value: a row past the end clamps to the last line and a column past the
// line ends at its last rune.
func clampPosition(value string, row, col int) (int, int) {
	lines := strings.Split(value, "\n")
	row = min(max(row, 0), len(lines)-1)
	return row, min(max(col, 0), utf8.RuneCountInString(lines[row]))
}

// BenchmarkLoadDraftAtSize measures a full LoadDraft (read file, parse JSON,
// set value, restore cursor) for several draft sizes.
func BenchmarkLoadDraftAtSize(b *testing.B) {
	cases := []struct {
		name string
		size int
	}{
		{name: "1KB", size: 1024},
		{name: "100KB", size: 100 * 1024},
		{name: "1MB", size: 1024 * 1024},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			// Row 200 keeps the cursor away from both ends so a "move to the
			// end and walk up" restore pays the quadratic cost.
			dir, value := benchDraftFile(b, tc.size, 200, 4)
			wantRow, wantCol := clampPosition(value, 200, 4)
			b.SetBytes(int64(len(value)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				m := input.New(theme.New(true))
				m.SetDraftDir(dir)
				if err := m.LoadDraft("lead"); err != nil {
					b.Fatal(err)
				}
				if m.Value() != value {
					b.Fatal("draft did not round-trip")
				}
				if row, col := areaLineCol(&m); row != wantRow || col != wantCol {
					b.Fatalf("cursor = %d,%d, want %d,%d", row, col, wantRow, wantCol)
				}
			}
		})
	}
}

// BenchmarkLoadDraftCursorPositions measures the cursor restore across
// positions that stress both directions of the old row walk (top, middle, end
// of a 100 KiB draft).
func BenchmarkLoadDraftCursorPositions(b *testing.B) {
	const size = 100 * 1024
	lines := strings.Count(draftBenchValue(size), "\n") + 1
	positions := []struct {
		name string
		row  int
	}{
		{name: "Top", row: 3},
		{name: "Middle", row: lines / 2},
		{name: "End", row: lines - 1},
	}
	for _, pos := range positions {
		b.Run(pos.name, func(b *testing.B) {
			dir, value := benchDraftFile(b, size, pos.row, 4)
			b.SetBytes(int64(len(value)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				m := input.New(theme.New(true))
				m.SetDraftDir(dir)
				if err := m.LoadDraft("lead"); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
