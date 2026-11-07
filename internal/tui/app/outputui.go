package app

// Tool output viewer (phase B1).
//
// ctrl+x and /output open the full-screen viewer for the selected tool block,
// falling back to the newest tool with captured output. The viewer itself owns
// scrolling, its own search, copy and close; the shell only picks the block and
// pushes the modal.

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/output"
	"github.com/fredrir/dot-agents/internal/tui/palette"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

// b1OpenOutput opens the output viewer for the selected or newest viewable tool.
func (m *Model) b1OpenOutput() tea.Cmd {
	if m.modal() != nil {
		return nil
	}
	tool := b1ViewableTool(m.viewport().Selected())
	if tool == nil {
		blocks := m.blocks()
		for i := len(blocks) - 1; i >= 0; i-- {
			if candidate := b1ViewableTool(blocks[i]); candidate != nil {
				tool = candidate
				break
			}
		}
	}
	if tool == nil {
		return m.notify("no tool output to inspect", toastWarn)
	}
	title := strings.TrimSpace(strings.TrimSpace(tool.Name) + " " + strings.TrimSpace(tool.Label))
	if title == "" {
		title = "tool output"
	}
	lines := strings.Split(tool.Output, "\n")
	return m.pushModal(output.New(title, lines))
}

func b1ViewableTool(block transcript.Block) *transcript.Tool {
	tool, ok := block.(*transcript.Tool)
	if !ok || !tool.Viewable() {
		return nil
	}
	return tool
}

func init() {
	registerAction(keymap.Output, func(m *Model) tea.Cmd { return m.b1OpenOutput() })
	registerCommand(palette.Item{Title: "/output", Hint: "tool output", Value: "output"}, func(m *Model) tea.Cmd {
		return m.b1OpenOutput()
	})
}
