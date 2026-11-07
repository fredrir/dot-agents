package app_test

// End-to-end interaction harness for the TUI shell.
//
// Everything in these files is prefixed e2e so it cannot collide with the
// other feature test files that share package app_test. The harness drives the
// public app seams only (New/Deps/Init/Update/View, AppendBlock/Feed,
// AddIssue, modals, Snapshot/Layout/WelcomeStatus, SetDisplay/KeyHint) and
// never starts a live kernel, network request or session.
//
// Golden files live in testdata/golden and are compared after a deterministic
// normalization: ANSI is stripped, the test's temp paths are replaced, clock
// times and durations become tokens, and remaining digit runs become "#".
// Regenerate them with:
//
//	E2E_UPDATE_GOLDEN=1 go test ./tests/tui/app -run TestE2EGolden
//
// The tests never sleep; frames are driven by explicit Update calls and
// ReducedMotion keeps spinners static.

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

const (
	e2eWidth  = 100
	e2eHeight = 30
)

// e2eUpdateEnv makes the golden helper write instead of compare.
const e2eUpdateEnv = "E2E_UPDATE_GOLDEN"

type e2eOptions struct {
	Catalog    *models.Catalog
	Model      string
	Thinking   string
	Dark       *bool // nil means dark
	Display    *prefs.Display
	Store      *store.Store
	Cwd        string
	Team       string
	Version    string
	Usage      llm.Usage
	ConfigPath string
	ConfigErr  error
	Composer   string
}

type e2eHarness struct {
	t *testing.T

	Model      *app.Model
	Cwd        string
	Home       string
	ConfigPath string
	Width      int
	Height     int
	Dark       bool
}

// e2eNew builds a deterministic model. It does not call Init unless asked to,
// so no session command is ever executed.
func e2eNew(t *testing.T, opts e2eOptions) *e2eHarness {
	t.Helper()
	cwd := opts.Cwd
	if cwd == "" {
		// A stable display path keeps welcome/session goldens deterministic.
		// Tests that need a real conversation project pass one explicitly.
		cwd = "/work/project"
	}
	home := t.TempDir()
	configPath := opts.ConfigPath
	if configPath == "" {
		configPath = filepath.Join(cwd, "settings.json")
	}
	dark := true
	if opts.Dark != nil {
		dark = *opts.Dark
	}

	display := prefs.Defaults()
	if opts.Display != nil {
		display = *opts.Display
	}
	if display.Theme == "" || display.Theme == prefs.ThemeAuto {
		if dark {
			display.Theme = prefs.ThemeDark
		} else {
			display.Theme = prefs.ThemeLight
		}
	}
	// Determinism: no animation ticker, stable spinner frame.
	display.ReducedMotion = true
	normalized, err := prefs.Validate(display)
	require.NoError(t, err, "e2e harness display preferences must validate")

	catalog := opts.Catalog
	if catalog == nil {
		catalog = e2eEmptyCatalog()
	}
	version := opts.Version
	if version == "" {
		version = "test"
	}
	model := app.New(t.Context(), app.Deps{
		Store:      opts.Store,
		Catalog:    catalog,
		Layout:     paths.Layout{Home: home},
		Cwd:        cwd,
		ConfigDir:  e2eFilepathDir(configPath),
		ConfigPath: configPath,
		Team:       opts.Team,
		Model:      opts.Model,
		Thinking:   opts.Thinking,
		Version:    version,
		Prefs:      &normalized,
		ConfigErr:  opts.ConfigErr,
		Usage:      opts.Usage,
	})
	t.Cleanup(func() { model.Shutdown(context.WithoutCancel(t.Context())) })
	model.SetComposer(opts.Composer)

	h := &e2eHarness{
		t: t, Model: model, Cwd: cwd, Home: home, ConfigPath: configPath,
		Width: e2eWidth, Height: e2eHeight, Dark: dark,
	}
	h.Size(e2eWidth, e2eHeight)
	return h
}

