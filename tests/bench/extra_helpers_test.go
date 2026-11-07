package bench_test

// Helpers for the app-shell, dialog, policy, Lua, persistence and FTS
// benchmarks added after the TUI/agent feature work. Everything here uses
// public seams only (app.New/Update/View plus the Feature* test hooks) and
// never starts a kernel, network request or session.

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
	"github.com/fredrir/dot-agents/internal/tools"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

const (
	benchShellWidth  = 100
	benchShellHeight = 30
)

// shellOptions configures one deterministic TUI shell. The zero value is a
// configured, dark, attached shell with no transcript.
type shellOptions struct {
	Width     int
	Height    int
	Configure bool
	Theme     string
	Compact   bool
	Store     *store.Store
	Display   *prefs.Display
	Home      string
	Cwd       string
	Bind      *bool
}

func (o shellOptions) bind() bool { return o.Bind == nil || *o.Bind }

// benchHost is the minimal agent kernel used to attach a real agent queue to
// the shell. It never runs a turn and never touches the network.
type benchHost struct {
	mu          sync.Mutex
	transcripts map[string][]llm.Message
}

func newBenchHost() *benchHost {
	return &benchHost{transcripts: map[string][]llm.Message{}}
}

func (h *benchHost) CallTool(context.Context, agent.ToolCall) (tools.Result, error) {
	return tools.Result{Text: "ok"}, nil
}
func (h *benchHost) WaitInbox(context.Context) error { return nil }
func (h *benchHost) PullInbox(context.Context) ([]agent.InboxMessage, error) {
	return nil, nil
}
func (h *benchHost) AckInbox(context.Context, []int64) error { return nil }
func (h *benchHost) ReadTranscript(_ context.Context, session string) ([]llm.Message, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]llm.Message(nil), h.transcripts[session]...), nil
}

func (h *benchHost) AppendTranscript(_ context.Context, session string, messages ...llm.Message) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.transcripts[session] = append(h.transcripts[session], messages...)
	return nil
}
func (h *benchHost) RecordRequest(context.Context, []byte, []agent.ContextFile) error { return nil }
func (h *benchHost) RecordUsage(context.Context, llm.Usage, int64) error              { return nil }
func (h *benchHost) ReportActivity(context.Context, bool) error                       { return nil }

type benchModels struct{}

func (benchModels) Resolve(string) (llm.Model, error) {
	return llm.Model{
		Ref: "bench/model", ID: "model", Name: "Bench Model", ContextWindow: 128000,
	}, nil
}

// benchAgent builds a root agent without starting it.
func benchAgent(tb testing.TB) *agent.Agent {
	tb.Helper()
	a, err := agent.New(context.Background(), agent.Options{
		Host: newBenchHost(), Models: benchModels{}, Session: "bench-session",
		Cwd: "/work/project", Root: true, Attachment: agent.Attachment{Name: "lead"},
		Mode: agent.ModeSmart, ReadOnlyWorkers: 1,
	})
	if err != nil {
		tb.Fatal(err)
	}
	return a
}

func benchCatalog() *models.Catalog {
	return models.New(config.File{
		Model: "p/m",
		Providers: map[string]config.Provider{
			"p": {
				API: config.APICompletions, BaseURL: "https://example.test/v1",
				Models: []config.Model{{ID: "m", Name: "Bench Model", ContextWindow: 128000}},
			},
		},
	}, nil)
}

