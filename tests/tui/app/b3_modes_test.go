package app_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/session"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

func TestB3ModeActionsAndCommands(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 100, 24)
	require.Equal(t, app.ModeSmart, model.Mode(), "smart is the visible default")

	_ = b3Press(model, 'p', tea.ModAlt)
	require.Equal(t, app.ModePlan, model.Mode())
	require.Contains(t, b3TimelineText(model), "mutations and delegation are blocked")

	_ = b3Press(model, 'm', tea.ModCtrl)
	require.Equal(t, app.ModeAuto, model.Mode())
	_ = b3Press(model, 'm', tea.ModCtrl)
	require.Equal(t, app.ModeNormal, model.Mode())
	_ = b3Press(model, 'm', tea.ModCtrl)
	require.Equal(t, app.ModeSmart, model.Mode(), "the cycle returns to smart")

	model.SetComposer("/plan")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, app.ModePlan, model.Mode())

	// /mode is the shell's core command; the registered mode hook keeps the
	// visible mode and the agent in step without a second command handler.
	model.SetComposer("/mode")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, app.ModeAuto, model.Mode())
}

func TestB3ReconcileMode(t *testing.T) {
	require.Equal(t, agent.ModePlan, app.ReconcileMode(app.ModePlan, agent.ModeNormal))
	require.Equal(t, agent.ModeAuto, app.ReconcileMode(app.ModeAuto, agent.ModePlan))
	require.Equal(t, agent.ModeNormal, app.ReconcileMode(app.ModeNormal, agent.ModeNormal))
	require.Equal(t, agent.ModeSmart, app.ReconcileMode(app.ModeSmart, agent.ModeNormal))
	require.Equal(t, agent.ModeSmart, app.ReconcileMode("", agent.ModeNormal), "an empty visible mode maps to smart")
}

func TestB3PlanModeExplainsBlockedTool(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	_ = model.SetMode(app.ModePlan)

	cmd := model.FeatureEvent(agent.Event{
		Kind: agent.EventMessage,
		Message: llm.Message{
			Role: llm.RoleTool,
			Parts: []llm.Part{{
				Kind: llm.PartToolResult, Name: "edit", Summary: "plan mode",
				Text: "plan mode: no changes were made; present a plan", IsError: true,
			}},
		},
	})
	require.NotNil(t, cmd)
	text := b3TimelineText(model)
	require.Contains(t, text, "blocked")
	require.Contains(t, text, "mutations and delegation are blocked in plan mode")
}

func TestB3PermissionHelpByMode(t *testing.T) {
	require.Contains(t, app.PermissionHelp(app.ModeSmart), "smart is the default")
	require.Contains(t, app.PermissionHelp(app.ModeSmart), "asks at the boundary")
	require.Contains(t, app.PermissionHelp(app.ModeNormal), "normal (manual) mode asks")
	require.Contains(t, app.PermissionHelp(app.ModePlan), "plan mode hard-blocks")
	require.Contains(t, app.PermissionHelp(app.ModeAuto), "auto mode trusts")
}

func TestB3ModeFooterShowsModes(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 100, 24)
	require.Contains(t, strings.ToLower(b3PlainView(model)), "smart", "the composer rule shows the smart default")
	for _, mode := range []app.Mode{app.ModePlan, app.ModeAuto, app.ModeNormal} {
		_ = model.SetMode(mode)
		view := strings.ToLower(b3PlainView(model))
		require.Contains(t, view, string(mode), "the composer rule shows %s", mode)
	}
}

func TestB3WelcomeLeavesModePolicyToHelp(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 100, 30)
	status := model.WelcomeStatus()
	require.Equal(t, "smart", status.Mode)
	require.Contains(t, status.ModeHint, "workspace")
	require.Equal(t, "alt+m", status.ModeKeys)
	view := b3PlainView(model)
	require.Contains(t, view, "smart", "the composer rule still names the live mode")
	require.NotContains(t, view, "cycles", "the welcome screen leaves the mode cycle to help")
}

func TestB3AttachModeReadsSession(t *testing.T) {
	fake := cAgent(t)
	fake.SetMode(agent.ModePlan)
	mode, ok := app.ModeFromSession(&session.Session{Agent: fake})
	require.True(t, ok)
	require.Equal(t, app.ModePlan, mode)

	fake.SetMode(agent.ModeSmart)
	mode, ok = app.ModeFromSession(&session.Session{Agent: fake})
	require.True(t, ok)
	require.Equal(t, app.ModeSmart, mode)

	mode, ok = app.ModeFromSession(nil)
	require.False(t, ok)
	require.Equal(t, app.ModeSmart, mode)
}
