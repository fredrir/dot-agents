package app_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

func TestB3ModeActionsAndCommands(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 100, 24)

	_ = b3Press(model, 'p', tea.ModCtrl)
	require.Equal(t, app.ModePlan, model.Mode())
	require.Contains(t, b3TimelineText(model), "mutations and delegation are blocked")

	_ = b3Press(model, 'm', tea.ModCtrl)
	require.Equal(t, app.ModeAuto, model.Mode())
	_ = b3Press(model, 'm', tea.ModCtrl)
	require.Equal(t, app.ModeNormal, model.Mode())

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
	require.Contains(t, app.PermissionHelp(app.ModeNormal), "normal mode asks")
	require.Contains(t, app.PermissionHelp(app.ModePlan), "plan mode blocks")
	require.Contains(t, app.PermissionHelp(app.ModeAuto), "auto mode")
}

func TestB3ModeFooterShowsPlan(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 100, 24)
	_ = model.SetMode(app.ModePlan)
	view := strings.ToLower(b3PlainView(model))
	require.Contains(t, view, "plan", "the composer rule shows the execution mode")
}
