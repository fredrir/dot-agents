package keymap_test

// Regression tests for terminal accessibility of the default keymap: every
// action must stay discoverable, app-local actions must remain real keymap
// actions (so help and remapping see them), and no default may depend on a
// ctrl+shift chord that plain terminals collapse.

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/keymap"
)

// accessibleAppLocalActions are the bindings the app handles itself rather
// than exposing as a visible single-key command. They used to be hardcoded;
// they are keymap actions so help, settings and remapping stay truthful.
var accessibleAppLocalActions = []struct {
	action keymap.Action
	hint   string
	label  string
}{
	{keymap.Palette, "ctrl+k", "command palette"},
	{keymap.DismissIssue, "alt+x", "dismiss failure banner"},
	{keymap.ThinkingLevel, "shift+tab", "cycle thinking level"},
	{keymap.Queue, "alt+enter", "queue message"},
	{keymap.QueueRecall, "alt+up", "recall queued message"},
	{keymap.QueueEdit, "ctrl+q", "edit queued message"},
}

func TestAccessibleEveryActionIsHintable(t *testing.T) {
	m := keymap.Default()
	actions := m.Actions()
	require.NotEmpty(t, actions)
	for _, action := range actions {
		require.NotEmptyf(t, m.Keys(action), "%s has no default key", action)
		require.NotEmptyf(t, m.Hint(action), "%s has no reachable hint", action)
		require.NotContainsf(t, m.Hint(action), " ", "%s hint must be one key: %q", action, m.Hint(action))
	}
}

func TestAccessibleAppLocalActionsAreKeymapActions(t *testing.T) {
	m := keymap.Default()
	for _, want := range accessibleAppLocalActions {
		looked, ok := keymap.Lookup(string(want.action))
		require.Truef(t, ok, "%s is not a keymap action", want.action)
		require.Equal(t, want.action, looked)
		require.Equalf(t, want.hint, m.Hint(want.action),
			"%s must be documented as %s (%s)", want.action, want.hint, want.label)

		action, ok := m.Action(want.hint)
		require.Truef(t, ok, "%s hint %q is unbound", want.action, want.hint)
		require.Equalf(t, want.action, action, "%q resolves to %s", want.hint, action)
	}
}

func TestAccessibleNoCtrlShiftDefaultRequiresKitty(t *testing.T) {
	m := keymap.Default()
	for _, action := range m.Actions() {
		for _, key := range m.Keys(action) {
			if !strings.HasPrefix(key, "ctrl+shift+") {
				continue
			}
			// A ctrl+shift default is only acceptable when the action also
			// has a portable binding and the hint advertises that one, so a
			// terminal without the Kitty protocol is never left without a way
			// to reach the action.
			require.NotEqualf(t, key, m.Hint(action),
				"%s advertises the ctrl+shift chord %q that plain terminals collapse", action, key)
			portable := false
			for _, other := range m.Keys(action) {
				if !strings.HasPrefix(other, "ctrl+shift+") {
					portable = true
					break
				}
			}
			require.Truef(t, portable, "%s only has ctrl+shift keys %v", action, m.Keys(action))

			// The unshifted chord must not silently run a different action.
			base, shifted := strings.CutPrefix(key, "ctrl+shift+")
			require.True(t, shifted)
			collapsed := "ctrl+" + base
			other, bound := m.Action(collapsed)
			require.Falsef(t, bound, "%s %q collapses to %q (%s)", action, key, collapsed, other)
		}
	}
}

func TestAccessibleOverridesFollowConfiguredBindings(t *testing.T) {
	// Users may rebind or disable actions; the hint must follow the override
	// instead of keeping a stale hardcoded key. Empty means no hint, which the
	// help dialog renders as an em dash rather than an invisible action.
	m, err := keymap.From(map[string][]string{
		"palette":        {"ctrl+shift+p"},
		"dismiss-issue":  {},
		"thinking-level": {"ctrl+shift+t"},
	})
	require.NoError(t, err)
	require.Equal(t, "ctrl+shift+p", m.Hint(keymap.Palette))
	require.Empty(t, m.Hint(keymap.DismissIssue))
	require.Equal(t, "ctrl+shift+t", m.Hint(keymap.ThinkingLevel))
}
