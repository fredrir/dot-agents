package app_test

// Steer vs queue: Enter delivers to the agent immediately (a steer while it
// works), the queue action holds the composer until the turn settles, and
// alt+up recalls the newest held message. These tests drive the real agent
// queue through BindAgentForTest, so they never open a kernel.

import (
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

func sqKey(model *app.Model, code rune) tea.Cmd {
	_, cmd := model.Update(tea.KeyPressMsg{Code: code, Mod: tea.ModAlt})
	return cmd
}

func sqQueue(t *testing.T, model *app.Model, text string) tea.Cmd {
	t.Helper()
	model.SetComposer(text)
	return sqKey(model, tea.KeyEnter)
}

func sqSettle(model *app.Model) {
	model.ApplyAgentEvent(agent.Event{Kind: agent.EventSettled})
}

func sqCommit(model *app.Model, text string) {
	model.ApplyAgentEvent(agent.Event{
		Kind:    agent.EventMessage,
		Message: llm.UserText(llm.OriginTyped, "", text),
	})
}

func sqChildView(name, status string) client.AgentView {
	return client.AgentView{
		ID: name + "-id", Name: name, Parent: "lead", Depth: 1,
		Status: status, Session: name + "-session",
	}
}

func TestSteerQueueIdleEnterStillSendsImmediately(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	cmd := cSubmitText(t, model, "straight to the agent")
	cApply(t, model, cExecTree(cmd))

	require.Equal(t, []string{"straight to the agent"}, cQueuedTexts(t, fake))
	require.Empty(t, model.PendingQueue())
}

func TestSteerQueueRunningEnterSteers(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	model.ApplyAgentEvent(agent.Event{Kind: agent.EventRunStarted})

	cmd := cSubmitText(t, model, "steer me")
	cApply(t, model, cExecTree(cmd))

	require.Equal(t, []string{"steer me"}, cQueuedTexts(t, fake), "enter reaches the agent at its next step")
	require.Empty(t, model.PendingQueue(), "a steer is not held locally")
	require.Equal(t, []string{"steer me"}, model.Queue(), "the pending block tracks the steer until commit")
}

func TestSteerQueueHoldsUntilSettle(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	model.ApplyAgentEvent(agent.Event{Kind: agent.EventRunStarted})

	cApply(t, model, cExecTree(sqQueue(t, model, "hold me")))

	require.Empty(t, cQueuedTexts(t, fake), "the queue action must not touch the agent queue")
	require.Equal(t, "", model.Composer(), "alt+enter must not insert a newline")
	require.Equal(t, []string{"hold me"}, model.PendingQueue())
	require.Equal(t, []string{"hold me"}, model.Queue(), "one pending block and one top-rule count")
	view := cView(model)
	require.Contains(t, view, "hold me")
	require.Contains(t, view, "1 message queued")

	sqSettle(model)
	require.Equal(t, []string{"hold me"}, cQueuedTexts(t, fake), "settling releases the held message")
	require.Empty(t, model.PendingQueue())
	require.Equal(t, []string{"hold me"}, model.Queue(), "the block stays pending until the agent commits it")

	sqCommit(model, "hold me")
	require.Empty(t, model.Queue(), "commit clears the pending display")
	require.NotContains(t, cView(model), "queued", "nothing permanent is left after commit")
}

func TestSteerQueueFlushPreservesOrder(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	model.ApplyAgentEvent(agent.Event{Kind: agent.EventRunStarted})

	cApply(t, model, cExecTree(sqQueue(t, model, "first")))
	cApply(t, model, cExecTree(sqQueue(t, model, "second")))
	require.Empty(t, cQueuedTexts(t, fake))

	sqSettle(model)
	require.Equal(t, []string{"first", "second"}, cQueuedTexts(t, fake), "held messages flush in order")
	require.Empty(t, model.PendingQueue())
}

func TestSteerQueueIdleQueueSendsImmediately(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})

	cApply(t, model, cExecTree(sqQueue(t, model, "after the turn")))
	require.Equal(t, []string{"after the turn"}, cQueuedTexts(t, fake), "an idle root has no turn to hold the message for")
	require.Empty(t, model.PendingQueue())
}

func TestSteerQueueRecallPreservesComposerDraft(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	model.ApplyAgentEvent(agent.Event{Kind: agent.EventRunStarted})

	cApply(t, model, cExecTree(sqQueue(t, model, "first")))
	cApply(t, model, cExecTree(sqQueue(t, model, "second")))
	model.SetComposer("my draft")

	cApply(t, model, cExecTree(sqKey(model, tea.KeyUp)))

	composer := model.Composer()
	require.Contains(t, composer, "second", "the newest held message is recalled")
	require.Contains(t, composer, "my draft", "typing already in the composer is kept")
	require.Equal(t, []string{"first"}, model.PendingQueue())
	require.Equal(t, []string{"first"}, model.Queue())
	require.Empty(t, cQueuedTexts(t, fake))

	// Recalling again pulls the older message, so no duplicate is sent.
	cApply(t, model, cExecTree(sqKey(model, tea.KeyUp)))
	require.Contains(t, model.Composer(), "first")
	require.Empty(t, model.PendingQueue())
}

