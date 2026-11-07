package bench_test

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/output"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
)

func benchOutputLines(n int) []string {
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

func benchOutputEnv() overlay.Env {
	return overlay.Env{Width: benchWidth, Height: benchHeight, Theme: benchTheme(), Now: benchNow}
}

func BenchmarkOutputNew10k(b *testing.B) {
	lines := benchOutputLines(10_000)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m := output.New("bash", lines)
		benchSinkInt = m.Lines()
	}
}

func BenchmarkOutputNew100k(b *testing.B) {
	lines := benchOutputLines(100_000)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m := output.New("bash", lines)
		benchSinkInt = m.Lines()
	}
}

// BenchmarkOutputOpen10k measures a cold open: New plus the first Render,
// which relayouts the content for the real viewport width.
func BenchmarkOutputOpen10k(b *testing.B) {
	lines := benchOutputLines(10_000)
	env := benchOutputEnv()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m := output.New("bash", lines)
		benchSinkLines = m.Render(env)
	}
}

// BenchmarkOutputRender10k renders a warm viewer; the layout cache is valid and
// only the visible rows are styled.
func BenchmarkOutputRender10k(b *testing.B) {
	m := output.New("bash", benchOutputLines(10_000))
	env := benchOutputEnv()
	m.Render(env)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		benchSinkLines = m.Render(env)
	}
}

func BenchmarkOutputRender100k(b *testing.B) {
	m := output.New("bash", benchOutputLines(100_000))
	env := benchOutputEnv()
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
	m := output.New("bash", benchOutputLines(10_000))
	env := benchOutputEnv()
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

// BenchmarkOutputSearchTyped10k measures typing a six-character query while
// search is open. Every keystroke reindexes the full 10k-line buffer.
func BenchmarkOutputSearchTyped10k(b *testing.B) {
	m := output.New("bash", benchOutputLines(10_000))
	env := benchOutputEnv()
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
