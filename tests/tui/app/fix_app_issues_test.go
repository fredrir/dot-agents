package app_test

// App polish: after the last failure banner row is dismissed the cached banner
// geometry must not keep swallowing clicks that now belong to the transcript.

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func TestFixAppDismissedFailureBannerDoesNotEatClicks(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	for i := range 12 {
		model.AppendBlock(&transcript.Prose{Text: "filler line " + string(rune('a'+i))})
	}
	tool := &transcript.Tool{Name: "bash", Label: "ls", Output: "one\ntwo"}
	model.AppendBlock(tool)
	model.AddIssue(app.IssueWarn, "warning one", "detail", true, nil)
	model.View()

	layout := model.Layout()
	require.False(t, layout.Failures.Empty(), "the banner owns a row")
	bannerRow := layout.Failures.Min.Y

	// Click the banner row: it dismisses the issue.
	_, _ = model.Update(tea.MouseClickMsg{
		X: layout.Failures.Min.X + 2, Y: bannerRow, Button: tea.MouseLeft,
	})
	require.Empty(t, model.Issues())

	model.View()
	layout = model.Layout()
	require.True(t, layout.Failures.Empty(), "the banner is gone")

	// The row the banner used to cover is now a transcript row. Clicking it must
	// toggle the block there instead of being swallowed by the stale rows.
	row := bannerRow - layout.Body.Min.Y
	require.GreaterOrEqual(t, row, 0)
	block := model.Viewport().At(row)
	require.NotNil(t, block, "the old banner row is a transcript row now")
	_, ok := block.(transcript.Toggler)
	require.True(t, ok, "the old banner row holds a togglable block")
	before := togglerVersion(block)
	_, _ = model.Update(tea.MouseClickMsg{
		X: layout.Body.Min.X + 2, Y: bannerRow, Button: tea.MouseLeft,
	})
	require.NotEqual(t, before, togglerVersion(block), "the click reached the transcript")
}

// togglerVersion is a cheap identity of a toggle state for a block.
func togglerVersion(block transcript.Block) string {
	if tool, ok := block.(*transcript.Tool); ok && tool.Open != nil {
		if *tool.Open {
			return "open"
		}
		return "closed"
	}
	if thinking, ok := block.(*transcript.Thinking); ok && thinking.Open != nil {
		if *thinking.Open {
			return "open"
		}
		return "closed"
	}
	return "none"
}
