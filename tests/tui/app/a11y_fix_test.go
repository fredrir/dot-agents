package app_test

// Accessibility and safety regressions: approval consent at short heights,
// two-step rewind confirmation, caret clamping, tiny-dialog surfaces, failure
// counts, the linear screen-reader mode and focus-aware notifications.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/notify"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func a11yPermissionRequest(callID, label string) agent.ApprovalRequest {
	return agent.ApprovalRequest{
		CallID: callID, Tool: "edit", Label: label, Class: agent.ToolClassMutating,
		Preview: "edit " + label + "\n- old line\n+ new line",
	}
}

func TestA11yPermissionConsentVisibleAtShortHeights(t *testing.T) {
	for _, size := range []struct{ width, height int }{{40, 10}, {24, 8}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			model := b3NewModel(t, app.Deps{})
			b3Size(t, model, size.width, size.height)
			decisions := b3RecordDecisions(model)
			request := a11yPermissionRequest("consent-"+fmt.Sprint(size.height), "a.go")
			_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})

			view := b3PlainView(model)
			require.Contains(t, view, "allow", "the allow choice must stay visible: %q", view)
			require.Contains(t, view, "deny", "the deny choice must stay visible: %q", view)
			require.Equal(t, 1, model.ModalDepth())

			_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			require.Equal(t, []agent.Decision{agent.Deny}, *decisions, "enter still defaults to deny")
		})
	}
}

func TestA11yPermissionTinySurfaceAnswersAndShowsStatus(t *testing.T) {
	for _, size := range []struct{ width, height int }{{24, 3}, {10, 2}, {1, 1}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			model := b3NewModel(t, app.Deps{})
			b3Size(t, model, size.width, size.height)
			decisions := b3RecordDecisions(model)
			request := a11yPermissionRequest("tiny-"+fmt.Sprint(size.width), "a.go")
			_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})

			view := b3PlainView(model)
			require.NotEmpty(t, strings.TrimSpace(view), "no invisible key trap")
			if size.width >= 10 {
				require.Contains(t, view, "perm", "the pending status names the keys: %q", view)
			}
			require.Equal(t, 1, model.ModalDepth())
			_ = b3Key(model, 'y', "y", 0)
			require.Equal(t, []agent.Decision{agent.AllowOnce}, *decisions)
			require.Equal(t, 0, model.PendingPermissionCount())
		})
	}
}

func TestA11yRewindRequiresConfirmation(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 80, 24)
	targets := []app.RewindTarget{
		{Index: 1, Keep: 4, Kind: "checkpoint", Tool: "edit", Path: "a.go", At: time.Unix(1_700_000_000, 0)},
	}
	var calls []app.RewindMode
	apply := func(_ app.RewindTarget, mode app.RewindMode) tea.Cmd {
		calls = append(calls, mode)
		return nil
	}

	model.OpenRewind(targets, apply)
	require.Contains(t, b3PlainView(model), "enter choose")
	require.NotContains(t, b3PlainView(model), "y confirm")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 1, model.ModalDepth())
	require.Empty(t, calls, "enter on the list must not apply a rewind")
	view := b3PlainView(model)
	require.Contains(t, view, "y confirm")
	require.Contains(t, view, "Irreversible")
	require.Contains(t, view, "files restored")
	require.Contains(t, view, "messages removed")

	_ = b3Key(model, 'y', "y", 0)
	require.Equal(t, []app.RewindMode{app.RewindCodeAndConversation}, calls)
	require.Equal(t, 0, model.ModalDepth())

	model.OpenRewind(targets, apply)
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Len(t, calls, 1, "enter on the list still does not apply")
	_ = b3Key(model, 'y', "y", 0)
	require.Equal(t, []app.RewindMode{app.RewindCodeAndConversation, app.RewindCodeAndConversation}, calls)

	calls = nil
	model.OpenRewind(targets, apply)
	_ = b3Key(model, 'c', "c", 0)
	require.Equal(t, 1, model.ModalDepth())
	_ = b3Key(model, 'c', "c", 0)
	require.Equal(t, []app.RewindMode{app.RewindConversationOnly}, calls, "c on the confirm page confirms conversation-only")

	calls = nil
	model.OpenRewind(targets, apply)
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, 1, model.ModalDepth(), "esc on the confirm page returns to the list")
	require.Empty(t, calls)
}

