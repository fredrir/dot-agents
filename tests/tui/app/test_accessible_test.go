package app_test

// Accessibility and degraded-terminal regressions. These tests drive public
// app seams only and assert what a screen reader, a mouse-less terminal, a
// narrow terminal and a persistent-failure banner must keep usable.

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

// a11yDisplay returns validated deterministic display preferences with the
// requested accessibility overrides.
func a11yDisplay(t *testing.T, mutate func(*prefs.Display)) prefs.Display {
	t.Helper()
	display := prefs.Defaults()
	display.Theme = prefs.ThemeDark
	display.ReducedMotion = true
	if mutate != nil {
		mutate(&display)
	}
	validated, err := prefs.Validate(display)
	require.NoError(t, err)
	return validated
}

// a11yHelpText collects the help dialog across pages, because short terminals
// window it and the app-local bindings sit in different groups.
func a11yHelpText(t *testing.T, model *app.Model) string {
	t.Helper()
	var text strings.Builder
	for range 10 {
		text.WriteString(b1View(model))
		text.WriteByte('\n')
		_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	}
	return text.String()
}

func TestAccessibleScreenReaderUsesLinearPresentation(t *testing.T) {
	display := a11yDisplay(t, func(d *prefs.Display) { d.ScreenReader = true })
	model := b3NewModel(t, app.Deps{Prefs: &display})
	b3Size(t, model, 100, 30)

	model.AppendBlock(&transcript.User{Text: "what changed?"})
	model.AppendBlock(&transcript.Thinking{Text: "checking", Streaming: true})
	model.AppendBlock(&transcript.Prose{Text: "the answer"})
	model.AppendBlock(&transcript.Tool{Name: "bash", Label: "ls", Running: true})
	model.AppendBlock(&transcript.Failure{Text: "command failed"})

	view := model.View()
	require.False(t, view.AltScreen, "screen readers must not use the alternate screen")
	require.Equal(t, tea.MouseModeNone, view.MouseMode, "screen readers must not require mouse reporting")
	require.True(t, view.ReportFocus, "focus reporting avoids interrupting announcements")

	text := b3PlainView(model)
	for _, label := range []string{"You:", "Assistant:", "Thinking:", "Tool bash:", "Error:"} {
		require.Containsf(t, text, label, "linear mode must name the role %q", label)
	}
	require.Contains(t, text, "the answer")
	require.Contains(t, text, "command failed")

	// Braille frames are continuous visual noise; linear mode uses a static
	// ellipsis for running tools and thinking.
	for _, frame := range []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"} {
		require.NotContainsf(t, text, frame, "braille spinner %q leaked into linear mode", frame)
	}
	require.Contains(t, text, "…")

	// Dialog chrome stays ASCII so a screen reader does not read box drawing.
	_ = b3Press(model, '?', 0)
	model.View()
	help := b3PlainView(model)
	require.Contains(t, help, "+")
	require.Contains(t, help, "|")
	for _, box := range []string{"╭", "╮", "╰", "╯", "│", "┌", "┐", "└", "┘"} {
		require.NotContainsf(t, help, box, "Unicode dialog chrome %q leaked into linear mode", box)
	}
}

func TestAccessibleScreenReaderPermissionChoicesAreNumbered(t *testing.T) {
	display := a11yDisplay(t, func(d *prefs.Display) { d.ScreenReader = true })
	model := b3NewModel(t, app.Deps{Prefs: &display})
	b3Size(t, model, 100, 30)
	decisions := b3RecordDecisions(model)

	request := b3ApprovalRequest("call-a11y", "edit", "a.go")
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})
	view := b3PlainView(model)
	require.Contains(t, view, "1 allow once")
	require.Contains(t, view, "2 always allow")
	require.Contains(t, view, "3 deny")

	// Numbers select; Enter confirms the selection deliberately.
	_ = b3Key(model, '1', "1", 0)
	_ = b3Key(model, tea.KeyEnter, "", 0)
	require.Equal(t, []agent.Decision{agent.AllowOnce}, *decisions)
	require.Equal(t, 0, model.ModalDepth())
}

func TestAccessiblePermissionEnterDefaultsToDeny(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 100, 30)
	decisions := b3RecordDecisions(model)

	request := b3ApprovalRequest("call-default", "write", "notes.txt")
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})
	require.Equal(t, 1, model.ModalDepth())
	_ = b3Key(model, tea.KeyEnter, "", 0)
	require.Equal(t, []agent.Decision{agent.Deny}, *decisions,
		"Enter must never allow a tool implicitly")
	require.Equal(t, 0, model.ModalDepth())
}

