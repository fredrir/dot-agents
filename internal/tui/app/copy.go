package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/palette"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func (m *Model) b1Copy() tea.Cmd {
	text, ok := m.b1CopyText()
	if !ok || strings.TrimSpace(text) == "" {
		return m.notify("nothing to copy", toastInfo)
	}
	lines := len(strings.Split(text, "\n"))
	label := fmt.Sprintf("copied %d lines", lines)
	if lines == 1 {
		label = "copied 1 line"
	}
	return tea.Batch(tea.SetClipboard(text), m.notify(label, toastInfo))
}

func (m *Model) b1CopyText() (string, bool) {
	ctx := m.renderContext(m.b1TranscriptWidth())
	if block := m.viewport().Selected(); block != nil {
		if text, ok := b1RenderBlockText(block, ctx); ok {
			return text, true
		}
	}
	blocks := m.blocks()
	for i := len(blocks) - 1; i >= 0; i-- {
		if _, ok := blocks[i].(*transcript.Prose); !ok {
			continue
		}
		if text, ok := b1RenderBlockText(blocks[i], ctx); ok {
			return text, true
		}
	}
	return "", false
}

func b1RenderBlockText(block transcript.Block, ctx transcript.Context) (string, bool) {
	switch block.(type) {
	case *transcript.Prose, *transcript.User, *transcript.Tool,
		*transcript.Notice, *transcript.Failure, *transcript.Marker:
	default:
		return "", false
	}
	lines := block.Render(ctx)
	for i := range lines {
		lines[i] = xansi.Strip(lines[i])
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n"), true
}

func init() {
	registerAction(keymap.Copy, func(m *Model) tea.Cmd { return m.b1Copy() })
	registerCommand(palette.Item{Title: "/copy", Hint: "selected block", Value: "copy"}, func(m *Model) tea.Cmd {
		return m.b1Copy()
	})
}
