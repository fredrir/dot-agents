package app_test

// B1 tests for the generated help dialog.

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

func TestB1HelpListsKeybindingsCommandsModesAndTips(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 120, 40)

	require.Nil(t, b1Press(model, tea.KeyPressMsg{Code: '?', Text: "?"}))
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "help", model.Snapshot().ModalTitle)

	wants := []string{
		"Keybindings", "Composer", "Navigation", "Inspect", "Agents & sessions", "Display",
		"Slash commands", "/search", "/history", "/copy", "/help", "Modes", "smart", "normal", "plan", "auto",
		"ctrl+f", "ctrl+r", "ctrl+x", "alt+c",
	}
	seen := map[string]bool{}
	collect := func() {
		view := b1View(model)
		for _, want := range wants {
			if strings.Contains(view, want) {
				seen[want] = true
			}
		}
	}
	collect()
	for range 8 {
		_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
		collect()
	}
	for _, want := range wants {
		require.True(t, seen[want], "help contains %q", want)
	}

	// End jumps to the tips, home returns to the top.
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	require.Contains(t, b1View(model), "shift+drag selects text in most terminals")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyHome})
	require.Contains(t, b1View(model), "Keybindings")

	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, 0, model.ModalDepth())
}

func TestB1HelpShowsRemappedKeys(t *testing.T) {
	display := prefs.Defaults()
	display.Keybindings = map[string][]string{"search": {"ctrl+shift+f"}}
	model := b1NewModel(t, app.Deps{Prefs: &display})
	b1Size(t, model, 120, 40)

	b1Press(model, tea.KeyPressMsg{Code: '?', Text: "?"})
	view := b1View(model)
	require.Contains(t, view, "ctrl+shift+f")
	require.Contains(t, view, "(remapped)")
}

func TestB1HelpFitsShortAndNarrowTerminals(t *testing.T) {
	for _, size := range []struct{ width, height int }{{36, 10}, {60, 14}, {24, 8}} {
		model := b1NewModel(t, app.Deps{})
		b1Size(t, model, size.width, size.height)
		b1Press(model, tea.KeyPressMsg{Code: '?', Text: "?"})
		require.Equal(t, 1, model.ModalDepth(), "%dx%d", size.width, size.height)
		view := model.View().Content
		lines := strings.Split(strings.TrimRight(view, "\n"), "\n")
		require.Len(t, lines, size.height, "%dx%d: one line per terminal row", size.width, size.height)
		for _, line := range lines {
			require.LessOrEqual(t, xansi.StringWidth(line), size.width, "%dx%d line width", size.width, size.height)
		}
	}
}

func TestB1HelpCommandOpensDialog(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	model.SetComposer("/help")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "help", model.Snapshot().ModalTitle)
	require.Contains(t, b1View(model), "Keybindings")
}