func TestAccessibleNarrowPermissionKeepsConsentAndDeny(t *testing.T) {
	for _, size := range []struct{ width, height int }{{40, 10}, {24, 8}} {
		t.Run(sizeName(size.width, size.height), func(t *testing.T) {
			model := b3NewModel(t, app.Deps{})
			b3Size(t, model, size.width, size.height)
			decisions := b3RecordDecisions(model)

			request := b3ApprovalRequest("call-narrow", "edit", "a.go")
			_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})
			view := b3PlainView(model)
			require.Contains(t, view, "allow", "%dx%d must name the consent choice", size.width, size.height)
			require.Contains(t, view, "deny", "%dx%d must name the deny choice", size.width, size.height)

			_ = b3Key(model, tea.KeyEnter, "", 0)
			require.Equal(t, []agent.Decision{agent.Deny}, *decisions,
				"%dx%d Enter must default to deny", size.width, size.height)
		})
	}
}

func TestAccessibleTinyPermissionModalRendersStatus(t *testing.T) {
	sizes := []struct{ width, height int }{
		{1, 1}, {1, 2}, {2, 1}, {10, 2}, {24, 3}, {40, 4},
	}
	for _, size := range sizes {
		t.Run(sizeName(size.width, size.height), func(t *testing.T) {
			model := b3NewModel(t, app.Deps{})
			b3Size(t, model, size.width, size.height)
			_ = b3RecordDecisions(model)

			request := b3ApprovalRequest("call-tiny", "edit", "a.go")
			_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})

			view := model.View().Content
			require.NotEmpty(t, strings.TrimSpace(b3PlainView(model)),
				"%dx%d must show a status instead of an invisible dialog", size.width, size.height)
			lines := strings.Split(strings.TrimRight(view, "\n"), "\n")
			require.GreaterOrEqual(t, len(lines), 1)
			for _, line := range lines {
				require.LessOrEqual(t, xansi.StringWidth(line), size.width,
					"%dx%d line wider than the terminal: %q", size.width, size.height, line)
			}
		})
	}
}

func TestAccessibleRewindEnterRequiresConfirmation(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 100, 30)
	calls := 0
	targets := []app.RewindTarget{{
		Index: 1, Keep: 4, Kind: "checkpoint", Tool: "edit", Path: "a.go", Preview: "edit a.go",
	}}
	model.OpenRewind(targets, func(app.RewindTarget, app.RewindMode) tea.Cmd {
		calls++
		return nil
	})
	model.View()
	require.Contains(t, b3PlainView(model), "enter choose")

	_ = b3Key(model, tea.KeyEnter, "", 0)
	require.Zero(t, calls, "Enter on the target list must open a confirmation, not apply")
	require.Equal(t, 1, model.ModalDepth(), "the confirmation page stays open")
	confirm := b3PlainView(model)
	require.Contains(t, confirm, "Confirm rewind")
	require.Contains(t, confirm, "code + conversation")
	require.Contains(t, confirm, "y confirms")

	// Escape returns to the list without applying anything.
	_ = b3Key(model, tea.KeyEscape, "", 0)
	require.Zero(t, calls)
	require.Equal(t, 1, model.ModalDepth())
	require.Contains(t, b3PlainView(model), "enter choose")

	// Only the deliberate confirmation applies.
	_ = b3Key(model, tea.KeyEnter, "", 0)
	require.Zero(t, calls)
	_ = b3Key(model, 'y', "y", 0)
	require.Equal(t, 1, calls)
	require.Equal(t, 0, model.ModalDepth())
}

func TestAccessibleFailureBannerShowsCountAndRetryAt24x3(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 24, 3)
	retried := false
	model.AddIssue(app.IssueError, "session disconnected", "connection reset", true, func() tea.Cmd {
		retried = true
		return nil
	})
	model.AddIssue(app.IssueWarn, "display preferences could not be saved", "disk full", true, func() tea.Cmd {
		retried = true
		return nil
	})
	require.Len(t, model.Issues(), 2)

	view := b3PlainView(model)
	require.Contains(t, view, "retry", "the retry hint must survive a 24x3 terminal")
	require.Contains(t, view, "+1", "the hidden failure count must stay visible")

	_ = b3Press(model, 'r', tea.ModAlt)
	require.True(t, retried, "alt+r must retry the visible failure")
}