// newShellModel builds the real TUI shell at a fixed size and optionally binds
// a non-running root agent so the composer, queue, drafts and model label work
// without a kernel.
func newShellModel(tb testing.TB, opts shellOptions) *app.Model {
	tb.Helper()
	if opts.Width <= 0 {
		opts.Width = benchShellWidth
	}
	if opts.Height <= 0 {
		opts.Height = benchShellHeight
	}
	if opts.Home == "" {
		opts.Home = tb.TempDir()
	}
	if opts.Cwd == "" {
		opts.Cwd = "/work/project"
	}
	display := prefs.Defaults()
	display.ReducedMotion = true
	display.Thinking = true
	display.Tools = true
	display.Notifications = true
	if opts.Theme != "" {
		display.Theme = opts.Theme
	} else {
		display.Theme = prefs.ThemeDark
	}
	if opts.Compact {
		display.Compact = true
	}
	if opts.Display != nil {
		display = *opts.Display
		display.ReducedMotion = true
	}
	catalog := models.New(config.File{}, nil)
	model := ""
	if opts.Configure {
		catalog = benchCatalog()
		model = "p/m"
	}
	configDir := filepath.Join(opts.Home, "config")
	deps := app.Deps{
		Store: opts.Store, Catalog: catalog, Layout: paths.Layout{Home: opts.Home},
		Cwd: opts.Cwd, ConfigDir: configDir,
		ConfigPath: filepath.Join(configDir, "settings.json"),
		Model:      model, Thinking: "high", Version: "bench", Prefs: &display,
	}
	m := app.New(context.Background(), deps)
	tb.Cleanup(func() { m.Shutdown(context.WithoutCancel(context.Background())) })
	if opts.bind() {
		m.BindAgentForTest("bench-team", benchAgent(tb))
	}
	_, _ = m.Update(tea.WindowSizeMsg{Width: opts.Width, Height: opts.Height})
	m.View()
	return m
}

// shellFixture is one seeded shell plus the blocks used to build it.
type shellFixture struct {
	model   *app.Model
	blocks  []transcript.Block
	bigTool *transcript.Tool
	width   int
	height  int
}

type shellSeed struct {
	Blocks       int
	BigToolLines int
	Queue        int
	Issues       int
	Roster       int
	Search       string
	Timeline     int
}

func (s shellSeed) blocks() int {
	if s.Blocks <= 0 {
		return 2000
	}
	return s.Blocks
}

