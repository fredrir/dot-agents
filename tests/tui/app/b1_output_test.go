package app_test

// B1 tests for the full-screen tool output viewer.

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func b1OutputLines(n int) []string {
	lines := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		lines = append(lines, fmt.Sprintf("line %02d", i))
	}
	return lines
}

func TestB1OutputOpensNewestViewableToolAndScrolls(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	model.AppendBlock(&transcript.Tool{
		Name: "read", Label: "old.txt", Output: "old output", Summary: "1 line",
	})
	newest := &transcript.Tool{
		Name: "bash", Label: "make test",
		Output: strings.Join(b1OutputLines(40), "\n"), Summary: "done",
	}
	model.AppendBlock(newest)
	model.View()

	b1Press(model, b1Ctrl('x'))
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "bash make test", model.Snapshot().ModalTitle)
	view := b1View(model)
	require.Contains(t, view, "line 01")
	require.NotContains(t, view, "line 40")

	_, _ = model.Update(tea.KeyPressMsg{Code: 'G', Text: "G"})
	require.Contains(t, b1View(model), "line 40", "end scrolls the output viewer")

	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, 0, model.ModalDepth())
	b1Type(t, model, "x")
	require.Equal(t, "x", model.Composer(), "focus returns to the composer")
}

func TestB1OutputViewerSearchRevealsLine(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	model.AppendBlock(&transcript.Tool{
		Name: "bash", Label: "big", Output: strings.Join(b1OutputLines(60), "\n"),
	})
	model.View()
	b1Press(model, b1Ctrl('x'))
	require.NotContains(t, b1View(model), "line 55")

	_, _ = model.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	b1Type(t, model, "line 55")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Contains(t, b1View(model), "line 55", "viewer search scrolls to its match")
}

func TestB1OutputNoToolShowsToast(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	cmd := b1Press(model, b1Ctrl('x'))
	require.NotNil(t, cmd)
	require.Equal(t, 0, model.ModalDepth())
	b1Drain(model, cmd)
	require.Contains(t, b1View(model), "no tool output to inspect")
}

func TestB1OutputSkipsToolsWithoutOutput(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	model.AppendBlock(&transcript.Tool{Name: "bash", Label: "empty", Output: " "})
	cmd := b1Press(model, b1Ctrl('x'))
	require.NotNil(t, cmd)
	b1Drain(model, cmd)
	require.Contains(t, b1View(model), "no tool output to inspect")
}

func TestB1OutputCommandOpensViewer(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	model.AppendBlock(&transcript.Tool{Name: "grep", Label: "needle", Output: "a\nneedle\nb"})
	model.SetComposer("/output")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "grep needle", model.Snapshot().ModalTitle)
	require.Contains(t, b1View(model), "needle")
}

func TestB1OutputUsesSelectedTool(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	older := &transcript.Tool{Name: "read", Label: "older.txt", Output: "older output\n"}
	newer := &transcript.Tool{Name: "bash", Label: "newer", Output: "newer output\n"}
	model.AppendBlock(older)
	model.AppendBlock(newer)
	model.View()

	model.Viewport().Select(older)
	b1Press(model, b1Ctrl('x'))
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "read older.txt", model.Snapshot().ModalTitle)
	require.Contains(t, b1View(model), "older output")
	require.NotContains(t, b1View(model), "newer output")
}