func TestA11yComposerCursorStaysInside(t *testing.T) {
	draft := strings.Join([]string{"one", "two", "three", "four", "five", "six"}, "\n")
	for _, size := range []struct{ width, height int }{{24, 8}, {20, 8}, {1, 3}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			model := b3NewModel(t, app.Deps{})
			b3Size(t, model, size.width, size.height)
			model.SetComposer(draft)
			view := model.View()
			layout := model.Layout()
			cursor := view.Cursor
			if cursor == nil {
				return
			}
			require.GreaterOrEqual(t, cursor.X, 0)
			require.GreaterOrEqual(t, cursor.Y, 0)
			require.Less(t, cursor.X, size.width)
			require.Less(t, cursor.Y, size.height)
			require.False(t, layout.Composer.Empty(), "a visible caret needs a composer row")
			require.GreaterOrEqual(t, cursor.X, layout.Composer.Min.X)
			require.Less(t, cursor.X, layout.Composer.Max.X)
			require.GreaterOrEqual(t, cursor.Y, layout.Composer.Min.Y)
			require.Less(t, cursor.Y, layout.Composer.Max.Y)
		})
	}

	// With no composer row the caret is hidden rather than drawn outside.
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 1, 1)
	model.SetComposer("hello")
	require.Nil(t, model.View().Cursor)
}

func TestA11yTinyModalAlwaysDrawsASurface(t *testing.T) {
	for _, size := range []struct{ width, height int }{{40, 4}, {10, 2}, {1, 1}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			model := b3NewModel(t, app.Deps{})
			b3Size(t, model, size.width, size.height)
			model.PushModal(&recordModal{lines: []string{"hidden content"}})
			view := model.View()
			require.NotEmpty(t, strings.TrimSpace(xansi.Strip(view.Content)), "a focused dialog must draw something")
			require.Equal(t, 1, model.ModalDepth())
		})
	}
}

func TestA11yFailureBannerShowsHiddenCount(t *testing.T) {
	for _, size := range []struct{ width, height int }{{24, 3}, {10, 2}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			model := b3NewModel(t, app.Deps{})
			b3Size(t, model, size.width, size.height)
			model.AddIssue(app.IssueWarn, "first warning", "", true, nil)
			model.AddIssue(app.IssueError, "session disconnected", "", true, func() tea.Cmd { return nil })
			view := b3PlainView(model)
			require.Contains(t, view, "+1", "hidden failures are counted")
			if size.width >= 20 {
				require.Contains(t, view, "retry", "the retry key stays visible")
			}
		})
	}
}

func TestA11yScreenReaderPresentation(t *testing.T) {
	display := prefs.Defaults()
	display.ScreenReader = true
	display.ReducedMotion = true
	model := b3NewModel(t, app.Deps{Prefs: &display})
	b3Size(t, model, 100, 40)

	model.AppendBlock(&transcript.User{Text: "hello"})
	model.AppendBlock(&transcript.Prose{Text: "a reply"})
	model.AppendBlock(&transcript.Thinking{Text: "reasoning", Streaming: true, Started: time.Now()})
	model.AppendBlock(&transcript.Tool{Name: "bash", Label: "ls", Running: true})
	model.AppendBlock(&transcript.Notice{Sender: "helper", Text: "finished"})
	model.AppendBlock(&transcript.Failure{Text: "boom"})
	model.AppendBlock(&transcript.Marker{Text: "marker"})

	view := model.View()
	content := xansi.Strip(view.Content)
	require.False(t, view.AltScreen)
	require.Equal(t, tea.MouseModeNone, view.MouseMode)
	require.True(t, view.ReportFocus)
	require.NotContains(t, content, "⠋", "screen-reader mode has no braille spinner")
	require.Contains(t, content, "You:")
	require.Contains(t, content, "Assistant:")
	require.Contains(t, content, "Thinking:")
	require.Contains(t, content, "Tool bash:")
	require.Contains(t, content, "Error:")
	require.Contains(t, content, "Notice:")

	// Dialog chrome is ASCII and permission choices are numbered.
	_ = b3Key(model, '?', "?", 0)
	require.Contains(t, b3PlainView(model), "+-")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})

	decisions := b3RecordDecisions(model)
	request := a11yPermissionRequest("sr-permission", "a.go")
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})
	permission := b3PlainView(model)
	require.Contains(t, permission, "1 allow")
	require.Contains(t, permission, "2 always")
	require.Contains(t, permission, "3 deny")
	_ = b3Key(model, '2', "2", 0)
	require.Empty(t, *decisions, "a number only selects")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, []agent.Decision{agent.AllowAlways}, *decisions)
}

