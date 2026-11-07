package keymap_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/keymap"
)

var allActions = []keymap.Action{
	keymap.Send, keymap.Newline, keymap.Cancel, keymap.Quit, keymap.Clear, keymap.Help,
	keymap.Commands, keymap.History, keymap.Search, keymap.SearchNext, keymap.SearchPrev,
	keymap.ToggleThinking, keymap.ToggleTools, keymap.Expand, keymap.Output, keymap.Agents,
	keymap.Timeline, keymap.Mode, keymap.Plan, keymap.Rewind, keymap.Sessions, keymap.Export,
	keymap.Preferences, keymap.ScrollUp, keymap.ScrollDown, keymap.PageUp, keymap.PageDown,
	keymap.Bottom, keymap.Back, keymap.QueueEdit, keymap.Queue, keymap.QueueRecall,
	keymap.Retry, keymap.Attach, keymap.Shell, keymap.Editor, keymap.Complete, keymap.Copy,
	keymap.Interrupt,
}

func TestDefaultsCoverEveryAction(t *testing.T) {
	m := keymap.Default()
	for _, action := range allActions {
		require.NotEmpty(t, m.Keys(action), "action %s has no default", action)
		require.NotEmpty(t, m.Hint(action), "action %s has no hint", action)
		require.Equal(t, string(action), keymap.Name(action))

		looked, ok := keymap.Lookup(string(action))
		require.True(t, ok, "action %s is not known", action)
		require.Equal(t, action, looked)
	}

	require.GreaterOrEqual(t, len(m.Actions()), len(allActions))
	require.True(t, slices.IsSorted(m.Actions()))
	require.Contains(t, m.Actions(), keymap.Attach)

	require.Empty(t, m.Overrides(), "the default map has no overrides")
}

func TestDefaultsResolveExpectedKeys(t *testing.T) {
	m := keymap.Default()
	cases := []struct {
		key    string
		action keymap.Action
	}{
		{"enter", keymap.Send},
		{"shift+enter", keymap.Newline},
		{"ctrl+j", keymap.Newline},
		{"alt+enter", keymap.Queue},
		{"alt+up", keymap.QueueRecall},
		{"esc", keymap.Cancel},
		{"ctrl+d", keymap.Quit},
		{"ctrl+c", keymap.Clear},
		{"?", keymap.Help},
		{"/", keymap.Commands},
		{"ctrl+r", keymap.History},
		{"ctrl+f", keymap.Search},
		{"n", keymap.SearchNext},
		{"N", keymap.SearchPrev},
		{"ctrl+t", keymap.ToggleThinking},
		{"ctrl+o", keymap.ToggleTools},
		{"ctrl+e", keymap.Expand},
		{"ctrl+x", keymap.Output},
		{"ctrl+g", keymap.Agents},
		{"ctrl+y", keymap.Timeline},
		{"alt+m", keymap.Mode},
		{"ctrl+m", keymap.Mode},
		{"alt+p", keymap.Plan},
		{"alt+w", keymap.Rewind},
		{"alt+s", keymap.Sessions},
		{"alt+e", keymap.Export},
		{"ctrl+,", keymap.Preferences},
		{"ctrl+up", keymap.ScrollUp},
		{"ctrl+down", keymap.ScrollDown},
		{"pgup", keymap.PageUp},
		{"pgdown", keymap.PageDown},
		{"ctrl+end", keymap.Bottom},
		{"ctrl+q", keymap.QueueEdit},
		{"alt+r", keymap.Retry},
		{"alt+a", keymap.Attach},
		{"!", keymap.Shell},
		{"alt+v", keymap.Editor},
		{"tab", keymap.Complete},
		{"alt+c", keymap.Copy},
		{"alt+i", keymap.Interrupt},
	}
	for _, tc := range cases {
		action, ok := m.Action(tc.key)
		require.True(t, ok, "key %q is unbound", tc.key)
		require.Equal(t, tc.action, action, "key %q", tc.key)
	}

	// esc is intentionally shared by cancel and back. Action picks cancel because it has
	// precedence; Keys still exposes the contextual binding.
	require.Equal(t, []string{"esc"}, m.Keys(keymap.Cancel))
	require.Equal(t, []string{"esc"}, m.Keys(keymap.Back))
	require.Equal(t, "esc", m.Hint(keymap.Back))

	require.Equal(t, "shift+enter", m.Hint(keymap.Newline))
	require.Equal(t, []string{"shift+enter", "ctrl+j"}, m.Keys(keymap.Newline))
	require.Equal(t, "alt+enter", m.Hint(keymap.Queue))
	require.Equal(t, "alt+up", m.Hint(keymap.QueueRecall))
	require.Equal(t, "N", m.Hint(keymap.SearchPrev))
	require.Equal(t, "ctrl+,", m.Hint(keymap.Preferences))
	require.Equal(t, "alt+m", m.Hint(keymap.Mode), "ctrl+m is only a Kitty-protocol alias")
	require.Equal(t, []string{"alt+m", "ctrl+m"}, m.Keys(keymap.Mode))

	// The old unreachable defaults are gone rather than left as aliases.
	for _, key := range []string{"ctrl+p", "ctrl+s", "ctrl+_", "ctrl+shift+c", "ctrl+shift+r", "ctrl+shift+e", "ctrl+shift+i"} {
		_, ok := m.Action(key)
		require.False(t, ok, "key %q must not be a default", key)
	}

	_, ok := m.Action("not-a-key")
	require.False(t, ok)
	_, ok = m.Action("")
	require.False(t, ok)
}

