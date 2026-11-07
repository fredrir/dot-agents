package bench_test

// Draft and prompt-history persistence. Drafts are written by the input model
// (atomic temp file + fsync + rename); prompt history is loaded and written by
// the app on startup and on submit.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/input"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func benchDraftModel(tb testing.TB) *input.Model {
	tb.Helper()
	m := input.New(theme.New(true))
	m.SetDraftDir(tb.TempDir())
	m.SetDraftKey("lead")
	m.SetValue("draft")
	return &m
}

// BenchmarkPersistDraftSave measures one SaveDraftValue for a 1 KiB and a
// 100 KiB draft. The input model is reused; the benchmark only times the disk
// path.
func BenchmarkPersistDraftSave(b *testing.B) {
	cases := []struct {
		name  string
		value string
	}{
		{name: "1KB", value: strings.Repeat("draft line with a little prose\n", 32)},
		{name: "100KB", value: strings.Repeat("draft line with a little prose\n", 3200)},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			m := benchDraftModel(b)
			b.SetBytes(int64(len(tc.value)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if err := m.SaveDraftValue("lead", tc.value, 10, 20); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkPersistDraftSave1000 writes the same draft 1,000 times per
// operation, matching the steady-state draft debounce load. The custom
// "ns/write" metric is the per-write cost.
func BenchmarkPersistDraftSave1000(b *testing.B) {
	cases := []struct {
		name  string
		value string
	}{
		{name: "1KB", value: strings.Repeat("draft line with a little prose\n", 32)},
		{name: "100KB", value: strings.Repeat("draft line with a little prose\n", 3200)},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			m := benchDraftModel(b)
			const writes = 1000
			b.SetBytes(int64(len(tc.value)) * writes)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				for i := 0; i < writes; i++ {
					if err := m.SaveDraftValue("lead", tc.value, 10, 20); err != nil {
						b.Fatal(err)
					}
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*writes), "ns/write")
		})
	}
}

// BenchmarkPersistDraftLoad measures the matching load path at both sizes.
// The 100 KiB case is a stress test: the composer's cursor restore currently
// walks textarea rows repeatedly (see the README hotspot table).
func BenchmarkPersistDraftLoad(b *testing.B) {
	cases := []struct {
		name  string
		value string
	}{
		{name: "1KB", value: strings.Repeat("draft line with a little prose\n", 32)},
		{name: "100KB", value: strings.Repeat("draft line with a little prose\n", 3200)},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			dir := b.TempDir()
			writer := input.New(theme.New(true))
			writer.SetDraftDir(dir)
			writer.SetDraftKey("lead")
			if err := writer.SaveDraftValue("lead", tc.value, 200, 4); err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(tc.value)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				m := input.New(theme.New(true))
				m.SetDraftDir(dir)
				if err := m.LoadDraft("lead"); err != nil {
					b.Fatal(err)
				}
				if m.Value() != tc.value {
					b.Fatal("draft did not round-trip")
				}
			}
		})
	}
}

func benchHistoryItems(n int) []string {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf("prompt %d: refactor the parser and review the resulting diff in internal/pkg/%d", i, i%37)
	}
	return items
}

func benchWriteHistory(tb testing.TB, home string, items []string) {
	tb.Helper()
	data, err := json.Marshal(items)
	if err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "history.json"), data, 0o600); err != nil {
		tb.Fatal(err)
	}
}

// BenchmarkPersistPromptHistoryLoad1000 measures app.New reading a 1,000-entry
// history file, which is the startup path the composer sees. Display prefs are
// forced so only history and the normal shell construction are on the clock.
func BenchmarkPersistPromptHistoryLoad1000(b *testing.B) {
	home := b.TempDir()
	items := benchHistoryItems(1000)
	benchWriteHistory(b, home, items)
	display := prefs.Defaults()
	display.Theme = prefs.ThemeDark
	display.ReducedMotion = true
	deps := app.Deps{
		Catalog: models.New(configFile(), nil),
		Layout:  paths.Layout{Home: home},
		Cwd:     "/work/project", ConfigDir: filepath.Join(home, "config"),
		Version: "bench", Prefs: &display,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m := app.New(context.Background(), deps)
		history := m.PromptHistory()
		if len(history) != len(items) {
			b.Fatalf("history has %d entries, want %d", len(history), len(items))
		}
		benchSinkString = history[len(history)-1]
	}
}

// configFile keeps the empty catalog construction out of the benchmark body.
func configFile() config.File {
	return config.File{}
}
