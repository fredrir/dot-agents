//go:build appbench

package bench_test

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

// benchAppModel builds the real TUI shell with 300 deterministic blocks at
// 200x60. It never starts a session: AppendBlock only touches the feed.
func benchAppModel(tb testing.TB) *app.Model {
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
	for _, block := range benchMixedBlocks(300) {
		model.AppendBlock(block)
	}
	// A trailing marker guarantees the viewport is in follow mode and the
	// welcome screen is not used.
	model.AppendBlock(&transcript.Marker{Text: "benchmark seed complete"})
	return model
}

// BenchmarkAppCompositionRender measures one complete frame of the shell at
// 200x60 with a seeded transcript.
func BenchmarkAppCompositionRender(b *testing.B) {
	model := benchAppModel(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		benchSinkString = model.View().Content
	}
}

// BenchmarkAppCompositionRender100 renders 100 frames per benchmark operation,
// measuring sustained frame cost with a warm viewport cache. The custom
// ns/frame metric is the per-frame number.
func BenchmarkAppCompositionRender100(b *testing.B) {
	model := benchAppModel(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var view string
		for range 100 {
			view = model.View().Content
		}
		benchSinkString = view
	}
	b.StopTimer()
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*100), "ns/frame")
}

// TestBenchAppSmoke renders 100 full frames. It lives behind the appbench tag
// because the app package is excluded from the default benchmark suite while
// unrelated in-flight work is landing there.
func TestBenchAppSmoke(t *testing.T) {
	model := benchAppModel(t)
	view := ""
	for range 100 {
		view = model.View().Content
	}
	if strings.TrimSpace(view) == "" {
		t.Fatal("app rendered an empty frame")
	}
}
