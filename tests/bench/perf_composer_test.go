package bench_test

// Composer input-latency benchmarks added for the final performance budget
// pass: a real input.Model at 100, 1k and 10k lines (100 cells each) with a
// warm textarea cache, plus the same draft inside the full app shell. They
// complement tests/tui/input/bench_large_test.go (10k only) with the smaller
// sizes and a key+repaint measurement; the cost is linear in the composer
// buffer because bubbles/textarea renders every line on Update and on View.

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/input"
)

// perfComposer builds a composer at a fixed size and width. line has 100
// cells so 10k lines is ~1 MiB, the textarea's logical cap.
func perfComposer(b *testing.B, lines int) *input.Model {
	b.Helper()
	const width = 100
	var sb strings.Builder
	sb.Grow(lines * (width + 1))
	line := strings.Repeat("a", width) + "\n"
	for i := 0; i < lines; i++ {
		sb.WriteString(line)
	}
	value := strings.TrimSuffix(sb.String(), "\n")
	m := input.New(benchTheme())
	m.SetWidth(width)
	m.SetValue(value)
	return &m
}

// BenchmarkPerfAppTypingDraft feeds one composer key and one full app frame
// with a large fixed draft already in the composer, which is the latency a user
// feels after pasting a big block. The key is a cursor move so the draft size
// stays constant across iterations.
func BenchmarkPerfAppTypingDraft(b *testing.B) {
	for _, lines := range []int{1000, 10000} {
		b.Run(fmt.Sprintf("%dLines", lines), func(b *testing.B) {
			m := newShellModel(b, shellOptions{Configure: true, Width: 200, Height: 60})
			seedShell(b, m, shellSeed{Blocks: 200, Roster: 20})
			var sb strings.Builder
			line := strings.Repeat("a", 100) + "\n"
			for i := 0; i < lines; i++ {
				sb.WriteString(line)
			}
			m.SetComposer(strings.TrimSuffix(sb.String(), "\n"))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				_, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
				benchSinkString = m.View().Content
			}
		})
	}
}

func BenchmarkPerfComposer(b *testing.B) {
	for _, lines := range []int{100, 1000, 10000} {
		name := fmt.Sprintf("%dLines", lines)
		b.Run(name+"/View", func(b *testing.B) {
			m := perfComposer(b, lines)
			b.SetBytes(int64(lines * 101))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				benchSinkString = m.View()
			}
		})
		b.Run(name+"/InsertRune", func(b *testing.B) {
			m := perfComposer(b, lines)
			b.SetBytes(int64(lines * 101))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
			}
		})
		b.Run(name+"/KeyAndFrame", func(b *testing.B) {
			m := perfComposer(b, lines)
			b.SetBytes(int64(lines * 101))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
				benchSinkString = m.View()
			}
		})
		b.Run(name+"/CursorLeftRight", func(b *testing.B) {
			m := perfComposer(b, lines)
			b.SetBytes(int64(lines * 101))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
				m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
			}
		})
	}
}
