package bench_test

// Short smoke coverage for every benchmark path added in this file set. These
// are panic/contract canaries, not performance assertions; they stay well under
// the default test timeout and start no kernel, network or desktop service.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/configsource"
	"github.com/fredrir/dot-agents/internal/luaconfig"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

func TestBenchAppShellSmoke(t *testing.T) {
	m := newShellModel(t, shellOptions{Width: 100, Height: 30, Configure: true})
	fixture := seedShell(t, m, shellSeed{
		Blocks: 200, BigToolLines: 200, Queue: 3, Issues: 2, Roster: 20, Search: "needle",
	})
	benchFrameHeight(t, m, 30)
	if fixture.bigTool == nil {
		t.Fatal("fixture has no big tool")
	}
	m.SetComposer("")
	for range 3 {
		_, _ = m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
		_ = m.View()
	}
	m.Viewport().Select(fixture.bigTool)
	if !m.Viewport().Reveal(fixture.bigTool) {
		t.Fatal("could not reveal the big tool")
	}
	m.View()

	modal := &countingModal{title: "smoke", lines: []string{"a", "b", "c", "d"}}
	m.PushModal(modal)
	m.View()
	if modal.renders < 1 || modal.renders > 2 {
		t.Fatalf("modal rendered %d times in one frame, want 1 (after perf-modal) or 2 (current)", modal.renders)
	}
	t.Logf("modal renders per fitting frame: %d", modal.renders)
}

func TestBenchAppDialogsSmoke(t *testing.T) {
	for _, tc := range benchDialogCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			m := newShellModel(t, tc.opts)
			seed := tc.seed
			seed.Blocks = 200
			seed.BigToolLines = 200
			seedShell(t, m, seed)
			tc.open(m)
			m.View()
			if got := m.Snapshot().ModalTitle; got != tc.title {
				t.Fatalf("dialog opened as %q, want %q", got, tc.title)
			}
			benchFrameHeight(t, m, tc.opts.Height)
			benchCloseModals(m)
			tc.open(m)
			m.View()
			if got := m.Snapshot().ModalTitle; got != tc.title {
				t.Fatalf("dialog reopened as %q, want %q", got, tc.title)
			}
		})
	}
}

func TestBenchAppSearchSmoke(t *testing.T) {
	m := newShellModel(t, shellOptions{Width: 100, Height: 30, Configure: true})
	seedShell(t, m, shellSeed{Blocks: 200, BigToolLines: 200, Queue: 2, Roster: 5})
	benchKey(m, "ctrl+f")
	benchType(m, "needle")
	if got := m.Snapshot().ModalTitle; got != "search" {
		t.Fatalf("search modal is %q", got)
	}
	_, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.Snapshot().Context.Highlight == nil {
		t.Fatal("kept search did not install a highlight")
	}
	benchKey(m, "n")
	benchKey(m, "N")
	m.View()
}

func TestBenchPolicySmoke(t *testing.T) {
	policy := agent.Policy{Cwd: benchPolicyCwd, Mode: agent.ModeSmart}
	calls := benchPolicyCalls()[:50]
	allowed, asked, denied := 0, 0, 0
	for i := range calls {
		risk := policy.Assess(calls[i])
		decision := policy.Decide(calls[i])
		if decision.Risk.Class != risk.Class {
			t.Fatalf("decision risk %v != assess risk %v", decision.Risk.Class, risk.Class)
		}
		switch decision.Verdict {
		case agent.VerdictAllow:
			allowed++
		case agent.VerdictAsk:
			asked++
		case agent.VerdictDeny:
			denied++
		}
		if policy.GrantFor(calls[i]).Tool == "" {
			t.Fatalf("empty grant for %s", calls[i].Name)
		}
	}
	if allowed == 0 || asked == 0 {
		t.Fatalf("decision mix allowed=%d asked=%d denied=%d", allowed, asked, denied)
	}
}

func TestBenchLuaSmoke(t *testing.T) {
	if _, err := luaconfig.Interpreter(); err != nil {
		t.Skipf("Lua 5.5 unavailable: %v", err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "minimal.lua")
	if err := os.WriteFile(path, []byte(benchLuaMinimal), 0o600); err != nil {
		t.Fatal(err)
	}
	document, err := luaconfig.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if document.File.Model == "" || len(document.File.Providers) == 0 {
		t.Fatal("minimal Lua config decoded empty")
	}
	example, err := luaconfig.LoadBytes("init.lua", []byte(luaconfig.Example))
	if err != nil {
		t.Fatal(err)
	}
	display := configsource.MergeDisplay(prefs.Defaults(), example.Display, nil, example.Keys)
	if display.Theme == "" {
		t.Fatal("merged display has no theme")
	}
}

func TestBenchPersistenceSmoke(t *testing.T) {
	draft := benchDraftModel(t)
	if err := draft.SaveDraftValue("lead", "hello draft", 1, 2); err != nil {
		t.Fatal(err)
	}
	loaded := benchDraftModel(t)
	loaded.SetDraftDir(draft.DraftDir())
	if err := loaded.LoadDraft("lead"); err != nil {
		t.Fatal(err)
	}
	if loaded.Value() != "hello draft" {
		t.Fatalf("draft round-trip %q", loaded.Value())
	}

	home := t.TempDir()
	items := benchHistoryItems(10)
	benchWriteHistory(t, home, items)
	display := prefs.Defaults()
	display.Theme = prefs.ThemeDark
	display.ReducedMotion = true
	model := app.New(context.Background(), app.Deps{
		Catalog: models.New(config.File{}, nil), Layout: paths.Layout{Home: home},
		Cwd: "/work/project", Version: "bench", Prefs: &display,
	})
	defer model.Shutdown(context.Background())
	if got := len(model.PromptHistory()); got != len(items) {
		t.Fatalf("loaded %d history entries, want %d", got, len(items))
	}
}

func TestBenchFTSSmoke(t *testing.T) {
	db := benchOpenFTSStore(t, 2)
	ctx := context.Background()
	common, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "streamed", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1000 || len(common) != 50 {
		t.Fatalf("common search hits=%d total=%d", len(common), total)
	}
	rare, total, err := db.SearchTranscripts(ctx, store.SearchQuery{Text: "needlemarker", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if total == 0 || len(rare) == 0 {
		t.Fatal("rare search returned no hits")
	}
}

func TestBenchCompactionSmoke(t *testing.T) {
	a := benchCompactAgent(t)
	estimate := a.ContextEstimate()
	if estimate.Tokens <= 0 || estimate.Window <= 0 {
		t.Fatalf("empty estimate: %+v", estimate)
	}
	if warm := a.ContextEstimate(); warm.Tokens != estimate.Tokens {
		t.Fatalf("warm estimate changed from %d to %d", estimate.Tokens, warm.Tokens)
	}
	info, err := a.Compact(context.Background())
	if err != nil {
		if errors.Is(err, agent.ErrNothingToCompact) {
			t.Skip("history has no older prefix to compact")
		}
		t.Fatal(err)
	}
	if info.Summarized <= 0 || info.FirstKept <= 0 {
		t.Fatalf("compaction selected nothing: %+v", info)
	}
	if undone, err := a.UndoCompaction(context.Background()); err != nil || !undone {
		t.Fatalf("undo compaction: undone=%v err=%v", undone, err)
	}
}