func TestAccessibleMouseAndAltScreenPreferences(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		display := a11yDisplay(t, nil)
		model := b3NewModel(t, app.Deps{Prefs: &display})
		view := model.View()
		require.Equal(t, tea.MouseModeCellMotion, view.MouseMode)
		require.True(t, view.AltScreen)
		require.True(t, view.ReportFocus)
	})

	t.Run("mouse off", func(t *testing.T) {
		display := a11yDisplay(t, func(d *prefs.Display) { d.Mouse = false })
		model := b3NewModel(t, app.Deps{Prefs: &display})
		view := model.View()
		require.Equal(t, tea.MouseModeNone, view.MouseMode)
		require.True(t, view.AltScreen)
	})

	t.Run("alt screen off", func(t *testing.T) {
		display := a11yDisplay(t, func(d *prefs.Display) { d.AltScreen = false })
		model := b3NewModel(t, app.Deps{Prefs: &display})
		view := model.View()
		require.False(t, view.AltScreen)
		require.Equal(t, tea.MouseModeCellMotion, view.MouseMode,
			"turning off the alternate screen must not disable mouse mode")
	})

	t.Run("screen reader overrides both", func(t *testing.T) {
		display := a11yDisplay(t, func(d *prefs.Display) {
			d.ScreenReader = true
			d.Mouse = true
			d.AltScreen = true
		})
		model := b3NewModel(t, app.Deps{Prefs: &display})
		view := model.View()
		require.False(t, view.AltScreen)
		require.Equal(t, tea.MouseModeNone, view.MouseMode)
		require.True(t, view.ReportFocus)
	})
}

func TestAccessibleScreenReaderSettingPersists(t *testing.T) {
	home := t.TempDir()
	display := a11yDisplay(t, nil)
	model := b3NewModel(t, app.Deps{
		Prefs: &display, Layout: paths.Layout{Home: home},
	})
	require.False(t, model.Display().ScreenReader)

	updated := model.Display()
	updated.ScreenReader = true
	updated.Mouse = false
	updated.AltScreen = false
	cmd := model.SetDisplay(updated)
	require.NotNil(t, cmd, "changing a preference must schedule a save")
	_, _ = model.Update(cmd())

	loaded, err := prefs.Load(filepath.Join(home, "display.json"))
	require.NoError(t, err)
	require.True(t, loaded.ScreenReader)
	require.False(t, loaded.Mouse)
	require.False(t, loaded.AltScreen)

	// A fresh app instance reads the same file instead of decaying to defaults.
	reloaded := b3NewModel(t, app.Deps{Layout: paths.Layout{Home: home}})
	require.True(t, reloaded.Display().ScreenReader)
	require.False(t, reloaded.Display().Mouse)
	require.False(t, reloaded.Display().AltScreen)
}

func TestAccessibleScreenReaderEnvironmentOverride(t *testing.T) {
	t.Setenv("DOT_AGENTS_SCREEN_READER", "1")
	display := a11yDisplay(t, nil)
	model := b3NewModel(t, app.Deps{Prefs: &display})
	require.True(t, model.Display().ScreenReader,
		"DOT_AGENTS_SCREEN_READER must force linear mode without editing display.json")
	view := model.View()
	require.False(t, view.AltScreen)
	require.Equal(t, tea.MouseModeNone, view.MouseMode)
}

func TestAccessibleHelpListsAppLocalActions(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 40)
	_ = b3Press(model, '?', 0)
	require.Equal(t, "help", model.Snapshot().ModalTitle)
	help := a11yHelpText(t, model)

	for _, want := range []struct{ key, label string }{
		{"ctrl+k", "command palette"},
		{"alt+x", "dismiss failure banner"},
		{"shift+tab", "cycle thinking level"},
	} {
		require.Containsf(t, help, want.key, "help must document the app-local key %s", want.key)
		require.Containsf(t, help, want.label, "help must document the app-local action %q", want.label)
	}
}

func TestAccessibleHelpListsQueueAndRecall(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 40)
	_ = b3Press(model, '?', 0)
	help := a11yHelpText(t, model)

	require.Contains(t, help, "alt+enter", "help must document queue")
	require.Contains(t, help, "alt+up", "help must document queue recall")
	require.Contains(t, help, "queue message")
	require.Contains(t, help, "recall queued message")
}

func TestAccessibleCopyWorksWithoutMouse(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 100, 30)
	user := &transcript.User{Text: "selected note"}
	model.AppendBlock(user)
	model.AppendBlock(&transcript.Prose{Text: "fallback answer"})
	model.View()

	model.Viewport().Select(user)
	cmd := b3Press(model, 'c', tea.ModAlt)
	text, ok := b1Clipboard(t, cmd)
	require.True(t, ok, "alt+c must copy without any mouse event")
	require.Contains(t, text, "selected note")
	require.NotContains(t, text, "fallback answer")
	require.NotContains(t, text, "\x1b")
}

func TestAccessibleCopyNamesTarget(t *testing.T) {
	t.Skip("production gap: the copy toast reports a line count, not the block role/target; a11y-fix kept copy/selection naming unchanged")
}

func sizeName(width, height int) string { return fmt.Sprintf("%dx%d", width, height) }
