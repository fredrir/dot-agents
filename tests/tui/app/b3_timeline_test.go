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

func TestB3TimelineRowsConversion(t *testing.T) {
	rows := app.TimelineRows([]app.TimelineEntry{
		{Kind: "delegation", Agent: "helper", Text: "task", Status: "started"},
		{Kind: "turn", Text: "finished", Status: "done"},
	})
	require.Len(t, rows, 2)
	require.Equal(t, "helper", rows[0].Agent)
	require.Equal(t, "delegation", rows[0].Kind)
	require.Equal(t, "lead", rows[1].Agent, "entries without an agent belong to the lead")
	require.Equal(t, "done", rows[1].Status)
}

func TestB3TimelineRecordsDelegationAndMessages(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 28)

	model.FeatureTeam(b3TeamUpdate(b3AgentView("lead", 0, "running"), b3AgentView("helper", 1, "running")))
	require.Contains(t, b3TimelineText(model), "helper task", "a new child records a delegation entry")

	model.FeatureEvent(agent.Event{
		Kind:    agent.EventMessage,
		Message: llm.UserText(llm.OriginNotice, "helper", "please re-read the plan"),
	})
	require.Contains(t, b3TimelineText(model), "please re-read the plan")

	_ = b3Press(model, 'y', tea.ModCtrl)
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "Timeline", model.Snapshot().ModalTitle)
	view := b3PlainView(model)
	require.Contains(t, view, "helper")
	require.Contains(t, view, "delegation")

	// tab cycles the agent filter: all -> lead -> helper.
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	require.Contains(t, b3PlainView(model), "agent: helper")

	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, 0, model.ModalDepth())
}

func TestB3TimelineEmptyState(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 100, 24)
	_ = b3Press(model, 'y', tea.ModCtrl)
	require.Equal(t, 1, model.ModalDepth())
	view := b3PlainView(model)
	require.Contains(t, view, "No activity yet")
	require.Contains(t, view, "appear here")
}

func TestB3TimelineRecordsSettlementResult(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 24)
	model.FeatureTeam(b3TeamUpdate(b3AgentView("helper", 1, "running")))
	model.FeatureTeam(b3TeamUpdate(b3AgentView("helper", 1, "idle")))
	text := b3TimelineText(model)
	require.Contains(t, text, "helper task")
	require.Contains(t, text, "done")
}

func b3TimelineText(model *app.Model) string {
	parts := make([]string, 0, len(model.Timeline()))
	for _, entry := range model.Timeline() {
		parts = append(parts, entry.Kind+" "+entry.Agent+" "+entry.Text+" "+entry.Status)
	}
	return strings.Join(parts, "\n")
}
