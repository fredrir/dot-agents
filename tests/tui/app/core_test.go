package app_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
	"github.com/fredrir/dot-agents/internal/tui/ui"
)

func emptyCatalog() *models.Catalog {
	return models.New(config.File{}, nil)
}

func modelCatalog() *models.Catalog {
	return models.New(config.File{
		Model: "p/m",
		Providers: map[string]config.Provider{
			"p": {
				API: config.APICompletions, BaseURL: "https://example.test/v1",
				Models: []config.Model{{ID: "m", Name: "GPT", ContextWindow: 128000}},
			},
		},
	}, nil)
}

func newTestModel(t *testing.T, deps app.Deps) *app.Model {
	t.Helper()
	if deps.Cwd == "" {
		deps.Cwd = t.TempDir()
	}
	if deps.Catalog == nil {
		deps.Catalog = emptyCatalog()
	}
	if deps.Layout.Home == "" {
		deps.Layout = paths.Layout{Home: t.TempDir()}
	}
	model := app.New(t.Context(), deps)
	t.Cleanup(func() { model.Shutdown(t.Context()) })
	return model
}

func plainView(model *app.Model) string {
	return xansi.Strip(model.View().Content)
}

func contentLines(view string) []string {
	return strings.Split(strings.TrimRight(view, "\n"), "\n")
}

func TestLayoutRowsStayInBounds(t *testing.T) {
	sizes := []struct{ width, height int }{
		{100, 24}, {40, 10}, {24, 8},
	}
	for _, size := range sizes {
		model := newTestModel(t, app.Deps{})
		model.AddIssue(app.IssueWarn, "warning one", "detail", true, nil)
		model.AddIssue(app.IssueError, "error two", "", true, nil)
		_, _ = model.Update(tea.WindowSizeMsg{Width: size.width, Height: size.height})
		layout := model.Layout()

		require.LessOrEqual(t, layout.Column.Max.X, size.width)
		require.Equal(t, 0, layout.Column.Min.Y)
		require.Equal(t, size.height, layout.Column.Dy())
		require.Equal(t, layout.Column.Min.X, layout.Body.Min.X)
		require.Equal(t, layout.Column.Max.X, layout.Body.Max.X)
		require.Equal(t, 1, layout.Footer.Dy())
		require.GreaterOrEqual(t, layout.Composer.Dy(), 1)
		require.GreaterOrEqual(t, layout.Column.Dx(), 1)

		rows := []ui.Rect{
			layout.Body, layout.Failures, layout.Activity, layout.RuleTop,
			layout.Composer, layout.RuleBottom, layout.Footer,
		}
		total, y := 0, 0
		for _, row := range rows {
			require.Equal(t, y, row.Min.Y, "%dx%d: rows stack without gaps", size.width, size.height)
			require.Equal(t, layout.Column.Min.X, row.Min.X)
			require.Equal(t, layout.Column.Max.X, row.Max.X)
			y += row.Dy()
			total += row.Dy()
		}
		require.Equal(t, size.height, total)
		require.LessOrEqual(t, layout.Failures.Dy(), 3)

		lines := contentLines(model.View().Content)
		require.Len(t, lines, size.height, "%dx%d: one rendered line per row", size.width, size.height)
		for _, line := range lines {
			require.LessOrEqual(t, xansi.StringWidth(line), size.width)
		}
	}
}

// recordModal records every message the shell routes to it.
type recordModal struct {
	kind    overlay.Kind
	lines   []string
	msgs    []tea.Msg
	env     overlay.Env
	onInput func(tea.Msg) (overlay.Event, bool)
}

func (m *recordModal) Kind() overlay.Kind { return m.kind }
func (m *recordModal) Title() string      { return "record" }
func (m *recordModal) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	m.msgs = append(m.msgs, msg)
	if m.onInput != nil {
		event, handled := m.onInput(msg)
		return event, nil, handled
	}
	return overlay.Event{}, nil, true
}

func (m *recordModal) Render(env overlay.Env) []string {
	m.env = env
	return m.lines
}
func (m *recordModal) Footer(overlay.Env) string { return "footer hint" }
func (m *recordModal) Cursor(overlay.Env) (overlay.Cursor, bool) {
	return overlay.Cursor{}, false
}

func TestModalCapturesPasteAndTyping(t *testing.T) {
	model := newTestModel(t, app.Deps{})
	_, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	model.SetComposer("draft")
	modal := &recordModal{lines: []string{"one", "two", "three"}}
	model.PushModal(modal)
	model.View()
	require.Equal(t, 1, model.ModalDepth())

	_, _ = model.Update(tea.PasteMsg{Content: "secret paste"})
	require.Equal(t, "draft", model.Composer(), "paste must never reach the composer")
	require.IsType(t, tea.PasteMsg{}, modal.msgs[len(modal.msgs)-1])

	_, _ = model.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	require.Equal(t, "draft", model.Composer(), "typing must never reach the composer")
	require.IsType(t, tea.KeyPressMsg{}, modal.msgs[len(modal.msgs)-1])

	model.PopModal()
	require.Equal(t, "draft", model.Composer(), "closing restores the composer draft")
	_, _ = model.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	require.Equal(t, "drafty", model.Composer())
}

