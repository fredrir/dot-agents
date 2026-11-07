package app_test

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

func b3ApprovalRequest(callID, tool, label string) agent.ApprovalRequest {
	return agent.ApprovalRequest{
		CallID: callID, Tool: tool, Label: label, Class: agent.ToolClassMutating,
		Preview: label + "\n- old line\n+ new line",
	}
}

func b3RecordDecisions(model *app.Model) *[]agent.Decision {
	decisions := &[]agent.Decision{}
	model.SetPermissionDecider(func(_ string, decision agent.Decision) {
		*decisions = append(*decisions, decision)
	})
	return decisions
}

func TestB3PermissionAllowOnceAndAlways(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 28)
	decisions := b3RecordDecisions(model)

	first := b3ApprovalRequest("call-1", "edit", "a.go")
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &first})
	require.Equal(t, 1, model.PendingPermissionCount())
	require.True(t, model.PermissionNeeded())
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "Permission needed", model.Snapshot().ModalTitle)
	view := b3PlainView(model)
	require.Contains(t, view, "edit")
	require.Contains(t, view, "mutating")
	require.Contains(t, view, "a.go")
	require.Contains(t, b3PlainView(model), "permission needed")

	_ = b3Key(model, 'y', "y", 0)
	require.Equal(t, []agent.Decision{agent.AllowOnce}, *decisions)
	require.Equal(t, 0, model.PendingPermissionCount())
	require.Equal(t, 0, model.ModalDepth())

	second := b3ApprovalRequest("call-2", "bash", "rm -rf build")
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &second})
	_ = b3Key(model, 'a', "a", 0)
	require.Equal(t, []agent.Decision{agent.AllowOnce, agent.AllowAlways}, *decisions)
	require.Equal(t, 0, model.PendingPermissionCount())
}

func TestB3PermissionDenyKeys(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	decisions := b3RecordDecisions(model)

	request := b3ApprovalRequest("call-n", "write", "notes.md")
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})
	_ = b3Key(model, 'n', "n", 0)
	require.Equal(t, []agent.Decision{agent.Deny}, *decisions)

	request = b3ApprovalRequest("call-esc", "write", "other.md")
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, []agent.Decision{agent.Deny, agent.Deny}, *decisions)
	require.Equal(t, 0, model.ModalDepth())
}

func TestB3PermissionQueueAdvances(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 28)
	decisions := b3RecordDecisions(model)

	first := b3ApprovalRequest("call-1", "edit", "first.go")
	second := b3ApprovalRequest("call-2", "edit", "second.go")
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &first})
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &second})
	require.Equal(t, 2, model.PendingPermissionCount())
	require.Contains(t, b3PlainView(model), "first.go")
	require.NotContains(t, b3PlainView(model), "second.go")

	// The agent reports that the first request was resolved elsewhere (mode
	// switch or cancellation). The dialog advances to the next request.
	_ = model.FeatureEvent(agent.Event{
		Kind: agent.EventApprovalResolved, Approval: &first, Decision: agent.AllowOnce,
	})
	require.Equal(t, 1, model.PendingPermissionCount())
	require.Equal(t, 1, model.ModalDepth())
	require.Contains(t, b3PlainView(model), "second.go")

	_ = b3Key(model, 'y', "y", 0)
	require.Equal(t, []agent.Decision{agent.AllowOnce}, *decisions)
	require.Equal(t, 0, model.PendingPermissionCount())
	require.Equal(t, 0, model.ModalDepth())
}

func TestB3PermissionsCommandReopensQueue(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 28)
	_ = b3RecordDecisions(model)

	request := b3ApprovalRequest("call-1", "edit", "a.go")
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})
	model.PopModal()
	require.Equal(t, 0, model.ModalDepth())
	require.Equal(t, 1, model.PendingPermissionCount())

	model.SetComposer("/permissions")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "Permission needed", model.Snapshot().ModalTitle)
	require.Contains(t, b3PlainView(model), "a.go")
}

func TestB3PermissionModalAllowsModeSwitch(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	_ = b3RecordDecisions(model)
	request := b3ApprovalRequest("call-mode", "edit", "a.go")
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})
	require.Equal(t, 1, model.ModalDepth())

	_ = b3Press(model, 'p', tea.ModCtrl)
	require.Equal(t, app.ModePlan, model.Mode(), "ctrl+p still reaches the shell while a request is open")
	require.Equal(t, 1, model.ModalDepth(), "the agent's resolved event closes the dialog in a live session")
}
