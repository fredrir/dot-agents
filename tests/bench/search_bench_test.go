//go:build appbench

package bench_test

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

// benchSearchModel builds the real shell with n mixed blocks. The search UI
// only needs the feed, layout and theme, so no session is opened.
func benchSearchAppModel(tb testing.TB, n int) *app.Model {
	tb.Helper()
	display := prefs.Defaults()
	display.Theme = prefs.ThemeDark
	display.ReducedMotion = true
	display.Thinking = true
	display.Tools = true
	model := app.New(context.Background(), app.Deps{
		Catalog: models.New(config.File{}, nil),
		Cwd:     tb.TempDir(),
		Layout:  paths.Layout{Home: tb.TempDir()},
		Prefs:   &display,
	})
	tb.Cleanup(func() { model.Shutdown(context.Background()) })
	model.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
	for _, block := range benchMixedBlocks(n) {
		model.AppendBlock(block)
	}
	model.AppendBlock(&transcript.Marker{Text: "benchmark seed complete"})
	return model
}

func benchSearchCtrlF() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl}
}

func benchSearchKey(r rune) tea.KeyPressMsg {
	code := r
	if r == ' ' {
		code = tea.KeySpace
	}
	return tea.KeyPressMsg{Code: code, Text: string(r)}
}

// BenchmarkAppSearchFirst2000 measures the cold path: opening the bar (which
// renders every block into searchable lines) and typing the first character.
// Clearing drops the cache again, so every iteration is a first search.
func BenchmarkAppSearchFirst2000(b *testing.B) {
	model := benchSearchAppModel(b, 0)
	ctrlF, first, esc := benchSearchCtrlF(), benchSearchKey('a'), tea.KeyPressMsg{Code: tea.KeyEscape}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		// Fresh block objects every iteration: their internal render caches are
		// cold, which is what a first search over loaded history sees.
		b.StopTimer()
		model.Feed().Reset(nil)
		for _, block := range benchMixedBlocks(2000) {
			model.AppendBlock(block)
		}
		b.StartTimer()
		model.Update(ctrlF)
		model.Update(first)
		benchSinkInt = model.ModalDepth()
		model.Update(esc)
	}
}

// BenchmarkAppSearchKeystroke2000 measures a query edit with warm search lines:
// one backspace and one typed character per iteration. The custom ns/edit
// metric is the per-keystroke cost.
func BenchmarkAppSearchKeystroke2000(b *testing.B) {
	model := benchSearchAppModel(b, 2000)
	model.Update(benchSearchCtrlF())
	model.Update(benchSearchKey('a'))
	backspace, typed := tea.KeyPressMsg{Code: tea.KeyBackspace}, benchSearchKey('a')

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		// "a" -> "aa" -> "a": both edits search a non-empty query over the
		// cached lines, so ns/edit is a real keystroke, not an empty reset.
		model.Update(typed)
		model.Update(backspace)
		benchSinkInt = model.ModalDepth()
	}
	b.StopTimer()
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*2), "ns/edit")
}

// BenchmarkAppSearchNext2000 measures n after enter with a kept query. It must
// not re-render or re-index the transcript.
func BenchmarkAppSearchNext2000(b *testing.B) {
	model := benchSearchAppModel(b, 2000)
	model.Update(benchSearchCtrlF())
	model.Update(benchSearchKey('a'))
	model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	next := benchSearchKey('n')

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		model.Update(next)
		benchSinkInt = model.ModalDepth()
	}
}

// BenchmarkAppSearchResize2000 measures the recompute triggered by the first
// draw after a width change. The widths straddle the reading column (108 cells
// at this terminal size), so the transcript really rewraps; search must render
// every block again because cached line wrapping is width-dependent.
func BenchmarkAppSearchResize2000(b *testing.B) {
	model := benchSearchAppModel(b, 2000)
	model.Update(benchSearchCtrlF())
	model.Update(benchSearchKey('a'))
	model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	width := 100

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if width == 100 {
			width = 90
		} else {
			width = 100
		}
		model.Update(tea.WindowSizeMsg{Width: width, Height: 60})
		benchSinkString = model.View().Content
	}
}
