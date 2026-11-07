package bench_test

// App-shell composition benchmarks for the post-overhaul TUI. Each fixture is
// a real app.Model at a fixed terminal size with a deterministic 2,000-block
// transcript, queued messages, issues, a subagent roster and an optional kept
// search. No kernel, session, network or desktop service is started.

import (
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/configsource"
	"github.com/fredrir/dot-agents/internal/luaconfig"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

// benchLuaDisplay loads the canonical starter configuration and merges its
// display/keys sections exactly as configsource does at startup. It returns
// nil when Lua 5.5 is not installed so the benchmark can skip honestly.
func benchLuaDisplay(tb testing.TB) *prefs.Display {
	tb.Helper()
	document, err := luaconfig.LoadBytes("init.lua", []byte(luaconfig.Example))
	if err != nil {
		return nil
	}
	display := configsource.MergeDisplay(prefs.Defaults(), document.Display, nil, document.Keys)
	return &display
}

// BenchmarkAppShellRender measures one warm frame of the full shell at the two
// review sizes. The fixture keeps a search active so the highlight path is part
// of the frame.
func BenchmarkAppShellRender(b *testing.B) {
	for _, size := range []struct{ width, height int }{
		{100, 30},
		{200, 60},
	} {
		b.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(b *testing.B) {
			m := newShellModel(b, shellOptions{Width: size.width, Height: size.height, Configure: true})
			seedShell(b, m, shellSeed{
				Blocks: 2000, Queue: 3, Issues: 2, Roster: 20, Search: "needle",
			})
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				benchSinkString = m.View().Content
			}
		})
	}
}

// BenchmarkAppShellRenderVariants covers the display variants that change the
// render path: light palette, compact spacing and a Lua-configured display.
func BenchmarkAppShellRenderVariants(b *testing.B) {
	lua := benchLuaDisplay(b)
	cases := []struct {
		name string
		opts shellOptions
	}{
		{name: "light", opts: shellOptions{Configure: true, Theme: prefs.ThemeLight}},
		{name: "compact", opts: shellOptions{Configure: true, Compact: true}},
	}
	if lua != nil {
		cases = append(cases, struct {
			name string
			opts shellOptions
		}{name: "lua-display", opts: shellOptions{Configure: true, Display: lua}})
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			m := newShellModel(b, tc.opts)
			seedShell(b, m, shellSeed{Blocks: 2000, Queue: 3, Issues: 2, Roster: 20})
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				benchSinkString = m.View().Content
			}
		})
	}
}

// BenchmarkAppShellUpdateKey measures one handled key press without the
// following frame. Page up/down is used so the composer and transcript state do
// not grow across iterations.
func BenchmarkAppShellUpdateKey(b *testing.B) {
	m := newShellModel(b, shellOptions{Configure: true, Width: 200, Height: 60})
	seedShell(b, m, shellSeed{Blocks: 2000, Queue: 3, Issues: 2, Roster: 20})
	keys := []string{"pgdown", "pgup"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		benchKey(m, keys[i%len(keys)])
	}
}

// BenchmarkAppShellTypingLatency feeds one composer key and renders the frame,
// which is the latency a user feels while typing. The composer is reset every
// 32 keys so the textarea does not grow without bound; the amortized reset cost
// is negligible next to the frame.
func BenchmarkAppShellTypingLatency(b *testing.B) {
	m := newShellModel(b, shellOptions{Configure: true, Width: 100, Height: 30})
	seedShell(b, m, shellSeed{Blocks: 2000, Queue: 3, Issues: 2, Roster: 20})
	m.SetComposer("")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		if i%32 == 0 {
			m.SetComposer("")
		}
		_, _ = m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
		benchSinkString = m.View().Content
	}
}

// BenchmarkAppShellTool10kVisible scrolls to the expanded 10k-line tool and
// renders warm frames. Recent work caches the sanitized output and the styled
// body, so this is the steady-state cost of reading a large tool result.
func BenchmarkAppShellTool10kVisible(b *testing.B) {
	m := newShellModel(b, shellOptions{Configure: true, Width: 100, Height: 30})
	fixture := seedShell(b, m, shellSeed{Blocks: 2000, Queue: 3, Issues: 2, Roster: 20})
	if fixture.bigTool == nil {
		b.Fatal("no 10k tool in the fixture")
	}
	m.Viewport().Select(fixture.bigTool)
	if !m.Viewport().Reveal(fixture.bigTool) {
		b.Fatal("could not reveal the 10k tool")
	}
	m.View()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		benchSinkString = m.View().Content
	}
}
