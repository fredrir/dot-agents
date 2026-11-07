package app_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

// b2NewModel builds a TUI with no live session.
func b2NewModel(t *testing.T, deps app.Deps) *app.Model {
	t.Helper()
	if deps.Cwd == "" {
		deps.Cwd = t.TempDir()
	}
	if deps.Layout.Home == "" {
		deps.Layout = paths.Layout{Home: t.TempDir()}
	}
	if deps.Catalog == nil {
		deps.Catalog = emptyCatalog()
	}
	model := app.New(t.Context(), deps)
	t.Cleanup(func() { model.Shutdown(t.Context()) })
	return model
}

func b2Size(t *testing.T, model *app.Model, width, height int) {
	t.Helper()
	_, _ = model.Update(tea.WindowSizeMsg{Width: width, Height: height})
}

// b2KeyPress builds a deterministic key message without text for modified keys,
// matching what the terminal sends.
func b2KeyPress(name string) tea.KeyPressMsg {
	switch name {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome}
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd}
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace}
	case "ctrl+,":
		return tea.KeyPressMsg{Code: ',', Mod: tea.ModCtrl}
	case "ctrl+s":
		return tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	case "ctrl+shift+e":
		return tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl | tea.ModShift}
	default:
		runes := []rune(name)
		return tea.KeyPressMsg{Code: runes[0], Text: name}
	}
}

func b2Send(t *testing.T, model *app.Model, name string) tea.Cmd {
	t.Helper()
	_, cmd := model.Update(b2KeyPress(name))
	return cmd
}

