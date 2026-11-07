package app

// Internal benchmarks for persistence paths that are not exported through the
// app.Model test seams: prompt-history load, the save command the shell
// schedules after a submit, and the write helper. Draft persistence and the
// dialog composition benchmarks live in tests/bench because their APIs are
// public.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/input"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func benchHistoryItems(n int) []string {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf("prompt %d: refactor the parser and review the resulting diff in internal/pkg/%d", i, i%37)
	}
	return items
}

func benchHistoryModel(home string, items []string) *Model {
	m := &Model{
		deps:  Deps{Layout: paths.Layout{Home: home}},
		input: input.New(theme.New(true)),
	}
	m.input.SetHistory(items)
	return m
}

func benchHistoryFile(tb testing.TB, home string, items []string) string {
	tb.Helper()
	data, err := json.Marshal(items)
	if err != nil {
		tb.Fatal(err)
	}
	path := filepath.Join(home, promptHistoryFile)
	if err := os.MkdirAll(home, 0o700); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		tb.Fatal(err)
	}
	return path
}

// BenchmarkAppPromptHistoryWrite1000 writes a 1,000-entry history file with the
// production atomic writer.
func BenchmarkAppPromptHistoryWrite1000(b *testing.B) {
	home := b.TempDir()
	path := filepath.Join(home, promptHistoryFile)
	items := benchHistoryItems(1000)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := writePromptHistory(path, items); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkAppPromptHistorySaveCommand1000 runs the tea.Cmd the shell returns
// from rememberPrompt, including the generation check and file write.
func BenchmarkAppPromptHistorySaveCommand1000(b *testing.B) {
	home := b.TempDir()
	m := benchHistoryModel(home, benchHistoryItems(1000))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		cmd := m.savePromptHistory()
		if cmd == nil {
			b.Fatal("no save command")
		}
		if msg := cmd(); msg == nil {
			b.Fatal("save command returned no message")
		}
	}
}

// BenchmarkAppPromptHistoryLoad1000 measures loadPromptHistory over a
// 1,000-entry file, without the rest of app.New.
func BenchmarkAppPromptHistoryLoad1000(b *testing.B) {
	home := b.TempDir()
	items := benchHistoryItems(1000)
	benchHistoryFile(b, home, items)
	m := benchHistoryModel(home, nil)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m.input.SetHistory(nil)
		m.loadPromptHistory()
		if got := len(m.input.History()); got != len(items) {
			b.Fatalf("history has %d entries, want %d", got, len(items))
		}
	}
}

// TestBenchAppPromptHistorySmoke exercises write and load once so a normal
// `go test ./internal/tui/app` catches a broken persistence path.
func TestBenchAppPromptHistorySmoke(t *testing.T) {
	home := t.TempDir()
	items := benchHistoryItems(10)
	path := benchHistoryFile(t, home, items)
	m := benchHistoryModel(home, nil)
	m.loadPromptHistory()
	if got := len(m.input.History()); got != len(items) {
		t.Fatalf("loaded %d entries, want %d", got, len(items))
	}
	if err := writePromptHistory(path, items[:5]); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var round []string
	if err := json.Unmarshal(raw, &round); err != nil {
		t.Fatal(err)
	}
	if len(round) != 5 {
		t.Fatalf("wrote %d entries, want 5", len(round))
	}
}
