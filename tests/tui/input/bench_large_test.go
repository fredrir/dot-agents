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

// largeComposerWithPathToken returns the composer with a path token on the
// last line of ~1 MiB of text, so completion has to locate the cursor line in
// the value. The filler stops at 9999 lines because the textarea caps input at
// 10000 logical lines.
func largeComposerWithPathToken(b *testing.B, dir, token string) *input.Model {
	b.Helper()
	const (
		lines = 9999
		width = 100
	)
	var builder strings.Builder
	builder.Grow(lines*(width+1) + len(token))
	line := strings.Repeat("a", width) + "\n"
	for i := 0; i < lines; i++ {
		builder.WriteString(line)
	}
	builder.WriteString(token)
	m := input.New(theme.New(true))
	m.SetWidth(120)
	m.SetCwd(dir)
	m.SetValue(builder.String())
	return &m
}

// BenchmarkLargeComposerCompletion measures completion on a 10k-line ~1 MiB
// composer. CursorMove alternates two path tokens, so every press rebuilds the
// candidate list from the cached listing (no memo hit); the token extraction
// is the only value-sized work left.
func BenchmarkLargeComposerCompletion(b *testing.B) {
	dir := benchDir(b)
	m := largeComposerWithPathToken(b, dir, "./file")
	if len(m.Completions()) == 0 {
		b.Fatal("no completions")
	}

	b.Run("CursorMove", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
			m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
		}
	})

	b.Run("Completions", func(b *testing.B) {
		m.SetValue(m.Value()) // reset the memo once; O(value) is setup only
		m.Completions()
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			m.Completions()
		}
	})

	b.Run("CompleteNoMatch", func(b *testing.B) {
		none := largeComposerWithPathToken(b, dir, "./zzz")
		none.Complete() // prime the line cache and the query memo
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			none.Complete()
		}
	})
}
