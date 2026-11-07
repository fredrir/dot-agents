//go:build appbench

package bench_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

// benchModal is a deliberately expensive dialog: it fills Env.Height with
// styled rows, so measuring the box and rendering it at the final height cost
// the same. It stands in for the real dialogs that build a full window of
// rows every frame (settings, sessions, timeline, help).
type benchModal struct {
	kind overlay.Kind
	work int
	// rows, when positive, makes Render ignore Env.Height and return that many
	// rows, which exercises the overflow-cue path.
	rows int
}

func (m *benchModal) Kind() overlay.Kind { return m.kind }
func (m *benchModal) Title() string      { return "bench dialog" }
func (m *benchModal) Handle(tea.Msg) (overlay.Event, tea.Cmd, bool) {
	return overlay.Event{}, nil, false
}
func (m *benchModal) Footer(overlay.Env) string { return "enter choose, esc close" }
func (m *benchModal) Cursor(overlay.Env) (overlay.Cursor, bool) {
	return overlay.Cursor{}, false
}

func (m *benchModal) Render(env overlay.Env) []string {
	height := max(env.Height, 0)
	width := max(env.Width, 0)
	if m.rows > 0 {
		height = m.rows
	}
	lines := make([]string, 0, height)
	for i := range height {
		var body strings.Builder
		for range m.work {
			body.WriteString("row ")
			body.WriteString(fmt.Sprint(i % 97))
			body.WriteByte(' ')
		}
		text := body.String()
		if width > 0 && len(text) > width {
			text = text[:width]
		}
		lines = append(lines, text)
	}
	return lines
}

// benchModalModel builds the shell at 200x60 and optionally pushes a modal.
func benchModalModel(tb testing.TB, modal overlay.Modal) *app.Model {
	tb.Helper()
	display := prefs.Defaults()
	display.Theme = prefs.ThemeDark
	display.ReducedMotion = true
	model := app.New(context.Background(), app.Deps{
		Catalog: models.New(config.File{}, nil),
		Cwd:     tb.TempDir(),
		Layout:  paths.Layout{Home: tb.TempDir()},
		Prefs:   &display,
	})
	tb.Cleanup(func() { model.Shutdown(context.Background()) })
	model.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
	if modal != nil {
		model.PushModal(modal)
	}
	// Warm the transcript/welcome cache so the frame measures modal work.
	benchSinkString = model.View().Content
	return model
}

// benchModalFrames renders 100 frames per operation and reports ns/frame, so
// the modal cost is not dominated by the benchmark harness.
func benchModalFrames(b *testing.B, modal overlay.Modal) {
	b.Helper()
	model := benchModalModel(b, modal)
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

// BenchmarkModalLayoutNone is the shell frame without a dialog, the baseline
// that isolates the dialog cost in the other modal benchmarks.
func BenchmarkModalLayoutNone(b *testing.B) {
	benchModalFrames(b, nil)
}

func BenchmarkModalLayoutCenter(b *testing.B) {
	benchModalFrames(b, &benchModal{kind: overlay.Center, work: 64})
}

func BenchmarkModalLayoutBottom(b *testing.B) {
	benchModalFrames(b, &benchModal{kind: overlay.Bottom, work: 64})
}

func BenchmarkModalLayoutFull(b *testing.B) {
	benchModalFrames(b, &benchModal{kind: overlay.Full, work: 64})
}

// BenchmarkModalLayoutCenterOverflow renders more rows than the center box can
// hold, so the shell reserves the last row for the overflow cue.
func BenchmarkModalLayoutCenterOverflow(b *testing.B) {
	benchModalFrames(b, &benchModal{kind: overlay.Center, work: 64, rows: 200})
}
