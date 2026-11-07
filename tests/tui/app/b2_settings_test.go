package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

func b2OpenSettings(t *testing.T, model *app.Model) {
	t.Helper()
	b2Send(t, model, "ctrl+,")
	require.Equal(t, "Settings", model.Snapshot().ModalTitle)
}

func b2PrefsFile(t *testing.T, home string) string {
	t.Helper()
	return filepath.Join(home, "display.json")
}

func TestB2SettingsThemeWidthAndTogglesPersist(t *testing.T) {
	home := t.TempDir()
	model := b2NewModel(t, app.Deps{
		Catalog: modelCatalog(), Model: "p/m", Layout: paths.Layout{Home: home},
	})
	b2Size(t, model, 100, 30)
	model.SetComposer("draft")
	b2OpenSettings(t, model)

	// Modal input never reaches the composer behind it.
	_, _ = model.Update(tea.PasteMsg{Content: "pasted"})
	_, _ = model.Update(b2KeyPress("z"))
	require.Equal(t, "draft", model.Composer())

	// Theme: auto -> dark.
	b2RunPrefs(t, model, b2Send(t, model, "right"))
	require.Equal(t, prefs.ThemeDark, model.Display().Theme)
	display, err := prefs.Load(b2PrefsFile(t, home))
	require.NoError(t, err)
	require.Equal(t, prefs.ThemeDark, display.Theme)

	// Compact display on.
	b2Send(t, model, "down") // width
	b2Send(t, model, "down") // compact
	b2RunPrefs(t, model, b2Send(t, model, "enter"))
	require.True(t, model.Display().Compact)
	require.True(t, model.Snapshot().Compact)

	// Numeric reading width.
	b2Send(t, model, "up") // width
	b2Send(t, model, "enter")
	b2Type(t, model, "150")
	require.Contains(t, b2PlainView(model), "width: 150")
	b2RunPrefs(t, model, b2Send(t, model, "enter"))
	require.Equal(t, 150, model.Display().Width)
	display, err = prefs.Load(b2PrefsFile(t, home))
	require.NoError(t, err)
	require.Equal(t, 150, display.Width)
	require.True(t, display.Compact)

	// Reduced motion, thinking and tools apply live.
	b2Send(t, model, "down") // compact
	b2Send(t, model, "down") // reduced motion
	b2RunPrefs(t, model, b2Send(t, model, "enter"))
	require.True(t, model.Display().ReducedMotion)
	require.Equal(t, 0, model.Snapshot().Frame)

	b2Send(t, model, "down") // thinking
	b2RunPrefs(t, model, b2Send(t, model, "enter"))
	require.True(t, model.Display().Thinking)
	require.True(t, model.Snapshot().Context.Thinking)

	b2Send(t, model, "down") // tools
	b2RunPrefs(t, model, b2Send(t, model, "enter"))
	require.True(t, model.Display().Tools)
	require.True(t, model.Snapshot().Context.Tools)

	// Notifications default on, toggled off and persisted.
	b2Send(t, model, "down") // notifications
	b2RunPrefs(t, model, b2Send(t, model, "enter"))
	require.False(t, model.Display().Notifications)
	display, err = prefs.Load(b2PrefsFile(t, home))
	require.NoError(t, err)
	require.False(t, display.Notifications)
	require.True(t, display.Thinking)
	require.True(t, display.Tools)

	b2Send(t, model, "esc")
	require.Equal(t, 0, model.ModalDepth())
	require.Equal(t, "draft", model.Composer())
}

