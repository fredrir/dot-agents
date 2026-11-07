package app_test

// Shared helpers for the Phase C tests. Everything is prefixed c so it cannot
// collide with the b1/b2/b3/e2e files in this package.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tools"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

func cNewModel(t *testing.T, deps app.Deps) *app.Model {
	t.Helper()
	if deps.Cwd == "" {
		deps.Cwd = t.TempDir()
	}
	if deps.Catalog == nil {
		deps.Catalog = models.New(config.File{}, nil)
	}
	if deps.Layout.Home == "" {
		deps.Layout = paths.Layout{Home: t.TempDir()}
	}
	if deps.Prefs == nil {
		display := prefs.Defaults()
		display.ReducedMotion = true
		deps.Prefs = &display
	}
	model := app.New(t.Context(), deps)
	t.Cleanup(func() { model.Shutdown(t.Context()) })
	return model
}

func cSize(t *testing.T, model *app.Model, width, height int) {
	t.Helper()
	_, _ = model.Update(tea.WindowSizeMsg{Width: width, Height: height})
}

func cView(model *app.Model) string { return xansi.Strip(model.View().Content) }

func cType(t *testing.T, model *app.Model, text string) tea.Cmd {
	t.Helper()
	var last tea.Cmd
	for _, r := range text {
		code := r
		if r == ' ' {
			code = tea.KeySpace
		}
		_, last = model.Update(tea.KeyPressMsg{Code: code, Text: string(r)})
	}
	return last
}

func cEnter(t *testing.T, model *app.Model) tea.Cmd {
	t.Helper()
	_, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return cmd
}

func cKey(model *app.Model, code rune, mod tea.KeyMod) tea.Cmd {
	_, cmd := model.Update(tea.KeyPressMsg{Code: code, Mod: mod})
	return cmd
}

// cExecTree runs a command and every Batch member, collecting the messages.
// The command functions are lazy, so this is the only place a test waits.
func cExecTree(cmd tea.Cmd) []tea.Msg {
	var out []tea.Msg
	var run func(tea.Cmd)
	run = func(next tea.Cmd) {
		if next == nil {
			return
		}
		msg := next()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, inner := range batch {
				run(inner)
			}
			return
		}
		if msg != nil {
			out = append(out, msg)
		}
	}
	run(cmd)
	return out
}

// cApply feeds messages back to the model and runs draft/history writes that
// the shell schedules from message handlers. Animation is disabled in c models.
func cApply(t *testing.T, model *app.Model, msgs []tea.Msg) {
	t.Helper()
	var queue []tea.Msg
	queue = append(queue, msgs...)
	for len(queue) > 0 {
		msg := queue[0]
		queue = queue[1:]
		_, next := model.Update(msg)
		name := fmt.Sprintf("%T", msg)
		if next == nil {
			continue
		}
		if strings.Contains(name, "draftTickMsg") || strings.Contains(name, "draftSavedMsg") ||
			strings.Contains(name, "promptHistorySavedMsg") {
			queue = append(queue, cExecTree(next)...)
		}
	}
}

// fakeHost is the minimal agent kernel used to bind a real agent queue to the
// app without opening a session.
type cHost struct {
	mu          sync.Mutex
	transcripts map[string][]llm.Message
}

func newCHost() *cHost { return &cHost{transcripts: map[string][]llm.Message{}} }

func (h *cHost) CallTool(context.Context, agent.ToolCall) (tools.Result, error) {
	return tools.Result{Text: "ok"}, nil
}
func (h *cHost) WaitInbox(context.Context) error { return nil }
func (h *cHost) PullInbox(context.Context) ([]agent.InboxMessage, error) {
	return nil, nil
}
func (h *cHost) AckInbox(context.Context, []int64) error { return nil }
func (h *cHost) ReadTranscript(_ context.Context, session string) ([]llm.Message, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]llm.Message(nil), h.transcripts[session]...), nil
}

func (h *cHost) AppendTranscript(_ context.Context, session string, messages ...llm.Message) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.transcripts[session] = append(h.transcripts[session], messages...)
	return nil
}
func (h *cHost) RecordRequest(context.Context, []byte, []agent.ContextFile) error { return nil }
func (h *cHost) RecordUsage(context.Context, llm.Usage, int64) error              { return nil }
func (h *cHost) ReportActivity(context.Context, bool) error                       { return nil }

type cModels struct{}

func (cModels) Resolve(string) (llm.Model, error) {
	return llm.Model{Ref: "fake/model", ID: "model", Name: "Fake", ContextWindow: 128000}, nil
}

func cAgent(t *testing.T) *agent.Agent {
	t.Helper()
	fake, err := agent.New(context.Background(), agent.Options{
		Host: newCHost(), Models: cModels{}, Session: "test", Cwd: t.TempDir(),
		Root: true, Attachment: agent.Attachment{Name: "lead"},
	})
	require.NoError(t, err)
	return fake
}

func cBoundModel(t *testing.T, deps app.Deps) (*app.Model, *agent.Agent) {
	t.Helper()
	model := cNewModel(t, deps)
	fake := cAgent(t)
	model.BindAgentForTest("team", fake)
	cSize(t, model, 100, 24)
	return model, fake
}

func cQueuedTexts(t *testing.T, fake *agent.Agent) []string {
	t.Helper()
	var texts []string
	for _, message := range fake.Queued() {
		if message.Origin == llm.OriginTyped {
			texts = append(texts, message.Text())
		}
	}
	return texts
}

func cSubmitText(t *testing.T, model *app.Model, text string) tea.Cmd {
	t.Helper()
	model.SetComposer(text)
	return cEnter(t, model)
}

func cWait(t *testing.T, ch <-chan []tea.Msg, budget time.Duration) []tea.Msg {
	t.Helper()
	select {
	case msgs := <-ch:
		return msgs
	case <-time.After(budget):
		t.Fatal("timed out waiting for a command result")
		return nil
	}
}