func e2eFilepathDir(path string) string {
	if path == "" {
		return ""
	}
	return filepath.Dir(path)
}

func e2eEmptyCatalog() *models.Catalog {
	return models.New(config.File{}, nil)
}

// e2eCatalog is a configured one-provider catalog with a known display name.
func e2eCatalog() *models.Catalog {
	return models.New(config.File{
		Model: "p/m",
		Providers: map[string]config.Provider{
			"p": {
				API: config.APICompletions, BaseURL: "https://example.test/v1",
				Models: []config.Model{{
					ID: "m", Name: "GPT", ContextWindow: 128000,
				}},
			},
		},
	}, nil)
}

func e2eBool(value bool) *bool { return &value }

// ClickBlock clicks the first visible row that draws block.
func (h *e2eHarness) ClickBlock(block transcript.Block) {
	h.t.Helper()
	h.Model.View()
	body := h.Model.Layout().Body
	row := -1
	for y := 0; y < body.Dy(); y++ {
		if h.Model.Viewport().At(y) == block {
			row = y
			break
		}
	}
	require.NotEqual(h.t, -1, row, "block is not visible in the transcript")
	_, _ = h.Model.Update(tea.MouseClickMsg{
		X: body.Min.X + 2, Y: body.Min.Y + row, Button: tea.MouseLeft,
	})
}

// CursorInModal reports whether the rendered cursor is inside the focused
// dialog's content rect.
func (h *e2eHarness) CursorInModal() bool {
	h.t.Helper()
	view := h.Model.View()
	if view.Cursor == nil {
		return false
	}
	content := h.Model.Snapshot().ModalContent
	if content.Empty() {
		return false
	}
	x, y := view.Cursor.X, view.Cursor.Y
	return x >= content.Min.X && x < content.Max.X && y >= content.Min.Y && y < content.Max.Y
}

// Cursor returns the rendered terminal cursor, if any.
func (h *e2eHarness) Cursor() *tea.Cursor { return h.Model.View().Cursor }

// Size applies a terminal size and renders once so modal geometry is current.
func (h *e2eHarness) Size(width, height int) {
	h.t.Helper()
	h.Width, h.Height = width, height
	_, _ = h.Model.Update(tea.WindowSizeMsg{Width: width, Height: height})
	h.Model.View()
}

// RawView returns the current frame with ANSI codes intact.
func (h *e2eHarness) RawView() string {
	h.t.Helper()
	return h.Model.View().Content
}

// View returns the current frame with ANSI codes stripped.
func (h *e2eHarness) View() string {
	h.t.Helper()
	return xansi.Strip(h.Model.View().Content)
}

// Lines splits the stripped frame, keeping blank rows.
func (h *e2eHarness) Lines() []string {
	h.t.Helper()
	view := h.View()
	if view == "" {
		return nil
	}
	return strings.Split(strings.TrimRight(view, "\n"), "\n")
}

// Key sends one key press, named like tea.KeyPressMsg.String().
func (h *e2eHarness) Key(name string) tea.Cmd {
	h.t.Helper()
	_, cmd := h.Model.Update(e2eKey(name))
	return cmd
}

// Type types plain text into the focused surface, one key at a time.
func (h *e2eHarness) Type(text string) {
	h.t.Helper()
	for _, r := range text {
		code := r
		msg := tea.KeyPressMsg{Code: code, Text: string(r)}
		if r == ' ' {
			msg = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		}
		_, _ = h.Model.Update(msg)
	}
}

// Paste sends a bracketed paste.
func (h *e2eHarness) Paste(text string) {
	h.t.Helper()
	_, _ = h.Model.Update(tea.PasteMsg{Content: text})
}

