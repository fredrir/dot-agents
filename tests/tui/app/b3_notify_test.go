package app_test

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/notify"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

// b3RawOutput executes a command tree and returns the terminal payloads it
// would write. Only raw escape messages are collected; desktop notifications
// stay disabled by the app config, so this never touches the desktop.
func b3RawOutput(cmd tea.Cmd) string {
	var out strings.Builder
	var walk func(tea.Cmd)
	walk = func(next tea.Cmd) {
		if next == nil {
			return
		}
		switch msg := next().(type) {
		case tea.BatchMsg:
			for _, child := range msg {
				walk(child)
			}
		case tea.RawMsg:
			out.WriteString(fmt.Sprint(msg.Msg))
		}
	}
	walk(cmd)
	return out.String()
}

func TestB3NotificationMapping(t *testing.T) {
	cases := []struct {
		name string
		in   app.Notification
		want notify.Kind
		ok   bool
	}{
		{"turn done", app.Notification{Kind: "turn", Title: "turn done"}, notify.Done, true},
		{"turn failed", app.Notification{Kind: "turn", Title: "turn failed"}, notify.Failed, true},
		{"turn interrupted is quiet", app.Notification{Kind: "turn", Title: "turn interrupted"}, 0, false},
		{"connection lost", app.Notification{Kind: "failed", Title: "connection lost"}, notify.Failed, true},
		{"needs input", app.Notification{Kind: "input", Title: "permission needed"}, notify.Input, true},
		{"unknown is quiet", app.Notification{Kind: "other", Title: "housekeeping"}, 0, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			notice, ok := app.NotificationNotice(test.in)
			require.Equal(t, test.ok, ok)
			if test.ok {
				require.Equal(t, test.want, notice.Kind)
				require.NotEmpty(t, notice.Body)
			}
		})
	}
}

func TestB3NotificationsHonorPreference(t *testing.T) {
	t.Run("enabled", func(t *testing.T) {
		display := prefs.Defaults()
		display.Notifications = true
		model := b3NewModel(t, app.Deps{Prefs: &display})

		cmd := model.NotificationCommand(notify.Done, "helper", "", "finished the task")
		require.NotNil(t, cmd)
		raw := b3RawOutput(cmd)
		require.Contains(t, raw, "\a", "terminal bell is emitted")
		require.Contains(t, raw, "\x1b]9;", "OSC notification is emitted")
		require.Contains(t, raw, "helper")
		require.NotContains(t, raw, "notify-send", "desktop notifications stay disabled")

		require.Nil(t, model.NotificationCommand(notify.Done, "helper", "", "again"),
			"same-kind notices are rate limited")
	})

	t.Run("disabled", func(t *testing.T) {
		display := prefs.Defaults()
		display.Notifications = false
		model := b3NewModel(t, app.Deps{Prefs: &display})
		require.Nil(t, model.NotificationCommand(notify.Done, "helper", "", "finished"))
		require.Nil(t, model.NotificationCommand(notify.Failed, "helper", "", "broken"))
	})
}

func TestB3ChildSettlementNotifies(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	model.FeatureTeam(b3TeamUpdate(b3AgentView("helper", 1, "running")))
	cmd := model.FeatureTeam(b3TeamUpdate(b3AgentView("helper", 1, "idle")))
	require.NotNil(t, cmd)
	raw := b3RawOutput(cmd)
	require.Contains(t, raw, "work finished")
	require.Contains(t, raw, "helper")
}

func TestB3FailedChildNotifiesFailure(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	model.FeatureTeam(b3TeamUpdate(b3AgentView("helper", 1, "running")))
	failed := b3AgentView("helper", 1, "failed")
	failed.LastError = "tests failed"
	cmd := model.FeatureTeam(b3TeamUpdate(failed))
	raw := b3RawOutput(cmd)
	require.Contains(t, raw, "work failed")
	require.Contains(t, raw, "tests failed")
}

func TestB3ApprovalRequestNotifiesInputNeeded(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	model.SetPermissionDecider(func(string, agent.Decision) {})
	request := agent.ApprovalRequest{CallID: "call-1", Tool: "edit", Label: "a.go", Class: agent.ToolClassMutating}
	cmd := model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})
	raw := b3RawOutput(cmd)
	require.Contains(t, raw, "needs your input")
	require.Contains(t, raw, "edit")
}
