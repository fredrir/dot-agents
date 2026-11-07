package welcome_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/welcome"
)

func view(st welcome.Status, width, height int, controls []welcome.Control) []string {
	return welcome.Render(theme.New(true), st, width, height, controls)
}

func joined(lines []string) string {
	return strings.Join(lines, "\n")
}

func userPath(t *testing.T, parts ...string) string {
	t.Helper()
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	return filepath.Join(append([]string{home}, parts...)...)
}

func TestDefaultControlsCoverTheEssentials(t *testing.T) {
	controls := welcome.DefaultControls()
	require.Len(t, controls, 6)

	got := make(map[string]string, len(controls))
	for _, control := range controls {
		got[control.Label] = control.Keys
	}
	require.Equal(t, "enter", got["send"])
	require.Equal(t, "/", got["commands"])
	require.Equal(t, "?", got["help"])
	require.Equal(t, "ctrl+f", got["search"])
	require.Equal(t, "ctrl+g", got["agents"])
	require.Equal(t, "ctrl+,", got["preferences"])
}

func TestMissingConfigExplainsWhatToFix(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "settings.json")
	problem := "settings.json: providers: at least one required"
	st := welcome.Status{
		Version:    "v0.1.0",
		Cwd:        userPath(t, "projects", "dot-agents"),
		ConfigPath: configPath,
		Problem:    problem,
		Configured: false,
		Provider:   "",
		Model:      "",
		Thinking:   "",
		Session:    "",
		Agent:      "",
		Providers:  0,
		Models:     0,
		Warnings:   nil,
	}

	lines := view(st, 100, 30, welcome.DefaultControls())
	require.Len(t, lines, 30)
	text := joined(lines)

	require.Contains(t, text, "dot-agents")
	require.Contains(t, text, "v0.1.0")
	require.Contains(t, text, "No model configured")
	require.Contains(t, text, configPath)
	require.Contains(t, text, problem)
	require.Contains(t, text, "ctrl+,")
	require.Contains(t, text, "/setup")
	require.NotContains(t, text, "dot-agents setup", "first-run guidance must only name real controls")
	require.Contains(t, text, `"providers"`)
	require.Contains(t, text, "openai-completions")
	require.Contains(t, text, "~/projects/dot-agents")
	require.Contains(t, text, "Controls")
	for _, control := range welcome.DefaultControls() {
		require.Contains(t, text, control.Keys)
		require.Contains(t, text, control.Label)
	}
}

func TestMissingConfigWithoutAProblemStillSaysWhatIsMissing(t *testing.T) {
	text := joined(view(welcome.Status{ConfigPath: "/tmp/settings.json"}, 100, 24, nil))
	require.Contains(t, text, "No model configured")
	require.Contains(t, text, "no provider or model is configured")
}

func TestConfiguredShowsTheSessionSummary(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "settings.json")
	st := welcome.Status{
		Version:    "v0.1.0",
		Model:      "openai/gpt-5",
		Provider:   "openai",
		Thinking:   "high",
		Session:    "0123456789abcdef",
		Agent:      "lead",
		Cwd:        userPath(t, "projects", "dot-agents"),
		ConfigPath: configPath,
		Configured: true,
		Providers:  2,
		Models:     7,
		Warnings:   []string{"model catalog is stale", "thinking level is unsupported"},
		Problem:    "could not start a session: model unavailable",
		Working:    true,
	}

	lines := view(st, 100, 30, welcome.DefaultControls())
	require.Len(t, lines, 30)
	text := joined(lines)

	require.NotContains(t, text, "No model configured")
	require.Contains(t, text, "dot-agents")
	require.Contains(t, text, "v0.1.0")
	require.Contains(t, text, "● working")
	require.Contains(t, text, "openai/gpt-5")
	require.Contains(t, text, "openai")
	require.Contains(t, text, "high")
	require.Contains(t, text, "01234567")
	require.NotContains(t, text, "0123456789abcdef")
	require.Contains(t, text, "lead")
	require.Contains(t, text, "2 providers")
	require.Contains(t, text, "7 models")
	require.Contains(t, text, "~/projects/dot-agents")
	require.Contains(t, text, configPath)
	require.Contains(t, text, "model catalog is stale")
	require.Contains(t, text, "thinking level is unsupported")
	require.Contains(t, text, "could not start a session: model unavailable")
	require.Contains(t, text, "Controls")
}