func TestDefaultKeysAreOnlySharedWhereDocumented(t *testing.T) {
	m := keymap.Default()
	owners := make(map[string][]keymap.Action)
	for _, action := range m.Actions() {
		for _, key := range m.Keys(action) {
			owners[key] = append(owners[key], action)
		}
	}
	for key, actions := range owners {
		if key == "esc" {
			require.ElementsMatch(t, []keymap.Action{keymap.Cancel, keymap.Back}, actions)
			continue
		}
		require.Len(t, actions, 1, "key %q is bound to %v", key, actions)
	}
}

// TestDefaultsAvoidCtrlShiftChords guards the plain-xterm/tmux case: terminals
// without the Kitty keyboard protocol report ctrl+shift+letter as the unshifted
// ctrl chord, so ctrl+shift+c would clear or quit instead of copying.
func TestDefaultsAvoidCtrlShiftChords(t *testing.T) {
	m := keymap.Default()
	for _, action := range m.Actions() {
		for _, key := range m.Keys(action) {
			require.False(t, strings.HasPrefix(key, "ctrl+shift+"),
				"default %s uses %q, which collapses on a plain terminal", action, key)
		}
	}
}

// TestDefaultChordsDoNotCollapseWithoutKitty is the fallback invariant if the
// policy above is ever relaxed: a ctrl+shift default must not shadow the chord
// the terminal actually sends.
func TestDefaultChordsDoNotCollapseWithoutKitty(t *testing.T) {
	m := keymap.Default()
	for _, action := range m.Actions() {
		for _, key := range m.Keys(action) {
			base, shifted := strings.CutPrefix(key, "ctrl+shift+")
			if !shifted {
				continue
			}
			collapsed := "ctrl+" + base
			other, bound := m.Action(collapsed)
			require.False(t, bound, "default %s %q collapses to %q (%s)", action, key, collapsed, other)
		}
	}
}

