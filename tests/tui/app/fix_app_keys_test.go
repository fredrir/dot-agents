package app_test

// App polish: the shell's own keys (command palette, dismiss issue, thinking
// level) are keymap actions now, so they can be remapped, documented in help
// and tested without the Kitty keyboard protocol.

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

func TestFixAppLocalKeysAreKeymapActions(t *testing.T) {
	m := keymap.Default()
	for _, want := range []struct {
		key    string
		action keymap.Action
	}{
		{"ctrl+k", keymap.Palette},
		{"alt+x", keymap.DismissIssue},
		{"shift+tab", keymap.ThinkingLevel},
	} {
		action, ok := m.Action(want.key)
		require.True(t, ok, "%s is a binding", want.key)
		require.Equal(t, want.action, action, "%s maps to %s", want.key, want.action)
		require.Equal(t, []string{want.key}, m.Keys(want.action))
		require.Equal(t, want.key, m.Hint(want.action))
	}

	// No default may share a key with another action, and none may use a
	// ctrl+shift chord that collapses on a plain terminal.
	owners := map[string][]keymap.Action{}
	for _, action := range m.Actions() {
		for _, key := range m.Keys(action) {
			owners[key] = append(owners[key], action)
		}
	}
	for _, action := range []keymap.Action{keymap.Palette, keymap.DismissIssue, keymap.ThinkingLevel} {
		for _, key := range m.Keys(action) {
			require.Equal(t, []keymap.Action{action}, owners[key], "%s keeps %q to itself", action, key)
			require.NotContains(t, key, "ctrl+shift+", "%s must survive a plain terminal", action)
		}
	}
}

func TestFixAppLocalKeysRemapAndDispatch(t *testing.T) {
	display := prefs.Defaults()
	display.ReducedMotion = true
	display.Keybindings = map[string][]string{
		"palette":        {"alt+k"},
		"dismiss-issue":  {"ctrl+x"},
		"thinking-level": {"alt+t"},
	}
	model := b1NewModel(t, app.Deps{Prefs: &display})
	b1Size(t, model, 100, 24)
	require.Equal(t, "alt+k", model.KeyHint(keymap.Palette))
	require.Equal(t, "ctrl+x", model.KeyHint(keymap.DismissIssue))

	b1Press(model, tea.KeyPressMsg{Code: 'k', Mod: tea.ModAlt})
	require.Equal(t, "commands", model.Snapshot().ModalTitle, "alt+k opens the palette after remapping")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, 0, model.ModalDepth())

	model.AddIssue(app.IssueWarn, "warning", "", true, nil)
	b1Press(model, tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	require.Empty(t, model.Issues(), "ctrl+x dismisses the issue after remapping")
}

func TestFixAppHelpDocumentsLocalKeys(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 120, 40)
	b1Press(model, tea.KeyPressMsg{Code: '?', Text: "?"})
	require.Equal(t, "help", model.Snapshot().ModalTitle)

	seen := map[string]bool{}
	collect := func() {
		view := b1View(model)
		for _, want := range []string{
			"ctrl+k", "alt+x", "shift+tab",
			"command palette", "dismiss failure banner", "cycle thinking level",
		} {
			if strings.Contains(view, want) {
				seen[want] = true
			}
		}
	}
	collect()
	for range 12 {
		_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
		collect()
	}
	for _, want := range []string{
		"ctrl+k", "alt+x", "shift+tab",
		"command palette", "dismiss failure banner", "cycle thinking level",
	} {
		require.True(t, seen[want], "help documents %q", want)
	}
}

func TestFixAppSlashCommandHintsFollowKeymap(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	b1Press(model, tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
	b1Type(t, model, "dismiss")
	model.View()
	view := b1View(model)
	require.Contains(t, view, "/dismiss")
	require.Contains(t, view, "alt+x", "the /dismiss hint follows the dismiss-issue binding")
}
