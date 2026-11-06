package kernel_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/tests/fakes"
)

const childSession = "/sessions/scout.jsonl"

func (h *harness) blockedChild(dialog runtime.Dialog) *fakes.Process {
	h.t.Helper()
	child := h.spawn("scout")
	child.Emit(
		runtime.Event{Kind: runtime.EventSession, SessionFile: childSession},
		runtime.Event{Kind: runtime.EventRunStarted},
		runtime.Event{Kind: runtime.EventDialog, Dialog: &dialog},
	)
	return child
}

func confirmDialog() runtime.Dialog {
	return runtime.Dialog{RequestID: "ui-1", Method: "confirm", Title: "Run bash?", Message: "rm -rf build"}
}

func selectDialog() runtime.Dialog {
	return runtime.Dialog{RequestID: "ui-2", Method: "select", Title: "Allow?", Options: []string{"Allow", "Block"}}
}

func TestForkOfChildAnswersDialog(t *testing.T) {
	h := newHarness(t)
	child := h.blockedChild(confirmDialog())
	fork := h.fake.Next(t)
	require.Equal(t, childSession, fork.Spec.ForkFrom)
	require.Empty(t, fork.Spec.SessionFile)
	require.False(t, fork.Spec.ForwardDialogs)
	require.Equal(t, child.Spec.Model, fork.Spec.Model)
	require.Equal(t, child.Spec.Thinking, fork.Spec.Thinking)
	require.Contains(t, fork.Spec.Prompt, "answer_dialog using dialog_id 1")
	require.Contains(t, fork.Spec.Prompt, `the dialog goes to agent "lead"`)
	require.Contains(t, fork.Spec.Prompt, "Title: Run bash?\nMessage: rm -rf build")

	responder := fork.Responder(t)
	other := h.call(responder, "send_message", map[string]string{"agent": "lead", "message": "hi"})
	require.True(t, other.IsError)
	require.Equal(t, "only answer_dialog is available while answering a dialog", other.Text)

	answered := h.call(responder, "answer_dialog", map[string]any{"dialog_id": 1, "confirmed": true})
	require.Equal(t, "answered dialog 1", answered.Text)
	got := child.Answer(t)
	require.Equal(t, "ui-1", got.RequestID)
	require.True(t, *got.Answer.Confirmed)
	require.Eventually(t, fork.WasStopped, waitFor, tick)

	again := h.call(responder, "answer_dialog", map[string]any{"dialog_id": 1, "confirmed": false})
	require.True(t, again.IsError)
	require.Empty(t, h.inbox(h.root))
}

func TestDialogGoesToParentWhenForkDoesNotAnswer(t *testing.T) {
	h := newHarness(t)
	sibling := h.spawn("other").Caller(t)
	child := h.blockedChild(selectDialog())
	fork := h.fake.Next(t)
	fork.Emit(runtime.Event{Kind: runtime.EventRunStarted}, runtime.Event{Kind: runtime.EventSettled})

	messages := h.eventuallyInbox(h.root)
	require.Equal(t, "dialog", messages[0].Kind)
	require.Contains(t, messages[0].Parts[0], `An extension in agent "scout" opened a select dialog that it did not answer.`)
	require.Contains(t, messages[0].Parts[0], "Options:\n- Allow\n- Block")

	denied := h.call(sibling, "answer_dialog", map[string]any{"dialog_id": 1, "value": "Allow"})
	require.True(t, denied.IsError)
	invalid := h.call(h.root, "answer_dialog", map[string]any{"dialog_id": 1, "value": "Maybe"})
	require.True(t, invalid.IsError)
	require.Contains(t, invalid.Text, "value must be one of: Allow, Block")
	ambiguous := h.call(h.root, "answer_dialog", map[string]any{"dialog_id": 1, "value": "Allow", "cancel": true})
	require.True(t, ambiguous.IsError)

	answered := h.call(h.root, "answer_dialog", map[string]any{"dialog_id": 1, "value": "Allow"})
	require.Equal(t, "answered dialog 1", answered.Text)
	got := child.Answer(t)
	require.Equal(t, "ui-2", got.RequestID)
	require.Equal(t, "Allow", *got.Answer.Value)
}

func TestDialogWithoutSessionSkipsTheFork(t *testing.T) {
	h := newHarness(t)
	child := h.spawn("scout")
	dialog := confirmDialog()
	child.Emit(runtime.Event{Kind: runtime.EventRunStarted}, runtime.Event{Kind: runtime.EventDialog, Dialog: &dialog})
	messages := h.eventuallyInbox(h.root)
	require.Equal(t, "dialog", messages[0].Kind)
	require.Empty(t, h.fake.Started)
}

func TestDialogClosesWhenChildExits(t *testing.T) {
	h := newHarness(t)
	child := h.blockedChild(confirmDialog())
	fork := h.fake.Next(t)
	child.Exit()
	require.Eventually(t, fork.WasStopped, waitFor, tick)
	result := h.call(fork.Responder(t), "answer_dialog", map[string]any{"dialog_id": 1, "confirmed": true})
	require.True(t, result.IsError)
	require.Contains(t, result.Text, "dialog 1 is cancelled")
}

func TestDialogExpiresWithExtensionTimeout(t *testing.T) {
	h := newHarness(t)
	dialog := confirmDialog()
	dialog.TimeoutMS = 50
	h.blockedChild(dialog)
	fork := h.fake.Next(t)
	require.Contains(t, fork.Spec.Prompt, "Expires in 1 seconds.")
	require.Eventually(t, fork.WasStopped, waitFor, tick)
	result := h.call(fork.Responder(t), "answer_dialog", map[string]any{"dialog_id": 1, "confirmed": true})
	require.True(t, result.IsError)
	require.Contains(t, result.Text, "dialog 1 is expired")
}

func TestInterruptCancelsPendingDialog(t *testing.T) {
	h := newHarness(t)
	child := h.blockedChild(confirmDialog())
	h.fake.Next(t)
	require.Eventually(t, func() bool { return h.status("scout") == domain.StatusRunning }, waitFor, tick)
	h.call(h.root, "interrupt_agent", map[string]string{"agent": "scout"})
	got := child.Answer(t)
	require.True(t, got.Answer.Cancelled)
	require.True(t, child.WasAborted())
}

func TestStaleResponderIsFenced(t *testing.T) {
	h := newHarness(t)
	h.blockedChild(confirmDialog())
	responder := h.fake.Next(t).Responder(t)
	responder.Epoch++
	_, err := h.kernel.CallTool(t.Context(), toolCall(responder, "answer_dialog", `{"dialog_id":1,"confirmed":true}`))
	require.Equal(t, domain.CodeStaleLease, domain.CodeOf(err))
}