func TestFromAppliesCustomBindings(t *testing.T) {
	m, err := keymap.From(map[string][]string{
		"send":        {"ctrl+enter", "Shift+Enter"},
		"newline":     {"alt+enter"},
		"help":        {"ctrl+h"},
		"search":      {},
		"preferences": {"ctrl+shift+p"},
	})
	require.NoError(t, err)

	require.Equal(t, []string{"ctrl+enter", "shift+enter"}, m.Keys(keymap.Send))
	action, ok := m.Action("ctrl+enter")
	require.True(t, ok)
	require.Equal(t, keymap.Send, action)

	// The old send and help bindings were replaced, not merged.
	_, ok = m.Action("enter")
	require.False(t, ok)
	_, ok = m.Action("?")
	require.False(t, ok)

	// Overriding newline drops its other defaults.
	require.Equal(t, []string{"alt+enter"}, m.Keys(keymap.Newline))
	_, ok = m.Action("ctrl+j")
	require.False(t, ok)
	// queue outranks newline for a shared key, so an old config that still
	// lists alt+enter under newline cannot hide the queue action.
	action, ok = m.Action("alt+enter")
	require.True(t, ok)
	require.Equal(t, keymap.Queue, action)

	// Disabled actions lose their key and hint.
	require.Nil(t, m.Keys(keymap.Search))
	require.Empty(t, m.Hint(keymap.Search))
	_, ok = m.Action("ctrl+f")
	require.False(t, ok)

	require.Equal(t, []string{"ctrl+shift+p"}, m.Keys(keymap.Preferences))
	require.Equal(t, "ctrl+shift+p", m.Hint(keymap.Preferences))

	overrides := m.Overrides()
	require.Equal(t, map[string][]string{
		"send":        {"ctrl+enter", "shift+enter"},
		"newline":     {"alt+enter"},
		"help":        {"ctrl+h"},
		"search":      {},
		"preferences": {"ctrl+shift+p"},
	}, overrides)
	require.Empty(t, overrides["retry"], "untouched defaults are not reported")
	_, reported := overrides["retry"]
	require.False(t, reported)

	// Callers cannot mutate the map through returned slices.
	sendKeys := m.Keys(keymap.Send)
	sendKeys[0] = "ctrl+z"
	require.Equal(t, "ctrl+enter", m.Keys(keymap.Send)[0])
	overrides["send"][0] = "ctrl+y"
	require.Equal(t, "ctrl+enter", m.Keys(keymap.Send)[0])
}

func TestFromDisablesWithNilAndEmptyLists(t *testing.T) {
	m, err := keymap.From(map[string][]string{
		"send":    nil,
		"newline": {},
	})
	require.NoError(t, err)
	require.Nil(t, m.Keys(keymap.Send))
	require.Nil(t, m.Keys(keymap.Newline))
	require.Empty(t, m.Hint(keymap.Send))

	_, ok := m.Action("enter")
	require.False(t, ok)
	_, ok = m.Action("shift+enter")
	require.False(t, ok)

	overrides := m.Overrides()
	require.Equal(t, []string{}, overrides["send"])
	require.NotNil(t, overrides["send"], "disabled actions round-trip as an empty slice")
	require.Equal(t, []string{}, overrides["newline"])
}

func TestFromAcceptsNamedAndRuneKeys(t *testing.T) {
	keys := []string{
		"enter", "esc", "tab", "space", " ", "up", "down", "left", "right",
		"pgup", "pgdown", "home", "end", "delete", "backspace",
		"ctrl+enter", "shift+tab", "alt+space", "ctrl+end", "ctrl+_",
		"?", "N", "n", "!", "/", "ctrl+,", "ctrl+comma", "ctrl+shift+c", "ctrl+up", "ctrl+down",
	}
	for _, key := range keys {
		m, err := keymap.From(map[string][]string{"send": {key}})
		require.NoError(t, err, "key %q", key)
		action, ok := m.Action(key)
		require.True(t, ok, "key %q", key)
		require.Equal(t, keymap.Send, action, "key %q", key)
		require.Len(t, m.Keys(keymap.Send), 1, "key %q", key)
	}
}

