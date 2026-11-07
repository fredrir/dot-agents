package app_test

// Phase C queued-message editing tests.

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/app"
)

func cQueueTwo(t *testing.T, model *app.Model) {
	t.Helper()
	for _, text := range []string{"first", "second"} {
		cmd := cSubmitText(t, model, text)
		cApply(t, model, cExecTree(cmd))
	}
}

func TestCQueueEditPullsLatestAndResubmitsEdited(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	cQueueTwo(t, model)
	require.Equal(t, []string{"first", "second"}, cQueuedTexts(t, fake))

	require.Nil(t, cKey(model, 'q', tea.ModCtrl))
	require.True(t, model.EditingQueued())
	require.Equal(t, "second", model.Composer())
	require.Equal(t, []string{"first"}, model.Queue(), "the pending indicator drops the pulled message")
	require.Equal(t, []string{"first"}, cQueuedTexts(t, fake), "the agent queue no longer holds the pulled message")

	model.SetComposer("second edited")
	cmd := cEnter(t, model)
	require.False(t, model.EditingQueued())
	cApply(t, model, cExecTree(cmd))

	require.Equal(t, []string{"first", "second edited"}, cQueuedTexts(t, fake))
	require.Equal(t, []string{"first", "second edited"}, model.Queue())
	require.Len(t, cQueuedTexts(t, fake), 2, "the message is not duplicated")
	for _, text := range cQueuedTexts(t, fake) {
		require.NotEqual(t, "second", text)
	}
}

func TestCQueueEditCancelRestoresComposerDraft(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	cQueueTwo(t, model)
	model.SetComposer("my backup")
	require.Nil(t, cKey(model, 'q', tea.ModCtrl))
	require.True(t, model.EditingQueued())
	require.Equal(t, "second", model.Composer())

	model.SetComposer("discarded edit")
	require.NotNil(t, cKey(model, tea.KeyEscape, 0))
	require.False(t, model.EditingQueued())
	composer := model.Composer()
	require.Contains(t, composer, "second", "the removed message is kept as a draft")
	require.Contains(t, composer, "my backup", "the pre-edit composer is restored")
	require.Equal(t, []string{"first"}, cQueuedTexts(t, fake))
	require.Equal(t, []string{"first"}, model.Queue())
}

func TestCQueueEditEmptySubmitCancelsWithoutDuplicating(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	cQueueTwo(t, model)
	require.Nil(t, cKey(model, 'q', tea.ModCtrl))
	model.SetComposer(" ")
	cApply(t, model, cExecTree(cEnter(t, model)))
	require.False(t, model.EditingQueued())
	require.Equal(t, "second", model.Composer())
	require.Equal(t, []string{"first"}, cQueuedTexts(t, fake))
	require.Equal(t, []string{"first"}, model.Queue())
}

func TestCQueueEditRequiresALiveSession(t *testing.T) {
	model := cNewModel(t, app.Deps{})
	model.SetComposer("draft")
	cApply(t, model, cExecTree(cKey(model, 'q', tea.ModCtrl)))
	require.False(t, model.EditingQueued())
	require.Equal(t, "draft", model.Composer())
	require.Empty(t, model.Queue())
}

func TestCQueueEditCtrlCRestoresWithoutSending(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	cQueueTwo(t, model)
	model.SetComposer("backup")
	require.Nil(t, cKey(model, 'q', tea.ModCtrl))
	model.SetComposer("discard")
	cApply(t, model, cExecTree(cKey(model, 'c', tea.ModCtrl)))
	require.False(t, model.EditingQueued())
	require.Contains(t, model.Composer(), "second")
	require.Contains(t, model.Composer(), "backup")
	require.Equal(t, []string{"first"}, cQueuedTexts(t, fake))
}