// seedShell fills the feed with a representative mix: user turns, committed
// prose (some matching "needle"), thinking, finished bash/read/edit tools, one
// 10k-line tool, notices and failures. It then adds queued typed messages,
// persistent issues, a subagent roster with unread results and optionally keeps
// a transcript search active.
func seedShell(tb testing.TB, m *app.Model, seed shellSeed) *shellFixture {
	tb.Helper()
	n := seed.blocks()
	bigLines := seed.BigToolLines
	if bigLines <= 0 {
		bigLines = 10_000
	}
	blocks := make([]transcript.Block, 0, n+seed.Queue+2)
	open := true
	var bigTool *transcript.Tool
	for i := 0; i < n-1; i++ {
		switch i % 7 {
		case 0:
			blocks = append(blocks, &transcript.User{
				Text: fmt.Sprintf("message %d: inspect internal/pkg/%d and report the failing test", i, i%37),
			})
		case 1:
			text := fmt.Sprintf("## Finding %d\n\nA paragraph with **bold**, `code`, and a [link](https://example.test/%d).\n\n- one\n- two\n", i, i)
			if i%5 == 0 {
				text += "\nThe searchable needle appears in this committed prose.\n"
			}
			blocks = append(blocks, &transcript.Prose{Text: text})
		case 2:
			thinkingOpen := i%3 == 0
			blocks = append(blocks, &transcript.Thinking{
				Text: fmt.Sprintf("reasoning %d: compare the options and choose the smaller change", i),
				Took: time.Duration(i%9) * time.Second, Open: &thinkingOpen,
			})
		case 3:
			blocks = append(blocks, &transcript.Tool{
				Name: "bash", Label: fmt.Sprintf("go test ./internal/pkg/%d", i%37),
				Output: benchToolOutput(12, i), Summary: "ok",
			})
		case 4:
			blocks = append(blocks, &transcript.Tool{
				Name: "edit", Label: fmt.Sprintf("internal/pkg/%d/file.go", i%37),
				Output: benchDiffText(8), Summary: "2 replacements",
			})
		case 5:
			blocks = append(blocks, &transcript.Notice{
				Sender: "helper", Text: fmt.Sprintf("notice %d: delegation finished with two files changed", i),
			})
		default:
			if i%29 == 0 {
				blocks = append(blocks, &transcript.Failure{
					Text: fmt.Sprintf("failure %d: kernel connection lost: EOF", i),
				})
			} else {
				blocks = append(blocks, &transcript.Notice{
					Text: fmt.Sprintf("quiet notice %d", i), Quiet: true,
				})
			}
		}
	}
	bigTool = &transcript.Tool{
		Name: "bash", Label: "seq 1 10000", Summary: "10000 lines", Open: &open,
		Output: benchLargeToolOutput(bigLines),
	}
	blocks = append(blocks, bigTool)
	blocks = append(blocks, &transcript.Marker{Text: "benchmark seed complete"})
	for _, block := range blocks {
		m.AppendBlock(block)
	}

	for i := 0; i < seed.Queue; i++ {
		m.SetComposer(fmt.Sprintf("queued follow-up message %d: check the remaining failures", i))
		_, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	for i := 0; i < seed.Issues; i++ {
		m.AddIssue(app.IssueWarn, fmt.Sprintf("benchmark issue %d", i),
			"the provider returned a transient error; retry when the network is back", true, nil)
	}
	if seed.Roster > 0 {
		views := benchAgentViews(seed.Roster)
		m.FeatureTeam([]client.TeamUpdate{{Reset: true, Agents: views}})
		running := append([]client.AgentView(nil), views...)
		for i := range running {
			if running[i].Depth > 0 && i%4 == 1 {
				running[i].Status = "running"
				running[i].CurrentTool = "bash go test"
			}
		}
		m.FeatureTeam([]client.TeamUpdate{{Agents: running}})
		idle := append([]client.AgentView(nil), running...)
		for i := range idle {
			if idle[i].Status == "running" {
				idle[i].Status = "idle"
				idle[i].CurrentTool = ""
			}
		}
		m.FeatureTeam([]client.TeamUpdate{{Agents: idle}})
	}
	if seed.Timeline > 0 {
		for i := 0; i < seed.Timeline; i++ {
			m.FeatureEvent(agent.Event{
				Kind: agent.EventMessage,
				Message: llm.UserText(llm.OriginMessage, "helper",
					fmt.Sprintf("timeline message %d: the parser refactor is ready", i)),
			})
		}
	}
	if seed.Search != "" {
		benchKey(m, "ctrl+f")
		benchType(m, seed.Search)
		_, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	m.View()
	return &shellFixture{model: m, blocks: blocks, bigTool: bigTool, width: benchShellWidth, height: benchShellHeight}
}

func benchKey(m *app.Model, name string) tea.Cmd {
	parts := strings.Split(name, "+")
	key := parts[len(parts)-1]
	var mod tea.KeyMod
	for _, raw := range parts[:len(parts)-1] {
		switch strings.ToLower(raw) {
		case "ctrl":
			mod |= tea.ModCtrl
		case "shift":
			mod |= tea.ModShift
		case "alt":
			mod |= tea.ModAlt
		default:
			panic("bench: unknown modifier " + raw + " in key " + name)
		}
	}
	switch key {
	case "enter":
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: mod})
		return cmd
	case "esc":
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape, Mod: mod})
		return cmd
	case "up":
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyUp, Mod: mod})
		return cmd
	case "down":
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyDown, Mod: mod})
		return cmd
	case "pgup":
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyPgUp, Mod: mod})
		return cmd
	case "pgdown":
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown, Mod: mod})
		return cmd
	case "backspace":
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: mod})
		return cmd
	default:
		runes := []rune(key)
		msg := tea.KeyPressMsg{Code: runes[0], Mod: mod}
		if mod == 0 {
			msg.Text = key
		}
		_, cmd := m.Update(msg)
		return cmd
	}
}

func benchType(m *app.Model, text string) {
	for _, r := range text {
		code := r
		if r == ' ' {
			code = tea.KeySpace
		}
		_, _ = m.Update(tea.KeyPressMsg{Code: code, Text: string(r)})
	}
}

// benchDrain runs a command tree and applies every resulting message. It is
// only used for offline commands (store pages, dialogs, persistence) and never
// for the animation ticker or a session open.
func benchDrain(m *app.Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	if msg == nil {
		return
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, inner := range batch {
			benchDrain(m, inner)
		}
		return
	}
	_, next := m.Update(msg)
	benchDrain(m, next)
}

// benchCloseModals drops every open dialog.
func benchCloseModals(m *app.Model) {
	for m.ModalDepth() > 0 {
		m.PopModal()
	}
}

