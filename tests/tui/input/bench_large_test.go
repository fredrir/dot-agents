package input_test

// Benchmarks for large composer values. These do not assert wall-clock
// thresholds; they exist to compare snapshot/completion work before and after
// the Update fast paths (10k lines, ~1 MiB).

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/input"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func largeComposer(b *testing.B) (*input.Model, string) {
	b.Helper()
	const (
		lines = 10000
		width = 100
	)
	var builder strings.Builder
	builder.Grow(lines * (width + 1))
	line := strings.Repeat("a", width) + "\n"
	for i := 0; i < lines; i++ {
		builder.WriteString(line)
	}
	value := strings.TrimSuffix(builder.String(), "\n")
	m := input.New(theme.New(true))
	m.SetWidth(120)
	m.SetValue(value)
	return &m, value
}

func BenchmarkLargeComposer(b *testing.B) {
	b.Run("View", func(b *testing.B) {
		m, value := largeComposer(b)
		b.SetBytes(int64(len(value)))
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_ = m.View()
		}
	})

	b.Run("UpdateNoOpKey", func(b *testing.B) {
		m, value := largeComposer(b)
		b.SetBytes(int64(len(value)))
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		}
	})

	b.Run("UpdateCursorLeftRight", func(b *testing.B) {
		m, value := largeComposer(b)
		b.SetBytes(int64(len(value)))
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
			m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
		}
	})
}
