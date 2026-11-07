package app_test

// App polish: a root session whose kernel connection was lost must not quietly
// accept new messages, and the loss must show up once in the timeline.

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

func TestFixAppDeadSessionKeepsComposerAndRefusesMessages(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	model.SetComposer("hello")

	require.NotNil(t, model.SessionLost(errors.New("EOF")))
	require.Len(t, model.Issues(), 1, "the loss is a retryable issue")
	require.True(t, model.Issues()[0].Retryable)
	model.View()
	require.Contains(t, b1View(model), "kernel connection lost")

	cApply(t, model, cExecTree(cEnter(t, model)))
	require.Equal(t, "hello", model.Composer(), "a dead session must not swallow the draft")
	require.Equal(t, "hello", model.Drafts()["lead"], "the draft is kept on disk too")
	require.Empty(t, cQueuedTexts(t, fake), "nothing was handed to the dead agent")
	require.Empty(t, model.Queue(), "no pending block is shown")
	require.Len(t, model.Issues(), 1, "submitting does not stack a second issue")

	model.View()
	require.Contains(t, b1View(model), "disconnected", "the composer rule shows the state")
	require.Contains(t, b1View(model), "session disconnected")
}

func TestFixAppConnectionLossRecordsOneTimelineEntry(t *testing.T) {
	model, _ := cBoundModel(t, app.Deps{})
	model.ApplyAgentEvent(agent.Event{Kind: agent.EventLost})
	require.NotNil(t, model.SessionLost(errors.New("EOF")))

	lost := 0
	detail := ""
	for _, entry := range model.Timeline() {
		if entry.Kind == "session" && entry.Status == "lost" {
			lost++
			detail = entry.Text
		}
	}
	require.Equal(t, 1, lost, "one connection loss is one timeline entry")
	require.Equal(t, "EOF", detail, "the entry carries the error detail")
}
