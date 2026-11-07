package app_test

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

func b3RewindMessages() []llm.Message {
	return []llm.Message{
		llm.UserText(llm.OriginTyped, "", "one"),
		{Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartText, Text: "reply one"}}},
		llm.UserText(llm.OriginUser, "", "two"),
		{Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartText, Text: "reply two"}}},
		llm.UserText(llm.OriginTyped, "", "three"),
	}
}

func TestB3RewindTargetsIncludeCheckpointsAndConversation(t *testing.T) {
	now := time.Now()
	checkpoints := []agent.Checkpoint{
		{Index: 0, Tool: "edit", Path: "a.go", At: now.Add(-time.Minute), MessageIndex: 2},
		{Index: 1, Tool: "bash", Unreversible: true, Detail: "rm -rf build", At: now, MessageIndex: 4},
	}
	targets := app.RewindTargets(checkpoints, b3RewindMessages(), []int{0, 2, 5})
	require.Len(t, targets, 5)

	require.Equal(t, 1, targets[0].Index, "newest checkpoint comes first")
	require.Equal(t, 4, targets[0].Keep)
	require.True(t, targets[0].Unreversible)
	require.Contains(t, targets[0].Preview, "irreversible")

	require.Equal(t, 0, targets[1].Index)
	require.Equal(t, 2, targets[1].Keep)
	require.Equal(t, "a.go", targets[1].Path)

	require.Equal(t, -1, targets[2].Index)
	require.Equal(t, "before", targets[2].Kind)

	two := targets[3]
	require.Equal(t, 2, two.Keep)
	require.Equal(t, "two", two.Preview)
	require.Equal(t, 0, two.Index, "the checkpoint before the message keeps the matching code")

	one := targets[4]
	require.Equal(t, 0, one.Keep)
	require.Equal(t, -1, one.Index)
	require.Equal(t, "one", one.Preview)
}

func TestB3RewindModalChoosesModes(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 100, 24)
	targets := []app.RewindTarget{
		{Index: 1, Keep: 4, Kind: "checkpoint", Tool: "edit", Path: "a.go", Preview: "edit a.go"},
		{Index: 0, Keep: 2, Kind: "checkpoint", Tool: "write", Path: "b.go", Preview: "write b.go"},
	}
	type b3RewindCall struct {
		target app.RewindTarget
		mode   app.RewindMode
	}
	var calls []b3RewindCall
	apply := func(target app.RewindTarget, mode app.RewindMode) tea.Cmd {
		calls = append(calls, b3RewindCall{target: target, mode: mode})
		return nil
	}

	model.OpenRewind(targets, apply)
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "Rewind", model.Snapshot().ModalTitle)
	_ = b3Press(model, 'j', 0)
	_ = b3Key(model, 'c', "c", 0)
	require.Equal(t, 1, model.ModalDepth(), "c opens the confirmation page instead of applying")
	require.Empty(t, calls)
	require.Contains(t, b3PlainView(model), "y confirm")
	_ = b3Key(model, 'y', "y", 0)
	require.Equal(t, 0, model.ModalDepth())
	require.Len(t, calls, 1)
	require.Equal(t, app.RewindConversationOnly, calls[0].mode)
	require.Equal(t, 0, calls[0].target.Index)
	require.Equal(t, 2, calls[0].target.Keep)

	model.OpenRewind(targets, apply)
	before := len(calls)
	_ = b3Key(model, 'c', "C", tea.ModShift)
	require.Equal(t, 1, model.ModalDepth())
	require.Len(t, calls, before)
	_ = b3Key(model, 'y', "y", 0)
	require.Len(t, calls, 2)
	require.Equal(t, app.RewindCodeAndConversation, calls[1].mode)
	require.Equal(t, 1, calls[1].target.Index)
}

func TestB3RewindModalDisabledAndEmpty(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 100, 24)
	apply := func(app.RewindTarget, app.RewindMode) tea.Cmd {
		t.Fatal("disabled target must not rewind")
		return nil
	}
	model.OpenRewind([]app.RewindTarget{{Kind: "message", Keep: 3, Disabled: true, Reason: "no checkpoint"}}, apply)
	require.Contains(t, b3PlainView(model), "no checkpoint")
	_ = b3Key(model, 'c', "c", 0)
	require.Equal(t, 1, model.ModalDepth(), "a disabled target keeps the dialog open")
	model.PopModal()

	model.OpenRewind(nil, apply)
	require.Contains(t, b3PlainView(model), "Nothing to rewind")
}

func TestB3RewindActionWithoutSession(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 100, 24)
	cmd := b3Press(model, 'w', tea.ModAlt)
	require.NotNil(t, cmd)
	require.Equal(t, 0, model.ModalDepth())
	message := cmd()
	_, _ = model.Update(message)
	require.Contains(t, b3PlainView(model), "no session to rewind")
}

func TestB3RewindWithoutCheckpointsIsConversationOnly(t *testing.T) {
	messages := []llm.Message{
		llm.UserText(llm.OriginTyped, "", "first"),
		{Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartText, Text: "reply"}}},
		llm.UserText(llm.OriginTyped, "", "second"),
	}
	targets := app.RewindTargets(nil, messages, []int{0, 2, 3})
	require.Len(t, targets, 2)
	require.Equal(t, 2, targets[0].Keep)
	require.Equal(t, "second", targets[0].Preview)
	require.Equal(t, -1, targets[0].Index)
	require.False(t, targets[0].Disabled, "conversation-only rewind works without checkpoints")

	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 100, 24)
	model.OpenRewind(targets, func(app.RewindTarget, app.RewindMode) tea.Cmd { return nil })
	require.Contains(t, b3PlainView(model), "no file checkpoints")
}
