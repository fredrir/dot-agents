package bench_test

// Transcript search (app/searchui.go) benchmarks over the full 2,000-block
// fixture. Search works on rendered lines, so every keystroke flattens the feed
// and re-runs find after the query changes.

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func benchShellSearchModel(b *testing.B) *shellFixture {
	b.Helper()
	m := newShellModel(b, shellOptions{Width: 100, Height: 30, Configure: true})
	fixture := seedShell(b, m, shellSeed{Blocks: 2000, Queue: 3, Issues: 2, Roster: 20})
	benchKey(m, "ctrl+f")
	benchType(m, "needle")
	m.View()
	return fixture
}

// BenchmarkAppShellSearchTyped2000 measures one query edit plus a frame while
// the search bar is open. Backspace and a replacement rune alternate so the
// query stays "needle" and every operation performs a full recompute.
func BenchmarkAppShellSearchTyped2000(b *testing.B) {
	fixture := benchShellSearchModel(b)
	m := fixture.model
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		if i%2 == 0 {
			benchKey(m, "backspace")
		} else {
			_, _ = m.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
		}
		benchSinkString = m.View().Content
	}
}

// BenchmarkAppShellSearchStep2000 keeps the query and measures n/N, which
// recomputes the flattened lines, moves the match and reveals it in the
// viewport before the next frame.
func BenchmarkAppShellSearchStep2000(b *testing.B) {
	fixture := benchShellSearchModel(b)
	m := fixture.model
	_, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.Snapshot().Context.Highlight == nil {
		b.Fatal("search was not kept after enter")
	}
	keys := []string{"n", "N"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		benchKey(m, keys[i%len(keys)])
		benchSinkString = m.View().Content
	}
}
