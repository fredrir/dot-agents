package output_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/output"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// These benchmarks mirror tests/bench/output_bench_test.go so layout and search
// costs can be measured next to the viewer's own tests. They stay here (and not
// only in the package-wide bench suite) because they are the regression guard
// for the lazy layout: opening 100k lines must not lay out 100k lines.
const (
	benchWidth  = 120
	benchHeight = 40
)

var benchNow = time.Date(2026, 2, 3, 14, 5, 6, 0, time.UTC)

var (
	benchSinkLines []string
	benchSinkInt   int
)

func benchTheme() *theme.Theme { return theme.New(true) }

func benchEnv() overlay.Env {
	return overlay.Env{Width: benchWidth, Height: benchHeight, Theme: benchTheme(), Now: benchNow}
}

func benchLines(n int) []string {
	lines := make([]string, n)
	for i := range lines {
		line := fmt.Sprintf("%05d  build output: package github.com/fredrir/dot-agents/internal/pkg%d ok", i+1, i%97)
		if i%97 == 0 {
			line += "  needle"
		}
		if i%19 == 0 {
			line = fmt.Sprintf("%05d  %s needle", i+1, strings.Repeat("very long wrapped segment ", 10))
		}
		if i%13 == 0 {
			line = "\x1b[31m" + line + "\x1b[0m"
		}
		lines[i] = line
	}
	return lines
}

func BenchmarkOutputNew10k(b *testing.B) {
	lines := benchLines(10_000)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m := output.New("bash", lines)
		benchSinkInt = m.Lines()
	}
}

func BenchmarkOutputNew100k(b *testing.B) {
	lines := benchLines(100_000)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m := output.New("bash", lines)
		benchSinkInt = m.Lines()
	}
}

// BenchmarkOutputOpen100k is a cold open: New plus the first Render, which
// wraps only the visible window.
func BenchmarkOutputOpen100k(b *testing.B) {
	lines := benchLines(100_000)
	env := benchEnv()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m := output.New("bash", lines)
		benchSinkLines = m.Render(env)
	}
}

func BenchmarkOutputRender10k(b *testing.B) {
	m := output.New("bash", benchLines(10_000))
	env := benchEnv()
	m.Render(env)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		benchSinkLines = m.Render(env)
	}
}

func BenchmarkOutputRender100k(b *testing.B) {
	m := output.New("bash", benchLines(100_000))
	env := benchEnv()
	m.Render(env)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		benchSinkLines = m.Render(env)
	}
}

// BenchmarkOutputPage10k alternates page down/page up and redraws, measuring
// scroll handling plus one frame.
func BenchmarkOutputPage10k(b *testing.B) {
	m := output.New("bash", benchLines(10_000))
	env := benchEnv()
	m.Render(env)
	down := tea.KeyPressMsg{Code: tea.KeyPgDown}
	up := tea.KeyPressMsg{Code: tea.KeyPgUp}
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		if i%2 == 0 {
			m.Handle(down)
		} else {
			m.Handle(up)
		}
		benchSinkLines = m.Render(env)
		i++
	}
}

// BenchmarkOutputScroll100k pages through a 100k-line viewer, so every frame
// wraps a fresh window and the per-line wrap cache is exercised cold.
func BenchmarkOutputScroll100k(b *testing.B) {
	m := output.New("bash", benchLines(100_000))
	env := benchEnv()
	m.Render(env)
	down := tea.KeyPressMsg{Code: tea.KeyPgDown}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m.Handle(down)
		benchSinkLines = m.Render(env)
	}
}

// BenchmarkOutputResize10k alternates two widths; each frame must preserve the
// anchor and recompute only the visible wraps.
func BenchmarkOutputResize10k(b *testing.B) {
	m := output.New("bash", benchLines(10_000))
	wide := benchEnv()
	narrow := wide
	narrow.Width = 60
	m.Render(wide)
	m.Handle(tea.KeyPressMsg{Code: tea.KeyPgDown})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m.Render(narrow)
		m.Render(wide)
	}
}

// BenchmarkOutputSetLinesAppend10k streams one line at a time into an open
// viewer, the append-only path taken while a tool is still running. The model
// is reset every 100 appends (outside the timed region) so the buffer cannot
// grow without bound.
func BenchmarkOutputSetLinesAppend10k(b *testing.B) {
	lines := benchLines(10_000)
	start := len(lines) - 100
	env := benchEnv()
	m := output.New("bash", lines[:start])
	m.Render(env)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		if i == 100 {
			b.StopTimer()
			m.SetLines(lines[:start])
			b.StartTimer()
			i = 0
		}
		m.SetLines(lines[:start+i+1])
		benchSinkLines = m.Render(env)
	}
}

// BenchmarkOutputSearchTyped10k measures typing a six-character query while
// search is open, including one frame per keystroke.
func BenchmarkOutputSearchTyped10k(b *testing.B) {
	m := output.New("bash", benchLines(10_000))
	env := benchEnv()
	m.Render(env)
	m.Handle(tea.KeyPressMsg{Code: '/', Text: "/"})
	clear := tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	query := "needle"
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m.Handle(clear)
		for _, r := range query {
			m.Handle(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
		benchSinkLines = m.Render(env)
	}
}

// BenchmarkOutputSetLinesShrinkAppend10k alternates a one-line append and a
// one-line shrink. The append takes the fast path; the shrink resets the
// caches, which is the fallback streaming still pays for truncated output.
func BenchmarkOutputSetLinesShrinkAppend10k(b *testing.B) {
	lines := benchLines(10_000)
	m := output.New("bash", lines[:len(lines)-1001])
	env := benchEnv()
	m.Render(env)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m.SetLines(lines[:len(lines)-1000])
		m.SetLines(lines[:len(lines)-1001])
		benchSinkLines = m.Render(env)
	}
}

// BenchmarkOutputSearchFirst10k measures the first character of a search: the
// plain-text cache is built once and every line is scanned.
func BenchmarkOutputSearchFirst10k(b *testing.B) {
	lines := benchLines(10_000)
	env := benchEnv()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m := output.New("bash", lines)
		m.Render(env)
		m.Handle(tea.KeyPressMsg{Code: '/', Text: "/"})
		m.Handle(tea.KeyPressMsg{Code: 'n', Text: "n"})
		benchSinkLines = m.Render(env)
	}
}

// BenchmarkOutputSearchGrow100k measures only the incremental keystrokes after
// the first character, the path the viewer takes when a query grows.
func BenchmarkOutputSearchGrow100k(b *testing.B) {
	m := output.New("bash", benchLines(100_000))
	env := benchEnv()
	m.Render(env)
	m.Handle(tea.KeyPressMsg{Code: '/', Text: "/"})
	m.Handle(tea.KeyPressMsg{Code: 'n', Text: "n"})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m.Handle(tea.KeyPressMsg{Code: 'e', Text: "e"})
		m.Handle(tea.KeyPressMsg{Code: tea.KeyBackspace})
		benchSinkLines = m.Render(env)
	}
}
