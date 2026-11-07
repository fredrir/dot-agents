package app

import (
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/configsource"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// prefsSavedMsg reports the outcome of an asynchronous preferences write.
type prefsSavedMsg struct {
	err error
}

// prefsPath is where display preferences are persisted. It lives beside the
// app state so settings travel with the rest of the dot-agents data.
func (m *Model) prefsPath() string {
	return configsource.DisplayPath(m.deps.Layout)
}

// prefs returns the current display preferences.
func (m *Model) prefs() prefs.Display { return m.display }

// Display returns a copy of the display preferences for settings UIs.
func (m *Model) Display() prefs.Display { return m.display }

// loadDisplay loads preferences from disk, falling back to defaults with a
// persistent warning issue when the file is malformed.
func (m *Model) loadDisplay() {
	display := prefs.Defaults()
	var err error
	switch {
	case m.deps.Prefs != nil:
		display, err = prefs.Validate(*m.deps.Prefs)
	case m.prefsPath() != "":
		display, err = prefs.Load(m.prefsPath())
	default:
	}
	if err != nil {
		display = prefs.Defaults()
		m.addIssue(IssueWarn, "display preferences could not be loaded", err.Error(), true, nil)
	}
	// The environment wins over the persisted value so a screen reader can be
	// turned on without editing display.json. It is intentionally not saved.
	if screenReaderEnv() {
		display.ScreenReader = true
	}
	m.display = display
	m.applyDisplay()
}

// screenReaderEnv reports whether DOT_AGENTS_SCREEN_READER enables the linear
// presentation for this process.
func screenReaderEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DOT_AGENTS_SCREEN_READER"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// setDisplay applies d at runtime and persists it. Invalid values become a
// persistent issue and leave the current preferences untouched.
func (m *Model) setDisplay(d prefs.Display) tea.Cmd {
	if screenReaderEnv() {
		d.ScreenReader = true
	}
	display, err := prefs.Validate(d)
	if err != nil {
		m.addIssue(IssueWarn, "display preferences were not changed", err.Error(), true, nil)
		return nil
	}
	m.display = display
	m.applyDisplay()
	return m.savePrefs()
}

// SetDisplay applies and persists display preferences. Phase B settings
// dialogs and tests use it; runtime failures are reported as issues.
func (m *Model) SetDisplay(d prefs.Display) tea.Cmd { return m.setDisplay(d) }

// applyDisplay pushes the display preferences into live model state.
func (m *Model) applyDisplay() {
	m.showThinking = m.display.Thinking
	m.showTools = m.display.Tools
	m.applyTheme()
	m.rebuildKeymap()
}

// applyTheme rebuilds the theme from the preference and terminal background.
func (m *Model) applyTheme() {
	dark := m.dark
	switch m.display.Theme {
	case prefs.ThemeDark:
		dark = true
	case prefs.ThemeLight:
		dark = false
	case prefs.ThemeAuto:
	}
	t := theme.New(dark)
	m.theme = t
	m.md = markdown.New(t)
	m.input.SetTheme(t)
}

// setTerminalDark records the terminal background and reapplies an auto theme.
func (m *Model) setTerminalDark(dark bool) {
	m.dark = dark
	m.applyTheme()
}

// rebuildKeymap compiles the configured bindings, falling back to defaults with
// a visible warning when the configuration is invalid.
func (m *Model) rebuildKeymap() {
	keys, err := keymap.From(m.display.Keybindings)
	if err == nil {
		if m.keymapIssue != 0 {
			m.resolveIssue(m.keymapIssue)
			m.keymapIssue = 0
		}
		m.keys = keys
		return
	}
	m.keys = keymap.Default()
	if m.keymapIssue != 0 {
		m.resolveIssue(m.keymapIssue)
	}
	m.keymapIssue = m.addIssue(IssueWarn, "invalid keybindings; using defaults", err.Error(), true, nil)
}

// KeyHint returns the first key bound to action, for hints and tests.
func (m *Model) KeyHint(action keymap.Action) string { return m.keys.Hint(action) }

// savePrefs writes the current display preferences asynchronously.
func (m *Model) savePrefs() tea.Cmd {
	path, display := m.prefsPath(), m.display
	if screenReaderEnv() {
		// The environment is a per-process override; never persist it.
		display.ScreenReader = false
	}
	if path == "" {
		return nil
	}
	return func() tea.Msg {
		return prefsSavedMsg{err: prefs.Save(path, display)}
	}
}

// readingWidth clamps the preferred reading column to the terminal. Width 0
// means the 108 cell default; narrow terminals still get the full available
// width rather than overflowing.
func readingWidth(preferred, terminal int) int {
	available := terminal - 2*sidePadding
	if available < 1 {
		available = 1
	}
	width := preferred
	if width <= 0 {
		width = defaultColumnWidth
	}
	smallest := min(minColumnWidth, available)
	return clamp(width, smallest, available)
}