// benchFrameLines returns the ANSI-stripped frame rows.
func benchFrameLines(m *app.Model) []string {
	content := xansi.Strip(m.View().Content)
	if content == "" {
		return nil
	}
	return strings.Split(strings.TrimRight(content, "\n"), "\n")
}

// benchConversations seeds n conversations with one transcript row each.
func benchConversations(tb testing.TB, db *store.Store, n int) {
	tb.Helper()
	ctx := context.Background()
	err := db.Tx(ctx, func(q *storedb.Queries) error {
		for i := 0; i < n; i++ {
			id := fmt.Sprintf("conv-%03d", i)
			cwd := fmt.Sprintf("/work/project-%02d", i%5)
			now := int64(1000 + i)
			if err := q.UpsertTeam(ctx, storedb.UpsertTeamParams{ID: id, Cwd: cwd, Now: now}); err != nil {
				return err
			}
			if err := q.RenameTeam(ctx, storedb.RenameTeamParams{ID: id, Name: fmt.Sprintf("Conversation %d", i)}); err != nil {
				return err
			}
			agentID := "a-" + id
			if err := q.InsertAgent(ctx, storedb.InsertAgentParams{
				ID: agentID, TeamID: id, Name: "lead", Path: "", Description: "root",
				Depth: 0, Mode: "root", Status: "idle", Cwd: cwd, Now: now,
			}); err != nil {
				return err
			}
			body, err := json.Marshal(map[string]any{
				"role": "user",
				"parts": []map[string]any{{
					"kind": "text",
					"text": fmt.Sprintf("opening prompt %d: refactor the parser and review the diff", i),
				}},
			})
			if err != nil {
				return err
			}
			if err := q.AppendTranscript(ctx, storedb.AppendTranscriptParams{
				SessionID: id, Seq: 1, TeamID: id, AgentID: agentID,
				Role: "user", Origin: "", Body: string(body), Now: now,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
}

// benchApprovalRequest builds the kind of request the agent emits for a
// workspace edit. The preview mirrors approvalPreview's shape without calling
// the unexported generator.
func benchApprovalRequest(callID string) agent.ApprovalRequest {
	var preview strings.Builder
	preview.WriteString("internal/tui/app/view.go\n")
	for i := 0; i < 12; i++ {
		fmt.Fprintf(&preview, "- old line %d with a long explanation of the previous behavior\n", i)
		fmt.Fprintf(&preview, "+ new line %d with the improved behavior and a comment\n", i)
	}
	return agent.ApprovalRequest{
		CallID: callID, Tool: "edit", Label: "internal/tui/app/view.go",
		Arguments: json.RawMessage(`{"path":"internal/tui/app/view.go","old_string":"old","new_string":"new"}`),
		Class:     agent.ToolClassMutating,
		Risk: agent.Risk{
			Class: agent.ToolClassMutating, Reversible: true,
			Reason: "workspace edit",
		},
		Pattern: "internal/tui/app/**", Reversible: true,
		Reason: "workspace edit", Preview: preview.String(),
	}
}

// benchRewindTargets builds a realistic checkpoint/message list.
func benchRewindTargets(n int) []app.RewindTarget {
	targets := make([]app.RewindTarget, 0, n)
	for i := 0; i < n; i++ {
		target := app.RewindTarget{
			Index: i, Keep: i * 2, Kind: "checkpoint", Tool: "edit",
			Path: fmt.Sprintf("internal/pkg/%d/file.go", i),
			At:   time.Unix(1_700_000_000-int64(i)*60, 0),
		}
		if i%3 == 0 {
			target.Kind, target.Index, target.Keep = "message", -1, 0
			target.Preview = fmt.Sprintf("before the refactor %d", i)
		}
		targets = append(targets, target)
	}
	return targets
}

// benchFrameHeight asserts a full-height frame without turning the check into a
// performance threshold.
func benchFrameHeight(tb testing.TB, m *app.Model, height int) {
	tb.Helper()
	lines := benchFrameLines(m)
	if len(lines) != height {
		tb.Fatalf("frame has %d rows, want %d", len(lines), height)
	}
}