func TestFromNormalizesModifierOrderAndCase(t *testing.T) {
	_, err := keymap.From(map[string][]string{
		"copy":   {"SHIFT+CTRL+C"},
		"send":   {"CtrL+Enter"},
		"retry":  {"ALT+r"},
		"bottom": {"Control+End"}, // "control" is not a supported modifier name
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), `action "bottom": invalid key "Control+End": unknown key "Control+End"`)

	m, err := keymap.From(map[string][]string{
		"copy":  {"SHIFT+CTRL+C"},
		"send":  {"CtrL+Enter"},
		"retry": {"ALT+r"},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"ctrl+shift+c"}, m.Keys(keymap.Copy))
	require.Equal(t, []string{"ctrl+enter"}, m.Keys(keymap.Send))
	require.Equal(t, []string{"alt+r"}, m.Keys(keymap.Retry))
}

func TestFromReportsEveryProblem(t *testing.T) {
	m, err := keymap.From(map[string][]string{
		"bogus":   {"x"},
		"send":    {"hyper+x", ""},
		"newline": {"ctrl+enter", "CTRL+ENTER"},
		"copy":    {"ctrl+"},
		"quit":    {"f1"},
		"help":    {"ctrl+ctrl+h"},
	})
	require.Nil(t, m)
	require.Error(t, err)

	for _, want := range []string{
		`unknown action "bogus"`,
		`action "send": invalid key "hyper+x": unknown key "hyper+x"`,
		`action "send": invalid key "": empty key`,
		`action "newline": duplicate key "ctrl+enter"`,
		`action "copy": invalid key "ctrl+": modifier without a key`,
		`action "quit": invalid key "f1": unknown key "f1"`,
		`action "help": invalid key "ctrl+ctrl+h": duplicate modifier "ctrl"`,
	} {
		require.Contains(t, err.Error(), want)
	}
}

func TestFromNilAndEmptyMatchDefaults(t *testing.T) {
	for _, overrides := range []map[string][]string{nil, {}} {
		m, err := keymap.From(overrides)
		require.NoError(t, err)
		require.Empty(t, m.Overrides())
		require.Equal(t, keymap.Default().Keys(keymap.Send), m.Keys(keymap.Send))
	}
}

func TestOverridesRoundTrip(t *testing.T) {
	original, err := keymap.From(map[string][]string{
		"send":        {"ctrl+enter"},
		"newline":     {"ctrl+j"},
		"search":      {},
		"search-next": {},
		"help":        {"ctrl+h", "alt+h"},
	})
	require.NoError(t, err)

	roundTrip, err := keymap.From(original.Overrides())
	require.NoError(t, err)
	require.Equal(t, original.Overrides(), roundTrip.Overrides())
	for _, action := range allActions {
		require.Equal(t, original.Keys(action), roundTrip.Keys(action), "action %s", action)
		require.Equal(t, original.Hint(action), roundTrip.Hint(action), "action %s", action)
	}
	for _, key := range []string{"ctrl+enter", "ctrl+h", "alt+h", "ctrl+j", "enter", "ctrl+f"} {
		originalAction, originalOK := original.Action(key)
		roundTripAction, roundTripOK := roundTrip.Action(key)
		require.Equal(t, originalOK, roundTripOK, "key %q", key)
		require.Equal(t, originalAction, roundTripAction, "key %q", key)
	}
}

func TestLookupAndName(t *testing.T) {
	for _, action := range allActions {
		require.Equal(t, string(action), keymap.Name(action))
	}
	require.Equal(t, "", keymap.Name("bogus"))
	require.Equal(t, "", keymap.Name(""))

	action, ok := keymap.Lookup("queue-edit")
	require.True(t, ok)
	require.Equal(t, keymap.QueueEdit, action)

	_, ok = keymap.Lookup("Send")
	require.False(t, ok, "action names are exact")
	_, ok = keymap.Lookup("bogus")
	require.False(t, ok)
}

func TestZeroMapIsSafe(t *testing.T) {
	var m keymap.Map
	_, ok := m.Action("enter")
	require.False(t, ok)
	require.Nil(t, m.Keys(keymap.Send))
	require.Empty(t, m.Hint(keymap.Send))
	require.Empty(t, m.Overrides())
	require.NotEmpty(t, m.Actions())
}
