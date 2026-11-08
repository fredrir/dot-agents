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

type prefsSavedMsg struct {
	err error
}

func (m *Model) prefsPath() string {
	return configsource.DisplayPath(m.deps.Layout)
}

func (m *Model) prefs() prefs.Display { return m.display }

func (m *Model) Display() prefs.Display { return m.display }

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
		m.addIssue(IssueWarn, "display preferences could not be loaded: "+err.Error(), true, nil)
	}
	if screenReaderEnv() {
		display.ScreenReader = true
	}
	m.display = display
	m.applyDisplay()
}

func screenReaderEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DOT_AGENTS_SCREEN_READER"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func (m *Model) setDisplay(d prefs.Display) tea.Cmd {
	if screenReaderEnv() {
		d.ScreenReader = true
	}
	display, err := prefs.Validate(d)
	if err != nil {
		m.addIssue(IssueWarn, "display preferences were not changed: "+err.Error(), true, nil)
		return nil
	}
	m.display = display
	m.applyDisplay()
	return m.savePrefs()
}

func (m *Model) SetDisplay(d prefs.Display) tea.Cmd { return m.setDisplay(d) }

func (m *Model) applyDisplay() {
	m.showThinking = m.display.Thinking
	m.showTools = m.display.Tools
	m.applyTheme()
	m.rebuildKeymap()
}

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

func (m *Model) setTerminalDark(dark bool) {
	m.dark = dark
	m.applyTheme()
}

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
	m.keymapIssue = m.addIssue(IssueWarn, "invalid keybindings; using defaults: "+err.Error(), true, nil)
}

func (m *Model) KeyHint(action keymap.Action) string { return m.keys.Hint(action) }

func (m *Model) savePrefs() tea.Cmd {
	path, display := m.prefsPath(), m.display
	if screenReaderEnv() {
		display.ScreenReader = false
	}
	if path == "" {
		return nil
	}
	return func() tea.Msg {
		return prefsSavedMsg{err: prefs.Save(path, display)}
	}
}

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