func TestNarrowWidthsTruncateSafely(t *testing.T) {
	st := welcome.Status{
		Version:    "v0.1.0",
		Model:      "openai/gpt-5",
		Provider:   "openai",
		Thinking:   "high",
		Session:    "0123456789abcdef",
		Agent:      "lead",
		Cwd:        userPath(t, "projects", "dot-agents"),
		ConfigPath: "/tmp/settings.json",
		Configured: true,
		Providers:  2,
		Models:     7,
	}
	missing := welcome.Status{
		ConfigPath: "/tmp/settings.json",
		Problem:    "providers: at least one required",
		Cwd:        userPath(t, "projects", "dot-agents"),
	}

	for _, width := range []int{1, 2, 5, 8, 12, 20, 32, 48} {
		for _, status := range []welcome.Status{st, missing} {
			lines := view(status, width, 24, welcome.DefaultControls())
			require.Len(t, lines, 24, "width %d", width)
			for i, line := range lines {
				require.LessOrEqual(t, xansi.StringWidth(line), width, "width %d line %d: %q", width, i, line)
				require.NotContains(t, line, "\n")
			}
		}
	}
}

func TestSmallHeightsKeepTheTopSummary(t *testing.T) {
	st := welcome.Status{
		ConfigPath: "/home/someone/.config/dot-agents/settings.json",
		Cwd:        "/home/someone/projects/dot-agents",
		Problem:    "providers: at least one required",
	}
	for _, height := range []int{1, 2, 3, 4, 5, 6, 8} {
		lines := view(st, 80, height, welcome.DefaultControls())
		require.Len(t, lines, height, "height %d", height)
		text := joined(lines)
		require.Contains(t, text, "dot-agents", "height %d", height)
		if height >= 2 {
			require.Contains(t, text, "No model configured", "height %d", height)
		}
	}
}

func TestContentIsVerticallyCenteredWhenThereIsRoom(t *testing.T) {
	st := welcome.Status{
		Model:      "openai/gpt-5",
		Provider:   "openai",
		Cwd:        "/tmp/project",
		Configured: true,
	}
	lines := view(st, 80, 30, welcome.DefaultControls())
	first, last := -1, -1
	for i, line := range lines {
		if xansi.StringWidth(line) > 0 {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	require.Greater(t, first, 0)
	require.Less(t, last, len(lines)-1)
	require.InDelta(t, first, len(lines)-1-last, 1)
}

func TestControlsCanBeFiltered(t *testing.T) {
	st := welcome.Status{Model: "openai/gpt-5", Provider: "openai", Configured: true}
	text := joined(view(st, 100, 24, []welcome.Control{{Keys: "ctrl+x", Label: "only action"}}))
	require.Contains(t, text, "Controls")
	require.Contains(t, text, "ctrl+x")
	require.Contains(t, text, "only action")
	require.NotContains(t, text, "preferences")

	without := joined(view(st, 100, 24, nil))
	require.NotContains(t, without, "Controls")
	require.NotContains(t, without, "preferences")
}

func TestFirstRunGuidanceNamesRealSetupControls(t *testing.T) {
	st := welcome.Status{
		ConfigPath: "/tmp/settings.json",
		Problem:    "no provider or model is configured",
	}
	text := joined(view(st, 100, 30, welcome.DefaultControls()))
	require.Contains(t, text, "ctrl+,")
	require.Contains(t, text, "/setup")
	require.Contains(t, text, st.ConfigPath)
	require.NotContains(t, text, "dot-agents setup")

	for _, width := range []int{20, 32, 48, 72} {
		text := joined(view(st, width, 24, welcome.DefaultControls()))
		require.NotContains(t, text, "dot-agents setup", "width %d", width)
	}
}

func TestTinyHeightKeepsControlsOrHint(t *testing.T) {
	st := welcome.Status{
		ConfigPath: "/tmp/settings.json",
		Problem:    "providers: at least one required",
	}
	lines := view(st, 40, 12, welcome.DefaultControls())
	require.Len(t, lines, 12)
	text := joined(lines)

	require.Contains(t, text, "No model configured")
	require.Contains(t, text, "/setup", "first-run guidance survives a short screen")
	require.Contains(t, text, st.ConfigPath)
	// The layout must not spend its last rows on blank centering while every
	// control and the final hint were dropped.
	require.Contains(t, text, "Once configured", "the final hint is kept")
	require.Contains(t, text, "send", "at least one control row is kept")

	for i, line := range lines {
		require.LessOrEqual(t, xansi.StringWidth(line), 40, "line %d", i)
	}
	require.NotEqual(t, "", strings.TrimSpace(lines[0]), "the first row is used")
}

func TestRenderRejectsAnEmptyArea(t *testing.T) {
	require.Nil(t, welcome.Render(nil, welcome.Status{}, 80, 24, nil))
	require.Nil(t, view(welcome.Status{}, 0, 24, nil))
	require.Nil(t, view(welcome.Status{}, 80, 0, nil))
}