// Drain runs a command tree and feeds the resulting messages back. It is only
// used for commands known to be synchronous/offline: toasts, preference
// writes and session-browser page loads. Callers must never pass the session
// open command or the animation ticker.
func (h *e2eHarness) Drain(cmd tea.Cmd) {
	h.t.Helper()
	e2eDrain(h.t, h.Model, cmd)
}

func e2eDrain(t *testing.T, model *app.Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	msg := cmd()
	if msg == nil {
		return
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, inner := range batch {
			e2eDrain(t, model, inner)
		}
		return
	}
	_, _ = model.Update(msg)
}

// e2eKey parses the key names the tests use into deterministic key messages.
func e2eKey(name string) tea.KeyPressMsg {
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
			panic("e2e: unknown modifier " + raw + " in key " + name)
		}
	}
	switch key {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter, Mod: mod}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape, Mod: mod}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: mod}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " ", Mod: mod}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp, Mod: mod}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown, Mod: mod}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft, Mod: mod}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight, Mod: mod}
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome, Mod: mod}
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd, Mod: mod}
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp, Mod: mod}
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown, Mod: mod}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: mod}
	default:
		runes := []rune(key)
		msg := tea.KeyPressMsg{Code: runes[0], Mod: mod}
		if mod == 0 {
			msg.Text = key
		}
		return msg
	}
}

// RequireModal asserts a dialog is focused and renders the title. A missing
// feature fails loudly instead of being skipped.
func (h *e2eHarness) RequireModal(title string) app.Snapshot {
	h.t.Helper()
	h.Model.View() // geometry is computed while drawing
	snapshot := h.Model.Snapshot()
	require.Equal(h.t, 1, snapshot.Modals,
		"dialog %q unavailable: expected one open dialog, got %d (title %q)", title, snapshot.Modals, snapshot.ModalTitle)
	require.Equal(h.t, title, snapshot.ModalTitle, "dialog %q unavailable: focused dialog is %q", title, snapshot.ModalTitle)
	return snapshot
}

// RequireFrameShape checks the exact row count and the column budget.
func (h *e2eHarness) RequireFrameShape() {
	h.t.Helper()
	lines := h.Lines()
	require.Len(h.t, lines, h.Height, "frame must render exactly one line per terminal row")
	for i, line := range lines {
		require.LessOrEqual(h.t, xansi.StringWidth(line), h.Width, "line %d is wider than %d cells: %q", i, h.Width, line)
	}
}

var (
	e2eClockPattern    = regexp.MustCompile(`\b\d{1,2}:\d{2}(?::\d{2})?\b`)
	e2eDurationPattern = regexp.MustCompile(`\b\d+(?:\.\d+)?(?:ns|µs|ms|s|m|h)(?:\d+(?:\.\d+)?[ms])?\b`)
	e2eDigitsPattern   = regexp.MustCompile(`\d+`)
)

