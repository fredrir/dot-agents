package bench_test

// Dialog open/render benchmarks. Each case builds a real dialog through the
// same public seams a key press or feature event uses, then measures a warm
// frame and a close+reopen+frame cycle. Realistic content is seeded for every
// dialog: a 2,000-block transcript, a 40-conversation store, a 50-agent roster,
// a 30-row timeline, a large edit approval and 50 rewind targets.

import (
	"fmt"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
)

type benchDialogCase struct {
	name  string
	title string
	opts  shellOptions
	seed  shellSeed
	open  func(*app.Model)
}

func benchSessionsStore(tb testing.TB) *store.Store {
	tb.Helper()
	db, err := store.Open(tb.Context(), filepath.Join(tb.TempDir(), "state.db"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = db.Close() })
	benchConversations(tb, db, 40)
	return db
}

func benchDialogCases(tb testing.TB) []benchDialogCase {
	tb.Helper()
	base := shellSeed{Blocks: 2000, Queue: 3, Issues: 2, Roster: 20}
	configured := shellOptions{Width: 100, Height: 30, Configure: true}
	searchTyped := false
	permissionSeq := 0
	return []benchDialogCase{
		{
			name: "help", title: "help", opts: configured, seed: base,
			open: func(m *app.Model) { benchKey(m, "?") },
		},
		{
			name: "search", title: "search", opts: configured, seed: base,
			open: func(m *app.Model) {
				benchKey(m, "ctrl+f")
				if !searchTyped {
					benchType(m, "needle")
					searchTyped = true
				}
			},
		},
		{
			name: "settings", title: "Settings", opts: configured, seed: base,
			open: func(m *app.Model) { benchKey(m, "ctrl+,") },
		},
		{
			name: "onboarding", title: "Model setup",
			opts: shellOptions{Width: 100, Height: 30}, seed: base,
			open: func(m *app.Model) { benchKey(m, "ctrl+,") },
		},
		{
			name: "sessions", title: "Sessions",
			opts: shellOptions{Width: 100, Height: 30, Configure: true, Store: benchSessionsStore(tb)},
			seed: base,
			open: func(m *app.Model) { benchDrain(m, benchKey(m, "alt+s")) },
		},
		{
			name: "agents", title: "Agents", opts: configured, seed: base,
			open: func(m *app.Model) { benchKey(m, "ctrl+g") },
		},
		{
			name: "timeline", title: "Timeline", opts: configured,
			seed: shellSeed{Blocks: 2000, Queue: 3, Issues: 2, Roster: 20, Timeline: 30},
			open: func(m *app.Model) { benchKey(m, "ctrl+y") },
		},
		{
			name: "permissions", title: "Permission needed", opts: configured, seed: base,
			open: func(m *app.Model) {
				for _, request := range m.PendingPermissions() {
					req := request
					m.FeatureEvent(agent.Event{
						Kind: agent.EventApprovalResolved, Approval: &req, Decision: agent.Deny,
					})
				}
				benchCloseModals(m)
				permissionSeq++
				request := benchApprovalRequest(fmt.Sprintf("call-%d", permissionSeq))
				m.FeatureEvent(agent.Event{
					Kind: agent.EventApprovalRequested, Approval: &request,
				})
			},
		},
		{
			name: "rewind", title: "Rewind", opts: configured, seed: base,
			open: func(m *app.Model) {
				m.OpenRewind(benchRewindTargets(50), func(app.RewindTarget, app.RewindMode) tea.Cmd { return nil })
			},
		},
		{
			name: "output", title: "bash seq 1 10000", opts: configured, seed: base,
			open: func(m *app.Model) { benchKey(m, "ctrl+x") },
		},
	}
}

// BenchmarkAppShellDialogs measures every dialog twice: a warm frame while it
// is open, and the full close+reopen+frame cycle. The open cycle includes the
// dialog's own work (search recompute, store page load, output viewer layout).
func BenchmarkAppShellDialogs(b *testing.B) {
	for _, tc := range benchDialogCases(b) {
		b.Run(tc.name, func(b *testing.B) {
			m := newShellModel(b, tc.opts)
			seedShell(b, m, tc.seed)
			tc.open(m)
			m.View()
			if got := m.Snapshot().ModalTitle; got != tc.title {
				b.Fatalf("dialog %q opened as %q", tc.title, got)
			}
			b.Run("render", func(b *testing.B) {
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					benchSinkString = m.View().Content
				}
			})
			b.Run("open", func(b *testing.B) {
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					benchCloseModals(m)
					tc.open(m)
					benchSinkString = m.View().Content
				}
			})
		})
	}
}

// countingModal is a synthetic overlay used to observe how many times the shell
// lays a dialog out per frame. Its content fits the box, which is the path the
// real help/search/settings dialogs take.
type countingModal struct {
	lines   []string
	renders int
	title   string
}

func (c *countingModal) Kind() overlay.Kind { return overlay.Center }

func (c *countingModal) Title() string { return c.title }

func (c *countingModal) Handle(tea.Msg) (overlay.Event, tea.Cmd, bool) {
	return overlay.Event{}, nil, false
}

func (c *countingModal) Render(env overlay.Env) []string {
	c.renders++
	if env.Height <= 0 || env.Height >= len(c.lines) {
		return c.lines
	}
	return c.lines[:env.Height]
}

func (c *countingModal) Footer(overlay.Env) string { return "bench" }

func (c *countingModal) Cursor(overlay.Env) (overlay.Cursor, bool) { return overlay.Cursor{}, false }

// BenchmarkAppShellModalRendersPerFrame reports how many Render calls one
// dialog frame costs. The current shell renders a fitting dialog twice: once to
// discover its height and once at that height. When perf-modal lands and the
// second pass disappears this benchmark drops to one render/frame.
func BenchmarkAppShellModalRendersPerFrame(b *testing.B) {
	m := newShellModel(b, shellOptions{Width: 100, Height: 30, Configure: true})
	seedShell(b, m, shellSeed{Blocks: 2000, Queue: 3, Issues: 2, Roster: 20})
	modal := &countingModal{title: "bench", lines: []string{
		"first row", "second row", "third row", "fourth row",
		"fifth row", "sixth row", "seventh row", "eighth row",
	}}
	m.PushModal(modal)
	m.View()
	b.ReportAllocs()
	b.ResetTimer()
	total := 0
	for b.Loop() {
		modal.renders = 0
		benchSinkString = m.View().Content
		total += modal.renders
	}
	b.ReportMetric(float64(total)/float64(b.N), "renders/frame")
}