func TestA11yBidiControlsRemovedFromEveryBlock(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 100, 40)
	const override = "\u202e"
	model.AppendBlock(&transcript.User{Text: "user " + override + "text"})
	model.AppendBlock(&transcript.Prose{Text: "prose " + override + "text"})
	model.AppendBlock(&transcript.Thinking{Text: "thinking " + override + "text", Open: boolPtr(true)})
	model.AppendBlock(&transcript.Notice{Sender: "helper", Text: "notice " + override + "text"})
	model.AppendBlock(&transcript.Failure{Text: "failure " + override + "text"})
	model.AppendBlock(&transcript.Marker{Text: "marker " + override + "text"})
	content := b3PlainView(model)
	require.NotContains(t, content, override)
	require.Contains(t, content, "user")
}

func boolPtr(value bool) *bool { return &value }

func TestA11yDisplayPreferencesAndSettings(t *testing.T) {
	// Direct display switches.
	display := prefs.Defaults()
	display.Mouse = false
	display.AltScreen = false
	model := b3NewModel(t, app.Deps{Prefs: &display})
	view := model.View()
	require.Equal(t, tea.MouseModeNone, view.MouseMode)
	require.False(t, view.AltScreen)

	defaultModel := b3NewModel(t, app.Deps{})
	defaultView := defaultModel.View()
	require.Equal(t, tea.MouseModeCellMotion, defaultView.MouseMode)
	require.True(t, defaultView.AltScreen)

	// The settings panel exposes the same switches.
	panelModel := b3NewModel(t, app.Deps{})
	b3Size(t, panelModel, 100, 30)
	panelModel.SetComposer("/settings")
	_, _ = panelModel.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, "Settings", panelModel.Snapshot().ModalTitle)
	for range 9 { // theme, width, compact, motion, thinking, tools, notify, mouse, alt screen, screen reader
		_, _ = panelModel.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	_, _ = panelModel.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.True(t, panelModel.Display().ScreenReader)
	require.False(t, panelModel.View().AltScreen)
}

func TestA11yScreenReaderEnvironment(t *testing.T) {
	t.Setenv("DOT_AGENTS_SCREEN_READER", "1")
	model := b3NewModel(t, app.Deps{})
	require.True(t, model.Display().ScreenReader)
	require.False(t, model.View().AltScreen)
	require.Equal(t, tea.MouseModeNone, model.View().MouseMode)
}

func TestA11yFocusAwareNotifications(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	_, _ = model.Update(tea.FocusMsg{})
	require.Nil(t, model.NotificationCommand(notify.Done, "helper", "", "finished"), "focused completion is quiet")
	require.NotNil(t, model.NotificationCommand(notify.Input, "helper", "", "needs input"), "input always notifies")

	_, _ = model.Update(tea.BlurMsg{})
	require.NotNil(t, model.NotificationCommand(notify.Done, "helper", "", "finished"), "unfocused completion notifies")
}

func TestA11yStatusChromeDoesNotRepeat(t *testing.T) {
	model := b3NewModel(t, app.Deps{Catalog: modelCatalog(), Model: "p/m", Usage: llm.Usage{Input: 1000, Output: 200}})
	b3Size(t, model, 100, 30)
	model.AppendBlock(&transcript.Prose{Text: "hello"})
	view := b3PlainView(model)
	require.Equal(t, 1, strings.Count(strings.ToLower(view), "smart"), "mode appears once")
	require.NotContains(t, view, "notify on")
	require.NotContains(t, view, "1k / 128k", "the context meter stays hidden below 80%")

	model2 := b3NewModel(t, app.Deps{Catalog: modelCatalog(), Model: "p/m", Usage: llm.Usage{Input: 120000, Output: 200}})
	b3Size(t, model2, 100, 30)
	model2.AppendBlock(&transcript.Prose{Text: "hello"})
	require.Contains(t, b3PlainView(model2), "120k / 128k")
}