func TestModalClickIsTranslatedToContent(t *testing.T) {
	model := newTestModel(t, app.Deps{})
	_, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	modal := &recordModal{lines: []string{"one", "two", "three"}}
	model.PushModal(modal)
	model.View()

	snapshot := model.Snapshot()
	require.False(t, snapshot.ModalContent.Empty())
	x := snapshot.ModalContent.Min.X + 2
	y := snapshot.ModalContent.Min.Y + 1
	_, _ = model.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})

	require.Len(t, modal.msgs, 1)
	click, ok := modal.msgs[0].(tea.MouseClickMsg)
	require.True(t, ok)
	require.Equal(t, 2, click.X)
	require.Equal(t, 1, click.Y)

	_, _ = model.Update(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
	wheel, ok := modal.msgs[1].(tea.MouseWheelMsg)
	require.True(t, ok)
	require.Equal(t, 2, wheel.X)
	require.Equal(t, 1, wheel.Y)
}

func TestModalCloseEventRestoresFocus(t *testing.T) {
	model := newTestModel(t, app.Deps{})
	_, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	modal := &recordModal{
		lines: []string{"one", "two"},
		onInput: func(msg tea.Msg) (overlay.Event, bool) {
			if press, ok := msg.(tea.KeyPressMsg); ok && press.String() == "esc" {
				return overlay.Close(), true
			}
			return overlay.Event{}, true
		},
	}
	model.PushModal(modal)
	model.View()
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, 0, model.ModalDepth())
}

func TestWelcomeReportsConfiguredAndUnconfigured(t *testing.T) {
	t.Run("unconfigured", func(t *testing.T) {
		model := newTestModel(t, app.Deps{Catalog: emptyCatalog()})
		_, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
		status := model.WelcomeStatus()
		require.False(t, status.Configured)
		require.NotEmpty(t, status.Problem)
		view := plainView(model)
		require.Contains(t, view, "No model configured")
		require.NotContains(t, view, "starting")
	})

	t.Run("configured", func(t *testing.T) {
		model := newTestModel(t, app.Deps{Catalog: modelCatalog(), Model: "p/m", Thinking: "high"})
		_, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
		status := model.WelcomeStatus()
		require.True(t, status.Configured)
		require.Equal(t, "GPT", status.Model)
		require.Equal(t, "p", status.Provider)
		require.Equal(t, "high", status.Thinking)
		require.Equal(t, 1, status.Providers)
		require.Equal(t, 1, status.Models)
		require.NotContains(t, status.Problem, "No model configured")
	})
}

func TestFailurePersistsRetriesAndDismisses(t *testing.T) {
	model := newTestModel(t, app.Deps{})
	_, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	retried := false
	id := model.AddIssue(app.IssueError, "boom goes the kernel", "connection reset", true, func() tea.Cmd {
		retried = true
		return nil
	})
	require.Len(t, model.Issues(), 1)
	require.Contains(t, plainView(model), "boom goes the kernel")

	_, _ = model.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	require.Len(t, model.Issues(), 1, "failures survive layout and stream events")
	require.Contains(t, plainView(model), "boom goes the kernel")

	model.RetryLatestIssue()
	require.True(t, retried, "retry runs the stored callback")
	require.Len(t, model.Issues(), 1, "a failed retry keeps the issue visible")

	_, _ = model.Update(tea.KeyPressMsg{Code: 'x', Mod: tea.ModAlt})
	require.Empty(t, model.Issues(), "alt+x dismisses the latest issue")
	require.NotContains(t, plainView(model), "boom goes the kernel")

	model.AddIssue(app.IssueError, "again", "", true, nil)
	model.DismissIssue(id)
	require.Len(t, model.Issues(), 1)
	model.DismissIssue(model.Issues()[0].ID)
	require.Empty(t, model.Issues())
}

func TestRecipientDraftsArePreserved(t *testing.T) {
	model := newTestModel(t, app.Deps{})
	model.SetComposer("root draft")

	model.SetRecipient("helper")
	require.Equal(t, "helper", model.Recipient())
	require.Empty(t, model.Composer())

	model.SetComposer("child draft")
	model.SetRecipient("lead")
	require.Equal(t, "lead", model.Recipient())
	require.Equal(t, "root draft", model.Composer())

	drafts := model.Drafts()
	require.Equal(t, "root draft", drafts["lead"])
	require.Equal(t, "child draft", drafts["helper"])
}

