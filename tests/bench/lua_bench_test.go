package bench_test

// Lua configuration loading and display merging. luaconfig.Load spawns the
// reference Lua 5.5 interpreter for every call, so these numbers include
// interpreter startup, evaluation, JSON decoding and validation.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fredrir/dot-agents/internal/configsource"
	"github.com/fredrir/dot-agents/internal/luaconfig"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

const benchLuaMinimal = `return {
  model = "ntnu/deepseek-ai/DeepSeek-V4.1-Flash",
  thinking = "high",
  providers = {
    ntnu = {
      api = "openai-responses",
      baseUrl = "https://llm.example.com/v1",
      apiKey = "$NTNU_KEY",
      headers = { ["X-Test"] = "yes" },
      compat = { reasoningContent = true },
      models = {
        { id = "deepseek-ai/DeepSeek-V4.1-Flash", name = "DeepSeek", contextWindow = 699050, thinking = { "low", "high" } },
      },
    },
  },
}`

func benchRequireLua(tb testing.TB) {
	tb.Helper()
	if _, err := luaconfig.Interpreter(); err != nil {
		tb.Skipf("Lua 5.5 unavailable: %v", err)
	}
}

// BenchmarkLuaConfigLoad measures a full Load from disk for the minimal and
// canonical example configurations. Both include interpreter startup.
func BenchmarkLuaConfigLoad(b *testing.B) {
	benchRequireLua(b)
	dir := b.TempDir()
	minimal := filepath.Join(dir, "minimal.lua")
	example := filepath.Join(dir, "init.lua")
	if err := os.WriteFile(minimal, []byte(benchLuaMinimal), 0o600); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(example, []byte(luaconfig.Example), 0o600); err != nil {
		b.Fatal(err)
	}
	cases := []struct {
		name string
		path string
	}{
		{name: "minimal", path: minimal},
		{name: "example", path: example},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				document, err := luaconfig.Load(tc.path)
				if err != nil {
					b.Fatal(err)
				}
				benchSinkInt = len(document.File.Providers)
				if document.File.Model == "" {
					b.Fatal("empty model")
				}
			}
		})
	}
}

// BenchmarkLuaConfigLoadBytes measures the same evaluation from memory, which
// isolates the file read from interpreter startup.
func BenchmarkLuaConfigLoadBytes(b *testing.B) {
	benchRequireLua(b)
	source := []byte(luaconfig.Example)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		document, err := luaconfig.LoadBytes("init.lua", source)
		if err != nil {
			b.Fatal(err)
		}
		benchSinkInt = len(document.File.Providers)
	}
}

// BenchmarkConfigsourceMergeDisplay1000 merges the base, Lua and saved display
// layers (plus keymap overrides) 1,000 times per operation. The display is
// merged once at startup, so the per-merge target is sub-millisecond.
func BenchmarkConfigsourceMergeDisplay1000(b *testing.B) {
	lua := prefs.Display{
		Theme: prefs.ThemeLight, Width: 120, Compact: true, ReducedMotion: true,
		Thinking: true, Tools: true, Notifications: true,
		Keybindings: map[string][]string{
			"send": {"ctrl+enter"}, "help": {"?", "h"}, "search": {"ctrl+f"},
		},
	}
	saved := prefs.Display{
		Theme: prefs.ThemeDark, Width: 100, Thinking: true, Tools: true,
		Notifications: true,
		Keybindings:   map[string][]string{"send": {"enter"}},
	}
	keys := map[string][]string{
		"help": {"?"}, "newline": {"shift+enter"}, "sessions": {"alt+s"},
	}
	base := prefs.Defaults()
	const merges = 1000
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for i := 0; i < merges; i++ {
			merged := configsource.MergeDisplay(base, &lua, &saved, keys)
			benchSinkInt = merged.Width
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*merges), "ns/merge")
}