func TestB2SettingsWidthAcceptsPasteAndAuto(t *testing.T) {
	home := t.TempDir()
	model := b2NewModel(t, app.Deps{
		Catalog: modelCatalog(), Model: "p/m", Layout: paths.Layout{Home: home},
	})
	b2Size(t, model, 100, 30)
	b2OpenSettings(t, model)
	b2Send(t, model, "down") // width
	b2Send(t, model, "enter")
	_, _ = model.Update(tea.PasteMsg{Content: "120"})
	b2RunPrefs(t, model, b2Send(t, model, "enter"))
	require.Equal(t, 120, model.Display().Width)

	b2Send(t, model, "enter") // clear the number by emptying the draft
	b2Send(t, model, "ctrl+u")
	b2RunPrefs(t, model, b2Send(t, model, "enter"))
	require.Equal(t, 0, model.Display().Width, "empty width means terminal default")
	display, err := prefs.Load(b2PrefsFile(t, home))
	require.NoError(t, err)
	require.Equal(t, 0, display.Width)
}

func TestB2SettingsCommandsOpenFocusedRows(t *testing.T) {
	model := b2NewModel(t, app.Deps{Catalog: modelCatalog(), Model: "p/m"})
	b2Size(t, model, 100, 30)

	model.SetComposer("/theme")
	b2Send(t, model, "enter")
	require.Equal(t, "Settings", model.Snapshot().ModalTitle)
	b2RunPrefs(t, model, b2Send(t, model, "right"))
	require.Equal(t, prefs.ThemeDark, model.Display().Theme)
	b2Send(t, model, "esc")

	model.SetComposer("/width")
	b2Send(t, model, "enter")
	require.Equal(t, "Settings", model.Snapshot().ModalTitle)
	b2Send(t, model, "enter")
	require.Contains(t, b2PlainView(model), "width:", "the width row is focused")
	b2Send(t, model, "esc")
	b2Send(t, model, "esc")

	model.SetComposer("/compact")
	b2RunPrefs(t, model, b2Send(t, model, "enter"))
	require.Equal(t, 0, model.ModalDepth(), "/compact applies directly")
	require.True(t, model.Display().Compact)
}

func TestB2KeybindingsEditorDisablesResetsAndPersists(t *testing.T) {
	home := t.TempDir()
	model := b2NewModel(t, app.Deps{
		Catalog: modelCatalog(), Model: "p/m", Layout: paths.Layout{Home: home},
	})
	b2Size(t, model, 110, 30)
	b2OpenSettings(t, model)
	b2Send(t, model, "end") // Keybindings…
	b2Send(t, model, "enter")
	require.Equal(t, "Keybindings", model.Snapshot().ModalTitle)
	require.Contains(t, b2PlainView(model), "agents", "actions are listed alphabetically")

	// First action is agents. Disable it, save, and observe the live keymap.
	b2Send(t, model, "d")
	b2RunPrefs(t, model, b2Send(t, model, "ctrl+s"))
	keys, present := model.Display().Keybindings["agents"]
	require.True(t, present)
	require.Empty(t, keys)
	require.Empty(t, model.KeyHint(keymap.Agents))
	require.Contains(t, b2PlainView(model), "keybindings saved")

	// Reset restores the default binding.
	b2Send(t, model, "r")
	b2RunPrefs(t, model, b2Send(t, model, "ctrl+s"))
	_, present = model.Display().Keybindings["agents"]
	require.False(t, present)
	require.Equal(t, "ctrl+g", model.KeyHint(keymap.Agents))

	display, err := prefs.Load(b2PrefsFile(t, home))
	require.NoError(t, err)
	require.NotContains(t, display.Keybindings, "agents")

	// A valid capture appends to the defaults and is persisted.
	b2Send(t, model, "a")
	b2Send(t, model, "z")
	b2Send(t, model, "enter")
	b2RunPrefs(t, model, b2Send(t, model, "ctrl+s"))
	keys = model.Display().Keybindings["agents"]
	require.Equal(t, []string{"ctrl+g", "z"}, keys)
	require.Equal(t, "ctrl+g", model.KeyHint(keymap.Agents))
	display, err = prefs.Load(b2PrefsFile(t, home))
	require.NoError(t, err)
	require.Equal(t, []string{"ctrl+g", "z"}, display.Keybindings["agents"])
}

