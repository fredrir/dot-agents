package app_test

// Bug 4: wheel and clicks inside permissions, rewind and help do real work
// instead of being swallowed.

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

func fixWheelDown(t *testing.T, model *app.Model) {
	t.Helper()
	model.View()
	content := model.Snapshot().ModalContent
	require.False(t, content.Empty())
	_, _ = model.Update(tea.MouseWheelMsg{
		X: content.Min.X + 1, Y: content.Min.Y + 1, Button: tea.MouseWheelDown,
	})
	model.View()
}

func TestFixHelpWheelScrolls(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 60, 14)
	b1Press(model, tea.KeyPressMsg{Code: '?', Text: "?"})
	model.View()
	before := b1View(model)
	fixWheelDown(t, model)
	require.NotEqual(t, before, b1View(model), "help ignored the wheel")
	require.Equal(t, 1, model.ModalDepth())
}

func TestFixRewindWheelAndClickSelectRows(t *testing.T) {
	targets := []app.RewindTarget{
		{Index: 2, Keep: 6, Kind: "checkpoint", Tool: "edit", Path: "c.go"},
		{Index: 1, Keep: 4, Kind: "checkpoint", Tool: "edit", Path: "b.go"},
		{Index: 0, Keep: 2, Kind: "checkpoint", Tool: "edit", Path: "a.go"},
	}
	t.Run("wheel", func(t *testing.T) {
		model := b3NewModel(t, app.Deps{})
		b3Size(t, model, 100, 24)
		var picked app.RewindTarget
		model.OpenRewind(targets, func(target app.RewindTarget, _ app.RewindMode) tea.Cmd {
			picked = target
			return nil
		})
		model.View()
		fixWheelDown(t, model)
		_ = b3Key(model, 'c', "c", 0)
		_ = b3Key(model, 'y', "y", 0)
		require.Equal(t, 1, picked.Index, "wheel did not move the rewind selection")
	})
	t.Run("click", func(t *testing.T) {
		model := b3NewModel(t, app.Deps{})
		b3Size(t, model, 100, 24)
		var picked app.RewindTarget
		model.OpenRewind(targets, func(target app.RewindTarget, _ app.RewindMode) tea.Cmd {
			picked = target
			return nil
		})
		model.View()
		content := model.Snapshot().ModalContent
		// Content row 0 is the header; rows 1..n are the targets.
		_, _ = model.Update(tea.MouseClickMsg{
			X: content.Min.X + 2, Y: content.Min.Y + 2, Button: tea.MouseLeft,
		})
		_ = b3Key(model, 'c', "c", 0)
		_ = b3Key(model, 'y', "y", 0)
		require.Equal(t, 1, picked.Index, "click did not select the second rewind row")
	})
}

func TestFixPermissionWheelScrollsPreview(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 100, 24)
	decisions := b3RecordDecisions(model)
	preview := strings.Join(fixOverflowLines(80), "\n")
	request := agent.ApprovalRequest{
		CallID: "fix-preview", Tool: "edit", Label: "big.go",
		Class: agent.ToolClassMutating, Preview: preview,
	}
	_ = model.FeatureEvent(agent.Event{Kind: agent.EventApprovalRequested, Approval: &request})
	model.View()
	before := b3PlainView(model)
	fixWheelDown(t, model)
	require.NotEqual(t, before, b3PlainView(model), "permission preview ignored the wheel")
	require.Empty(t, *decisions, "scrolling must not answer the request")
	require.Equal(t, 1, model.ModalDepth())
}