// Normalize produces the deterministic golden form of a frame.
func (h *e2eHarness) Normalize(view string) string {
	h.t.Helper()
	view = xansi.Strip(view)
	for _, path := range []struct{ actual, token string }{
		{h.ConfigPath, "<config>"},
		{h.Cwd, "<cwd>"},
		{h.Home, "<home>"},
	} {
		if path.actual != "" {
			view = strings.ReplaceAll(view, path.actual, path.token)
		}
	}
	view = e2eClockPattern.ReplaceAllString(view, "<time>")
	view = e2eDurationPattern.ReplaceAllString(view, "<dur>")
	view = e2eDigitsPattern.ReplaceAllString(view, "#")

	lines := strings.Split(strings.TrimRight(view, "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return strings.Join(lines, "\n")
}

// Golden compares the normalized frame with testdata/golden/<name>.golden.
func (h *e2eHarness) Golden(name string) {
	h.t.Helper()
	h.RequireFrameShape()
	got := h.Normalize(h.RawView())
	path := filepath.Join("testdata", "golden", name+".golden")
	if os.Getenv(e2eUpdateEnv) == "1" {
		require.NoError(h.t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(h.t, os.WriteFile(path, []byte(got+"\n"), 0o644))
		return
	}
	want, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		h.t.Fatalf("golden %s is missing; regenerate with %s=1 go test ./tests/tui/app -run TestE2EGolden", path, e2eUpdateEnv)
	}
	require.NoError(h.t, err)
	require.Equal(h.t, string(want), got+"\n", "golden %s changed", path)
}

// e2eEditDiff is a small unified diff that the diff renderer understands.
const e2eEditDiff = "edited internal/tui/diff/diff.go (2 replacements)\n\n" +
	"--- internal/tui/diff/diff.go\n" +
	"+++ internal/tui/diff/diff.go\n" +
	"@@ -10,3 +10,4 @@ func Parse(text string) File {\n" +
	" \tone\n" +
	"-\told\n" +
	"+\tnew\n" +
	"+\textra\n" +
	" \tlast\n"

// SeedTranscript fills the root feed with every block state the golden and
// interaction tests care about. display.Thinking and display.Tools should be
// on for the full-body golden; closed blocks override per block.
func (h *e2eHarness) SeedTranscript() {
	h.t.Helper()
	feed := h.Model.Feed()

	// User, prose and a streamed thinking block become committed blocks.
	feed.Commit(llm.UserText(llm.OriginTyped, "", "summarize the repository"))
	feed.Thinking(0, "weigh the tradeoffs before editing")
	feed.Text(1, "Here is **prose** with `inline code`.\n\n- first item\n- second item")
	feed.ToolCall(2, llm.Part{Kind: llm.PartToolCall, ID: "call-live", Name: "bash", Label: "go test ./..."})
	feed.Commit(llm.Message{
		Role: llm.RoleAssistant,
		Parts: []llm.Part{
			{Kind: llm.PartThinking, Text: "weigh the tradeoffs before editing"},
			{Kind: llm.PartText, Text: "Here is **prose** with `inline code`.\n\n- first item\n- second item"},
			{Kind: llm.PartToolCall, ID: "call-live", Name: "bash", Label: "go test ./..."},
		},
	})

	feed.Append(&transcript.Thinking{
		Text: "collapsed reasoning stays hidden", Took: 2 * time.Second, Open: e2eBool(false),
	})
	feed.Append(&transcript.Tool{
		Name: "read", Label: "internal/tui/app/app.go", Summary: "47 lines",
		Output: "package app\n\nfunc New() *Model { return nil }",
	})
	feed.Append(&transcript.Tool{
		Name: "bash", Label: "make build", Summary: "exit status 1", Failed: true,
		Output: "# github.com/fredrir/dot-agents\ninternal/tui/app/view.go:42: undefined: boom",
	})
	feed.Append(&transcript.Tool{
		Name: "subagent", Label: "helper", Summary: "aborted", Failed: true,
		Output: "partial work was rolled back",
	})
	feed.Append(&transcript.Tool{
		Name: "edit", Label: "internal/tui/diff/diff.go", Summary: "edited", Output: e2eEditDiff,
	})
	feed.Append(&transcript.Notice{Sender: "helper", Text: "delegation finished with **two** files changed"})
	feed.Append(&transcript.Notice{Text: "notice: the session was restored", Quiet: true})
	feed.Append(&transcript.Failure{Text: "kernel connection lost: EOF"})
	feed.Queue("queued follow-up message")

	h.Model.View()
}

// SeedAgents publishes a deterministic team roster.
func (h *e2eHarness) SeedAgents() {
	h.t.Helper()
	started := time.Now().Add(-90 * time.Second)
	view := func(name, status, task string, tokens int64) client.AgentView {
		return client.AgentView{
			ID: name + "-id", Name: name, Parent: "lead", Depth: 1,
			Status: status, Description: task, Session: name + "-session",
			StartedAt: started, ContextTokens: tokens, Turns: 2, ToolCalls: 3,
		}
	}
	h.Model.FeatureTeam([]client.TeamUpdate{{Agents: []client.AgentView{
		{ID: "lead-id", Name: "lead", Depth: 0, Status: "running", Description: "root"},
		view("helper", "running", "refactor the parser", 12000),
		view("reviewer", "idle", "review the diff", 4000),
	}}})
	h.Model.View()
}

// SeedTimeline records one of each common timeline entry and renders once.
// Delegation and result come from the team hook; permission and message rows
// come from the feature event hook.
func (h *e2eHarness) SeedTimeline() {
	h.t.Helper()
	h.Model.FeatureTeam([]client.TeamUpdate{{
		Agents: []client.AgentView{e2eAgentView("helper", 1, "running")},
	}})
	h.Model.FeatureTeam([]client.TeamUpdate{{
		Agents: []client.AgentView{e2eAgentView("helper", 1, "idle")},
	}})
	approval := &agent.ApprovalRequest{CallID: "c1", Tool: "edit", Label: "internal/x.go"}
	h.Model.FeatureEvent(agent.Event{
		Kind: agent.EventApprovalRequested, Approval: approval,
	})
	// The approval request opens the permission dialog; close it so the
	// timeline test only exercises the timeline.
	for h.Model.ModalDepth() > 0 {
		h.Model.PopModal()
	}
	h.Model.FeatureEvent(agent.Event{
		Kind: agent.EventApprovalResolved, Approval: approval,
		Decision: agent.AllowOnce,
	})
	h.Model.FeatureEvent(agent.Event{
		Kind:    agent.EventMessage,
		Message: llm.UserText(llm.OriginMessage, "helper", "the parser refactor is ready"),
	})
	h.Model.FeatureEvent(agent.Event{
		Kind: agent.EventMessage,
		Message: llm.Message{
			Role: llm.RoleAssistant, Error: "write failed: permission denied",
		},
	})
	h.Model.View()
}

// e2eSeedSessions writes three deterministic conversations into a temp store.
func e2eSeedSessions(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "state.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	e2eSeedConversation(t, db, "c01", "/work/alpha", "Alpha", "opening alpha", 1000)
	e2eSeedConversation(t, db, "c02", "/work/beta", "Beta", "opening beta", 2000)
	e2eSeedConversation(t, db, "c03", "/work/alpha", "Gamma", "opening gamma", 3000)
	return db
}

func e2eSeedConversation(t *testing.T, db *store.Store, id, cwd, name, text string, updated int64) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, db.Tx(ctx, func(q *storedb.Queries) error {
		if err := q.UpsertTeam(ctx, storedb.UpsertTeamParams{ID: id, Cwd: cwd, Now: updated}); err != nil {
			return err
		}
		if name != "" {
			if err := q.RenameTeam(ctx, storedb.RenameTeamParams{ID: id, Name: name}); err != nil {
				return err
			}
		}
		agentID := "a-" + id
		if err := q.InsertAgent(ctx, storedb.InsertAgentParams{
			ID: agentID, TeamID: id, Name: "lead", Path: "", Description: "root",
			Depth: 0, Mode: "root", Status: "idle", Cwd: cwd, Now: updated,
		}); err != nil {
			return err
		}
		return q.AppendTranscript(ctx, storedb.AppendTranscriptParams{
			SessionID: id, Seq: 1, TeamID: id, AgentID: agentID,
			Role: "user", Origin: "", Body: e2eUserBody(text), Now: updated,
		})
	}))
}

func e2eUserBody(text string) string {
	return `{"role":"user","parts":[{"kind":"text","text":"` + text + `"}]}`
}

// e2eAgentView builds a roster row.
func e2eAgentView(name string, depth int32, status string) client.AgentView {
	return client.AgentView{
		ID: name + "-id", Name: name, Parent: "lead", Depth: depth,
		Status: status, Description: name + " task", Session: name + "-session",
	}
}
