package app_test

// App polish: approval requests that were deferred because the composer had a
// draft or another dialog was focused must open on their own once that blocker
// is gone. Queued-message editing must not duplicate work either.

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

func TestFixAppDeferredApprovalOpensWhenDraftClears(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 28)
	decisions := b3RecordDecisions(model)

	model.SetComposer("half-written draft")
	request := b3ApprovalRequest("call-1", "edit", "a.go")
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})
	require.Equal(t, 1, model.PendingPermissionCount())
	require.Equal(t, 0, model.ModalDepth(), "a draft defers the approval")

	// Clearing the draft through the composer releases it.
	_, _ = model.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	require.Equal(t, "Permission needed", model.Snapshot().ModalTitle,
		"the deferred approval takes focus when the draft is cleared")
	require.Equal(t, 1, model.ModalDepth())

	_ = b3Key(model, 'y', "y", 0)
	require.Equal(t, []agent.Decision{agent.AllowOnce}, *decisions)
	require.Equal(t, 0, model.PendingPermissionCount())
}

func TestFixAppDeferredApprovalOpensWhenDialogCloses(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 28)
	_ = b3RecordDecisions(model)

	b1Press(model, tea.KeyPressMsg{Code: '?', Text: "?"})
	require.Equal(t, "help", model.Snapshot().ModalTitle)
	request := b3ApprovalRequest("call-2", "bash", "go test")
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})
	require.Equal(t, 1, model.PendingPermissionCount())
	require.Equal(t, "help", model.Snapshot().ModalTitle, "the open dialog keeps focus")

	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, "Permission needed", model.Snapshot().ModalTitle,
		"closing the dialog releases the deferred approval")
}

func TestFixAppQueueEditSubmitDoesNotDuplicate(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	cQueueTwo(t, model)
	model.SetComposer("backup")
	require.Nil(t, cKey(model, 'q', tea.ModCtrl))
	require.Equal(t, "second", model.Composer())

	model.SetComposer("second edited")
	cApply(t, model, cExecTree(cEnter(t, model)))
	require.Equal(t, []string{"first", "second edited"}, cQueuedTexts(t, fake),
		"the edited message replaces the pulled one exactly once")
	require.Equal(t, "backup", model.Composer(), "the pre-edit composer survives as a draft")

	// FinishEdit resets undo history, so undo cannot resurrect the queued text.
	_, _ = model.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	require.Equal(t, "backup", model.Composer())
	require.Len(t, cQueuedTexts(t, fake), 2)
}
