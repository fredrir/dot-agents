package app_test

// Phase C cross-feature behavior: kept search escape, global prompt history and
// failed-turn classification.

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func TestCEscClearsKeptSearchAfterEnter(t *testing.T) {
	model := cNewModel(t, app.Deps{})
	cSize(t, model, 100, 24)
	model.AppendBlock(&transcript.Prose{Text: "alpha beta alpha"})

	cKey(model, 'f', tea.ModCtrl)
	require.Equal(t, 1, model.ModalDepth())
	cType(t, model, "alpha")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 0, model.ModalDepth())
	require.NotNil(t, model.Snapshot().Context.Highlight, "enter keeps the matches highlighted")

	require.Nil(t, cKey(model, tea.KeyEscape, 0))
	require.Nil(t, model.Snapshot().Context.Highlight, "esc clears the kept search")
	cType(t, model, "x")
	require.Equal(t, "x", model.Composer(), "focus stays in the composer")
}

func TestCPromptHistoryPersistsAcrossRestarts(t *testing.T) {
	home := t.TempDir()
	model, _ := cBoundModel(t, app.Deps{Layout: paths.Layout{Home: home}})
	cmd := cSubmitText(t, model, "remember this prompt")
	cApply(t, model, cExecTree(cmd))
	require.Contains(t, model.PromptHistory(), "remember this prompt")

	restarted := cNewModel(t, app.Deps{Layout: paths.Layout{Home: home}})
	require.Contains(t, restarted.PromptHistory(), "remember this prompt", "prompt history survives a restart")

	shell := cSubmitText(t, model, "!printf hi")
	cApply(t, model, cExecTree(shell))
	require.NotContains(t, model.PromptHistory(), "!printf hi", "shell commands are not prompt history")
}

func TestCTurnFailureIsClassifiedAtSettlement(t *testing.T) {
	model := cNewModel(t, app.Deps{})
	cSize(t, model, 100, 24)

	model.ApplyAgentEvent(agent.Event{Kind: agent.EventRunStarted})
	model.ApplyAgentEvent(agent.Event{Kind: agent.EventMessage, Message: llm.Message{
		Role: llm.RoleAssistant, StopReason: llm.StopError, Error: "provider exploded",
	}})
	model.ApplyAgentEvent(agent.Event{Kind: agent.EventSettled})

	timeline := model.Timeline()
	require.NotEmpty(t, timeline)
	last := timeline[len(timeline)-1]
	require.Equal(t, "failed", last.Status)
	require.Contains(t, last.Text, "provider exploded")
	require.Contains(t, cView(model), "provider exploded", "the transcript failure stays visible")
}

func TestCModeChangesReachTheBoundAgent(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	require.Equal(t, agent.ModeSmart, fake.Mode())
	require.Equal(t, app.ModeSmart, model.Mode())
	_ = model.SetMode(app.ModePlan)
	require.Equal(t, agent.ModePlan, fake.Mode())
	_ = model.SetMode(app.ModeAuto)
	require.Equal(t, agent.ModeAuto, fake.Mode())
	_ = model.SetMode(app.ModeNormal)
	require.Equal(t, agent.ModeNormal, fake.Mode())
	_ = model.SetMode(app.ModeSmart)
	require.Equal(t, agent.ModeSmart, fake.Mode())
}
