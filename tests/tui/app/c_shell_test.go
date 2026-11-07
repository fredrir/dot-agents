package app_test

// Phase C direct shell input tests.

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/app"
)

func TestCShellRunsLocallyWithoutASession(t *testing.T) {
	model := cNewModel(t, app.Deps{})
	cSize(t, model, 100, 30)
	cmd := cSubmitText(t, model, "!printf hi")
	require.NotNil(t, cmd)
	require.Empty(t, model.Composer(), "submitting a shell command clears the composer")
	require.Empty(t, model.Queue(), "shell input is never queued for the agent")

	cApply(t, model, cExecTree(cmd))
	require.Contains(t, cView(model), "hi")
	require.False(t, model.LocalShellRunning())
}

func TestCShellFailureAndMultiline(t *testing.T) {
	model := cNewModel(t, app.Deps{})
	cSize(t, model, 100, 30)
	cmd := cSubmitText(t, model, "!false")
	cApply(t, model, cExecTree(cmd))
	view := cView(model)
	require.Contains(t, view, "bash")
	require.Contains(t, view, "exit")

	cmd = cSubmitText(t, model, "!echo first\necho second")
	cApply(t, model, cExecTree(cmd))
	view = cView(model)
	require.Contains(t, view, "first")
	require.Contains(t, view, "second")
	require.False(t, model.LocalShellRunning())
}

func TestCShellCancelMarksInterrupted(t *testing.T) {
	model := cNewModel(t, app.Deps{})
	cSize(t, model, 100, 30)
	cmd := cSubmitText(t, model, "!sleep 5")
	require.True(t, model.LocalShellRunning())

	done := make(chan []tea.Msg, 1)
	go func() { done <- cExecTree(cmd) }()

	cKey(model, 'c', tea.ModCtrl)
	msgs := cWait(t, done, 5*time.Second)
	cApply(t, model, msgs)
	require.False(t, model.LocalShellRunning())
	require.Contains(t, cView(model), "interrupted")
}

func TestCShellNeverReachesTheAgentQueue(t *testing.T) {
	model, fake := cBoundModel(t, app.Deps{})
	cmd := cSubmitText(t, model, "!true")
	cApply(t, model, cExecTree(cmd))
	require.Empty(t, fake.Queued(), "shell commands must never be submitted to the model")
	require.Empty(t, model.Queue())
}

func TestCShellEmptyCommandIsANoOp(t *testing.T) {
	model := cNewModel(t, app.Deps{})
	require.Nil(t, cSubmitText(t, model, "!"))
	require.Equal(t, "!", model.Composer())
	require.False(t, model.LocalShellRunning())
	require.NotContains(t, cView(model), "bash")
}

func TestCShellTypedBangFromEmptyComposer(t *testing.T) {
	model := cNewModel(t, app.Deps{})
	cSize(t, model, 100, 30)
	cType(t, model, "!echo hi")
	require.Equal(t, "!echo hi", model.Composer(), "a leading bang types normally from an empty composer")
	cmd := cEnter(t, model)
	require.NotNil(t, cmd)
	cApply(t, model, cExecTree(cmd))
	require.Contains(t, cView(model), "hi")
	require.Empty(t, model.Composer())
}

func TestCShellEscapeCancelsAndMarksInterrupted(t *testing.T) {
	model := cNewModel(t, app.Deps{})
	cSize(t, model, 100, 30)
	cmd := cSubmitText(t, model, "!sleep 5")
	done := make(chan []tea.Msg, 1)
	go func() { done <- cExecTree(cmd) }()
	require.Nil(t, cKey(model, tea.KeyEscape, 0))
	msgs := cWait(t, done, 5*time.Second)
	cApply(t, model, msgs)
	require.False(t, model.LocalShellRunning())
	require.Contains(t, cView(model), "interrupted")
}