func TestB2SettingsModelSetupRowOpensWizard(t *testing.T) {
	model := b2NewModel(t, app.Deps{Catalog: modelCatalog(), Model: "p/m"})
	b2Size(t, model, 100, 30)
	b2OpenSettings(t, model)
	b2Send(t, model, "end") // Keybindings…
	b2Send(t, model, "up")  // Model setup…
	require.Contains(t, b2PlainView(model), "Model setup…")
	b2Send(t, model, "enter")
	require.Equal(t, 2, model.ModalDepth())
	require.Equal(t, "Model setup", model.Snapshot().ModalTitle)
	b2Send(t, model, "esc")
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "Settings", model.Snapshot().ModalTitle)
}

func TestB2KeybindingsEditorRejectsInvalidCapture(t *testing.T) {
	home := t.TempDir()
	model := b2NewModel(t, app.Deps{
		Catalog: modelCatalog(), Model: "p/m", Layout: paths.Layout{Home: home},
	})
	b2Size(t, model, 110, 30)
	b2OpenSettings(t, model)
	b2Send(t, model, "end")
	b2Send(t, model, "enter")

	// Capture appends f1, which keymap.From does not understand.
	b2Send(t, model, "a")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyF1})
	b2Send(t, model, "enter")
	b2RunPrefs(t, model, b2Send(t, model, "ctrl+s"))

	require.Equal(t, "ctrl+g", model.KeyHint(keymap.Agents), "invalid mappings never reach the live keymap")
	require.NotContains(t, model.Display().Keybindings, "agents")
	require.Contains(t, b2PlainView(model), "unknown key")

	display, err := prefs.Load(b2PrefsFile(t, home))
	require.NoError(t, err)
	require.NotContains(t, display.Keybindings, "agents")
}

func TestB2SettingsNarrowAndShortTerminal(t *testing.T) {
	model := b2NewModel(t, app.Deps{Catalog: modelCatalog(), Model: "p/m"})
	b2Size(t, model, 40, 10)
	b2OpenSettings(t, model)
	view := b2PlainView(model)
	require.Contains(t, view, "Theme")
	b2LineWidths(t, view, 40)

	b2Send(t, model, "end") // keybindings row
	require.Contains(t, b2PlainView(model), "Keybindings")
	b2Send(t, model, "enter")
	b2Send(t, model, "end") // last action
	view = b2PlainView(model)
	require.Contains(t, view, "toggle-tools", "the selected action stays visible")
	b2LineWidths(t, view, 40)
}

func TestB2InvalidKeybindingsWarnAtStartup(t *testing.T) {
	display := prefs.Defaults()
	display.Keybindings = map[string][]string{"send": {"bogus+key"}}
	model := b2NewModel(t, app.Deps{
		Prefs: &display, Catalog: modelCatalog(), Model: "p/m",
	})
	found := false
	for _, issue := range model.Issues() {
		if issue.Kind == app.IssueWarn && strings.Contains(issue.Text, "keybindings") {
			found = true
		}
	}
	require.True(t, found)
	require.Equal(t, "enter", model.KeyHint(keymap.Send))
}

func TestB2SettingsSaveFailureReportsIssue(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home-is-a-file")
	require.NoError(t, os.WriteFile(home, []byte("blocker"), 0o600))
	model := b2NewModel(t, app.Deps{
		Catalog: modelCatalog(), Model: "p/m", Layout: paths.Layout{Home: home},
	})
	b2Size(t, model, 100, 30)
	b2OpenSettings(t, model)
	b2RunPrefs(t, model, b2Send(t, model, "right"))
	require.Equal(t, prefs.ThemeDark, model.Display().Theme, "the live display still changes")

	found := false
	for _, issue := range model.Issues() {
		if issue.Kind == app.IssueError && strings.Contains(issue.Text, "display preferences could not be saved") {
			found = true
		}
	}
	require.True(t, found, "a failed write surfaces as an issue")
}