func TestInvalidKeybindingsWarnAndFallBack(t *testing.T) {
	display := prefs.Defaults()
	display.Keybindings = map[string][]string{"send": {"bogus+key"}}
	model := newTestModel(t, app.Deps{Prefs: &display, Layout: paths.Layout{Home: t.TempDir()}})

	require.Equal(t, "enter", model.KeyHint(keymap.Send))
	require.NotEmpty(t, model.Issues())
	warned := false
	for _, issue := range model.Issues() {
		if issue.Kind == app.IssueWarn && strings.Contains(issue.Text, "keybindings") {
			warned = true
		}
	}
	require.True(t, warned, "invalid keybindings produce a visible warning")
}

func TestValidKeybindingsAreUsed(t *testing.T) {
	display := prefs.Defaults()
	display.Keybindings = map[string][]string{"send": {"ctrl+enter"}}
	model := newTestModel(t, app.Deps{Prefs: &display, Layout: paths.Layout{Home: t.TempDir()}})
	require.Equal(t, "ctrl+enter", model.KeyHint(keymap.Send))
	for _, issue := range model.Issues() {
		require.NotContains(t, issue.Text, "keybindings")
	}
}

func TestCompactAndReducedMotionReachTheTranscript(t *testing.T) {
	display := prefs.Defaults()
	display.Width = 108
	display.Compact = true
	display.ReducedMotion = true
	model := newTestModel(t, app.Deps{Prefs: &display})
	_, _ = model.Update(tea.WindowSizeMsg{Width: 200, Height: 30})

	snapshot := model.Snapshot()
	require.True(t, snapshot.Compact)
	require.True(t, snapshot.ReducedMotion)
	require.Equal(t, 0, snapshot.Frame)
	require.Equal(t, 108, snapshot.ColumnWidth)
	require.Equal(t, 108, snapshot.Context.Width)
	require.True(t, snapshot.Context.Compact)
	require.Equal(t, 0, snapshot.Context.Frame)
}

func TestFooterIsStableAcrossSizes(t *testing.T) {
	model := newTestModel(t, app.Deps{
		Catalog: modelCatalog(), Model: "p/m", Thinking: "high",
		Usage: llm.Usage{Input: 1000, Output: 200},
	})
	for _, size := range []struct{ width, height int }{{100, 24}, {40, 10}} {
		_, _ = model.Update(tea.WindowSizeMsg{Width: size.width, Height: size.height})
		lines := contentLines(plainView(model))
		footer := lines[len(lines)-1]
		require.Contains(t, footer, "GPT", "%dx%d footer keeps the model", size.width, size.height)
		require.Contains(t, footer, "high", "%dx%d footer keeps thinking", size.width, size.height)
		require.NotContains(t, footer, "notify on", "notification state is not permanent chrome")
		require.NotContains(t, footer, "notify off")
	}
	_, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	lines := contentLines(plainView(model))
	require.NotContains(t, lines[len(lines)-1], "1k / 128k", "the context meter stays hidden below 80%")
}

func TestSlashOpensCommandsWithoutTyping(t *testing.T) {
	model := newTestModel(t, app.Deps{})
	_, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	_, _ = model.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	require.Equal(t, 1, model.ModalDepth())
	require.Empty(t, model.Composer())
	require.Equal(t, "commands", model.Snapshot().ModalTitle)
	model.PopModal()

	model.SetComposer("hi")
	_, _ = model.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	require.Equal(t, "hi?", model.Composer(), "? types when the composer is not empty")
	require.Equal(t, 0, model.ModalDepth())
}

func TestCommandPaletteRunsAndCloses(t *testing.T) {
	model := newTestModel(t, app.Deps{})
	_, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	_, _ = model.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	require.Equal(t, 1, model.ModalDepth())

	for _, r := range "plan" {
		_, _ = model.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	// "plan" uniquely matches the /plan command in the palette.
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 0, model.ModalDepth(), "picking a command closes the palette")
	require.Equal(t, app.ModePlan, model.Snapshot().Mode)
	require.Empty(t, model.Composer())
}

func TestDecliningModalStillBlocksComposer(t *testing.T) {
	model := newTestModel(t, app.Deps{})
	_, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	model.SetComposer("draft")
	modal := &recordModal{
		lines: []string{"one"},
		onInput: func(tea.Msg) (overlay.Event, bool) {
			return overlay.Event{}, false
		},
	}
	model.PushModal(modal)
	model.View()
	_, _ = model.Update(tea.PasteMsg{Content: "leak"})
	_, _ = model.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	require.Equal(t, "draft", model.Composer())
	require.Equal(t, 1, model.ModalDepth())
}

type asyncProbeMsg struct{ value string }

func TestAsyncMessagesReachActiveModal(t *testing.T) {
	model := newTestModel(t, app.Deps{})
	_, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	modal := &recordModal{lines: []string{"one"}}
	model.PushModal(modal)
	_, _ = model.Update(asyncProbeMsg{value: "probe result"})
	require.Len(t, modal.msgs, 1)
	probe, ok := modal.msgs[0].(asyncProbeMsg)
	require.True(t, ok)
	require.Equal(t, "probe result", probe.value)
}