func b2Type(t *testing.T, model *app.Model, text string) {
	t.Helper()
	for _, r := range text {
		_, _ = model.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

// b2RunPrefs executes one preference/probe/loader command and folds its
// messages back into the model. Commands returned by Update are deliberately
// not executed: they include the animation tick, which would never settle. It
// must not be used with commands that open a live session.
func b2RunPrefs(t *testing.T, model *app.Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, inner := range batch {
			b2RunPrefs(t, model, inner)
		}
		return
	}
	if msg == nil {
		return
	}
	_, _ = model.Update(msg)
}

func b2PlainView(model *app.Model) string {
	return xansi.Strip(model.View().Content)
}

func b2LineWidths(t *testing.T, view string, width int) {
	t.Helper()
	for _, line := range strings.Split(strings.TrimRight(view, "\n"), "\n") {
		require.LessOrEqual(t, xansi.StringWidth(line), width, "line %q is wider than %d", xansi.Strip(line), width)
	}
}

// b2ModelServer is an OpenAI-compatible endpoint that lists two models. The
// wizard's real models.Probe runs against it, so the test covers wiring as
// well as the dialog.
func b2ModelServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"id":"m1"},{"id":"m2"}]}`)
	}))
	t.Cleanup(server.Close)
	return server
}

// b2FillOnboarding walks the wizard pages with typed values and runs the probe.
func b2FillOnboarding(t *testing.T, model *app.Model, baseURL string) {
	t.Helper()
	require.Equal(t, "Model setup", model.Snapshot().ModalTitle)
	b2Send(t, model, "enter") // intro
	b2Type(t, model, "p")
	b2Send(t, model, "enter") // -> base URL
	b2Type(t, model, baseURL)
	b2Send(t, model, "enter") // -> API type
	b2Send(t, model, "enter") // keep the default, -> API key
	b2Type(t, model, "sk-test")
	b2Send(t, model, "enter") // -> models
	b2Type(t, model, "m1, m2")
	probe := b2Send(t, model, "enter") // validate and start the probe
	require.NotNil(t, probe, "entering the model list starts validation")
	b2RunPrefs(t, model, probe)
	b2Send(t, model, "enter") // -> review
}

func TestB2UnconfiguredWelcomeDoesNotAutoOpenOnboarding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	model := b2NewModel(t, app.Deps{Catalog: emptyCatalog(), ConfigPath: path})
	b2Size(t, model, 100, 24)

	require.Equal(t, 0, model.ModalDepth(), "first run keeps the welcome screen")
	view := b2PlainView(model)
	require.Contains(t, view, "No model configured")

	_, _ = model.Update(tea.KeyPressMsg{Code: ',', Mod: tea.ModCtrl})
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "Model setup", model.Snapshot().ModalTitle)
	require.Contains(t, b2PlainView(model), "Set up a model")

	b2Send(t, model, "esc")
	require.Equal(t, 0, model.ModalDepth())
}

func TestB2SetupCommandOpensWizard(t *testing.T) {
	model := b2NewModel(t, app.Deps{Catalog: emptyCatalog()})
	b2Size(t, model, 100, 24)
	model.SetComposer("/setup")
	b2Send(t, model, "enter")

	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "Model setup", model.Snapshot().ModalTitle)
	require.Empty(t, model.Composer(), "the slash command is consumed")
}

func TestB2OnboardingSaveWritesConfigAndUpdatesCatalog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "settings.json")
	model := b2NewModel(t, app.Deps{Catalog: emptyCatalog(), ConfigPath: path})
	b2Size(t, model, 100, 30)

	b2Send(t, model, "ctrl+,")
	require.Equal(t, "Model setup", model.Snapshot().ModalTitle)
	b2FillOnboarding(t, model, b2ModelServer(t).URL+"/v1")

	// Enter on the review page emits the save event. The app writes the config,
	// rebuilds the catalog, closes the wizard and returns the session command.
	saveCmd := b2Send(t, model, "enter")
	require.NotNil(t, saveCmd, "a successful save reopens the session")

	file, err := config.Load(path)
	require.NoError(t, err)
	require.Equal(t, "p/m1", file.Model)
	require.ElementsMatch(t, []string{"m1", "m2"}, []string{file.Providers["p"].Models[0].ID, file.Providers["p"].Models[1].ID})

	require.Equal(t, 0, model.ModalDepth(), "the wizard closes only after the save succeeds")
	status := model.WelcomeStatus()
	require.True(t, status.Configured)
	require.Equal(t, "p", status.Provider)
	require.Equal(t, "m1", status.Model)
	require.Equal(t, 2, status.Models)
	require.Empty(t, status.Problem)
	require.Empty(t, model.Issues())
}

func TestB2OnboardingSaveFailureKeepsWizardAndRetryIssue(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("not a directory"), 0o600))
	path := filepath.Join(blocker, "settings.json")
	model := b2NewModel(t, app.Deps{Catalog: emptyCatalog(), ConfigPath: path})
	b2Size(t, model, 100, 30)

	b2Send(t, model, "ctrl+,")
	b2FillOnboarding(t, model, b2ModelServer(t).URL+"/v1")
	// Skip validation from the review page and try to save into a file path.
	b2Send(t, model, "x")
	b2Send(t, model, "enter")

	require.Equal(t, 1, model.ModalDepth(), "a failed save keeps the wizard open")
	require.Equal(t, "Model setup", model.Snapshot().ModalTitle)
	require.NoFileExists(t, path)

	issues := model.Issues()
	require.NotEmpty(t, issues)
	found := false
	for _, issue := range issues {
		if strings.Contains(issue.Text, "model setup could not be saved") {
			found = true
			require.True(t, issue.Retryable)
		}
	}
	require.True(t, found, "the save failure is a retryable issue")
}

func TestB2ConfiguredCtrlCommaOpensSettings(t *testing.T) {
	model := b2NewModel(t, app.Deps{Catalog: modelCatalog(), Model: "p/m"})
	b2Size(t, model, 100, 30)
	b2Send(t, model, "ctrl+,")

	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "Settings", model.Snapshot().ModalTitle)
	require.Contains(t, b2PlainView(model), "Theme")
	require.Contains(t, b2PlainView(model), "Model setup…")
}