func TestSteerQueueEmptyRecallFallsBackToAgentQueueEdit(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	model.ApplyAgentEvent(agent.Event{Kind: agent.EventRunStarted})
	cApply(t, model, cExecTree(cSubmitText(t, model, "steer")))

	cApply(t, model, cExecTree(sqKey(model, tea.KeyUp)))

	require.True(t, model.EditingQueued(), "alt+up still reaches a steer the agent holds")
	require.Equal(t, "steer", model.Composer())
	require.Empty(t, cQueuedTexts(t, fake), "the agent queue is emptied while editing")
}

func TestSteerQueueAbortKeepsHeldMessages(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	model.ApplyAgentEvent(agent.Event{Kind: agent.EventRunStarted})
	cApply(t, model, cExecTree(sqQueue(t, model, "held")))

	model.ApplyAgentEvent(agent.Event{Kind: agent.EventRestored, Texts: []string{"returned steer"}})

	require.Equal(t, []string{"held"}, model.PendingQueue(), "an abort does not drop the local queue")
	require.Contains(t, model.Composer(), "returned steer")
	require.Empty(t, cQueuedTexts(t, fake))

	sqSettle(model)
	require.Equal(t, []string{"held"}, cQueuedTexts(t, fake), "held messages flush after the next settle")
}

func TestSteerQueueDuplicateTextKeepsOneBlockPerMessage(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	model.ApplyAgentEvent(agent.Event{Kind: agent.EventRunStarted})

	cApply(t, model, cExecTree(sqQueue(t, model, "same")))
	cApply(t, model, cExecTree(sqQueue(t, model, "same")))
	require.Equal(t, []string{"same", "same"}, model.Queue())

	sqSettle(model)
	require.Equal(t, []string{"same", "same"}, cQueuedTexts(t, fake), "both messages are submitted")
	require.Len(t, model.Queue(), 2, "one pending block per message until commit")

	sqCommit(model, "same")
	require.Len(t, model.Queue(), 1)
	sqCommit(model, "same")
	require.Empty(t, model.Queue())
}

func TestSteerQueueChildHoldsWhileWorkingAndFlushesWhenIdle(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	model.FeatureTeam([]client.TeamUpdate{{Agents: []client.AgentView{sqChildView("helper", "running")}}})
	model.SetRecipient("helper")

	cApply(t, model, cExecTree(sqQueue(t, model, "for the child")))

	require.Empty(t, cQueuedTexts(t, fake), "a child message never leaks into the root queue")
	require.Equal(t, []string{"for the child"}, model.PendingQueue())

	// The child becomes idle; the next settle hands the held message over.
	model.FeatureTeam([]client.TeamUpdate{{Agents: []client.AgentView{sqChildView("helper", "idle")}}})
	sqSettle(model)
	require.Empty(t, model.PendingQueue(), "an idle child receives the held message")
	require.Empty(t, model.Queue(), "the child's pending display is cleared with the send")
}

func TestSteerQueueChildIdleSendsImmediately(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	model.FeatureTeam([]client.TeamUpdate{{Agents: []client.AgentView{sqChildView("helper", "idle")}}})
	model.SetRecipient("helper")

	cmd := sqQueue(t, model, "no turn to hold")
	// Without a kernel member the send fails, but it was attempted immediately
	// and never held locally.
	require.NotNil(t, cmd)
	require.Empty(t, model.PendingQueue())
	require.Empty(t, cQueuedTexts(t, fake))
	require.Equal(t, "", model.Composer(), "the composer was consumed by the send")
}

func TestSteerQueueDeadSessionKeepsHeldMessages(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	model.ApplyAgentEvent(agent.Event{Kind: agent.EventRunStarted})
	cApply(t, model, cExecTree(sqQueue(t, model, "held")))

	model.SessionLost(errors.New("kernel gone"))
	sqSettle(model)

	require.Equal(t, []string{"held"}, model.PendingQueue(), "a dead session keeps the local queue")
	require.Empty(t, cQueuedTexts(t, fake))
}

func TestSteerQueueRequiresASessionAndKeepsTheComposer(t *testing.T) {
	model := cNewModel(t, app.Deps{})
	model.SetComposer("my draft")

	cApply(t, model, cExecTree(sqKey(model, tea.KeyEnter)))

	require.Equal(t, "my draft", model.Composer(), "a missing session never eats the draft")
	require.Empty(t, model.PendingQueue())
	require.Empty(t, model.Queue())
}

func TestSteerQueueHasNoPermanentQueueText(t *testing.T) {
	model, _ := cBoundModel(t, app.Deps{})
	require.NotContains(t, cView(model), "queued", "an idle empty composer shows no queue noise")
}
