package welcome_test

import (
	"os"
	"path/filepath"
	"strconv"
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
	return xansi.Strip(strings.Join(lines, "\n"))
}

// nonblank drops the padding rows so the block's copy can be compared without
// depending on where it was centered.
func nonblank(lines []string) []string {
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(xansi.Strip(line)) != "" {
			kept = append(kept, xansi.Strip(line))
		}
	}
	return kept
}

func requireAtMostThree(t *testing.T, lines []string) {
	t.Helper()
	require.LessOrEqual(t, len(nonblank(lines)), 3, "the welcome screen is at most three lines: %q", nonblank(lines))
}

func userPath(t *testing.T, parts ...string) string {
	t.Helper()
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	return filepath.Join(append([]string{home}, parts...)...)
}

func unconfigured() welcome.Status {
	return welcome.Status{
		Version:    "v0.1.0",
		Cwd:        "",
		ConfigPath: "/home/someone/.config/dot-agents/settings.json",
		Problem:    "settings.json: providers: at least one required",
		Configured: false,
	}
}

func configured() welcome.Status {
	return welcome.Status{
		Version:    "v0.1.0",
		Model:      "openai/gpt-5",
		Provider:   "openai",
		Thinking:   "high",
		Session:    "0123456789abcdef",
		Agent:      "lead",
		Cwd:        "",
		ConfigPath: "/home/someone/.config/dot-agents/settings.json",
		Configured: true,
		Providers:  2,
		Models:     7,
		Mode:       "smart",
		ModeHint:   "auto inside the workspace; asks at the boundary",
		ModeKeys:   "alt+m",
	}
}

func TestDefaultControlsCoverTheActionRow(t *testing.T) {
	controls := welcome.DefaultControls()
	require.Len(t, controls, 4)

	got := make(map[string]string, len(controls))
	for _, control := range controls {
		got[control.Label] = control.Keys
	}
	require.Equal(t, "enter", got["send"])
	require.Equal(t, "ctrl+,", got["preferences"])
	require.Equal(t, "?", got["help"])
	require.Equal(t, "esc", got["cancel"])
}

func TestUnconfiguredIsThreeLines(t *testing.T) {
	st := unconfigured()
	st.Cwd = userPath(t, "projects", "dot-agents")

	lines := view(st, 80, 24, welcome.DefaultControls())
	require.Len(t, lines, 24)
	require.Equal(t, []string{
		"dot-agents v0.1.0",
		"No model configured",
		"ctrl+, set up a model   ? help",
	}, nonblank(lines))

	text := joined(lines)
	require.NotContains(t, text, "settings.json")
	require.NotContains(t, text, "providers")
	require.NotContains(t, text, "problem")
	require.NotContains(t, text, "cwd")
	require.NotContains(t, text, "Controls")
	require.NotContains(t, text, "To fix")
	require.NotContains(t, text, "dot-agents setup")
}

func TestConfiguredIsThreeLines(t *testing.T) {
	st := configured()
	st.Cwd = userPath(t, "projects", "dot-agents")

	lines := view(st, 80, 24, welcome.DefaultControls())
	require.Len(t, lines, 24)
	require.Equal(t, []string{
		"dot-agents v0.1.0",
		"openai/gpt-5 high, ~/projects/dot-agents",
		"enter send   ? help",
	}, nonblank(lines))
	requireAtMostThree(t, lines)

	// Only the current state stays on the empty screen; catalog, mode,
	// session and config facts belong to help and settings.
	text := joined(lines)
	for _, gone := range []string{
		"provider", "catalog", "session", "mode", "modes",
		"config", "Controls", "working", "Type a message",
	} {
		require.NotContains(t, text, gone, "welcome must not repeat %q", gone)
	}
}

func TestWorkingIsThreeLines(t *testing.T) {
	st := configured()
	st.Working = true
	st.Cwd = userPath(t, "projects", "dot-agents")

	lines := view(st, 80, 24, welcome.DefaultControls())
	require.Len(t, lines, 24)
	require.Equal(t, []string{
		"dot-agents v0.1.0",
		"opening session",
		"esc cancel   ? help",
	}, nonblank(lines))
	require.NotContains(t, joined(lines), "openai/gpt-5")
}

func TestConfigErrorStaysActionable(t *testing.T) {
	st := unconfigured()
	st.ConfigPath = "/home/someone/.config/dot-agents/init.lua"
	st.Problem = "init.lua:1: '}' expected"

	lines := view(st, 80, 24, welcome.DefaultControls())
	require.Equal(t, []string{
		"dot-agents v0.1.0",
		"No model configured",
		"ctrl+, set up a model   ? help",
	}, nonblank(lines))
	require.NotContains(t, joined(lines), "'}' expected", "the error itself belongs to the issue banner")
}

func TestModelRowJoinsSparseFacts(t *testing.T) {
	cases := []struct {
		name string
		st   welcome.Status
		want string
	}{
		{"model only", welcome.Status{Model: "GPT", Cwd: "~/p"}, "GPT, ~/p"},
		{"model and thinking", welcome.Status{Model: "GPT", Thinking: "high", Cwd: "~/p"}, "GPT high, ~/p"},
		{"thinking only", welcome.Status{Thinking: "high", Cwd: "~/p"}, "high, ~/p"},
		{"cwd only", welcome.Status{Cwd: "~/p"}, "~/p"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			st := test.st
			st.Configured = true
			lines := view(st, 80, 24, nil)
			require.Contains(t, nonblank(lines), test.want)
			requireAtMostThree(t, lines)
		})
	}
}

func TestActionIsVisibleAtEveryKeySize(t *testing.T) {
	statuses := []struct {
		name   string
		st     welcome.Status
		action string
	}{
		{"unconfigured", unconfigured(), "ctrl+,"},
		{"configured", configured(), "enter"},
		{"working", func() welcome.Status { st := configured(); st.Working = true; return st }(), "esc"},
	}
	sizes := []struct{ width, height int }{{80, 24}, {40, 12}, {24, 8}}

	for _, status := range statuses {
		for _, size := range sizes {
			t.Run(status.name+"/"+strconv.Itoa(size.width)+"x"+strconv.Itoa(size.height), func(t *testing.T) {
				lines := view(status.st, size.width, size.height, welcome.DefaultControls())
				require.Len(t, lines, size.height)
				requireAtMostThree(t, lines)
				text := joined(lines)
				require.Contains(t, text, status.action, "the primary action must survive a short terminal")
				for i, line := range lines {
					require.LessOrEqual(t, xansi.StringWidth(line), size.width, "line %d: %q", i, line)
				}
				if size.width >= 40 {
					require.Contains(t, text, "? help")
				}
			})
		}
	}
}

func TestUnconfiguredNarrowActionKeepsTheKey(t *testing.T) {
	lines := nonblank(view(unconfigured(), 20, 8, nil))
	require.Equal(t, []string{
		"dot-agents v0.1.0",
		"No model configured",
		"ctrl+, set up",
	}, lines, "the setup key and its verb survive without an ellipsis")

	lines = nonblank(view(unconfigured(), 12, 8, nil))
	require.Equal(t, "ctrl+,", lines[len(lines)-1], "the key is the last thing to go")
}

func TestAtMostThreeLinesAtEverySize(t *testing.T) {
	statuses := make([]welcome.Status, 0, 3)
	statuses = append(statuses, unconfigured(), configured())
	working := configured()
	working.Working = true
	statuses = append(statuses, working)

	for _, width := range []int{1, 2, 5, 8, 12, 20, 24, 32, 40, 48, 80, 100, 200} {
		for _, height := range []int{1, 2, 3, 4, 5, 6, 8, 12, 24, 30, 60} {
			for _, st := range statuses {
				lines := view(st, width, height, welcome.DefaultControls())
				require.Len(t, lines, height, "%dx%d", width, height)
				requireAtMostThree(t, lines)
				for i, line := range lines {
					require.LessOrEqual(t, xansi.StringWidth(line), width, "%dx%d line %d: %q", width, height, i, line)
					require.NotContains(t, line, "\n")
					require.NotContains(t, line, string(rune(0x00b7)), "the welcome screen does not use middle dots")
				}
			}
		}
	}
}

func TestSmallHeightsKeepTheTopLines(t *testing.T) {
	st := unconfigured()
	for height := 1; height <= 5; height++ {
		lines := view(st, 80, height, welcome.DefaultControls())
		require.Len(t, lines, height, "height %d", height)
		text := joined(lines)
		require.Contains(t, text, "dot-agents", "height %d", height)
		if height >= 2 {
			require.Contains(t, text, "No model configured", "height %d", height)
		}
		if height >= 3 {
			require.Contains(t, text, "ctrl+, set up a model", "height %d", height)
		}
	}
}

func TestContentIsVerticallyCenteredWhenThereIsRoom(t *testing.T) {
	lines := view(configured(), 80, 30, welcome.DefaultControls())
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

func TestLiveKeyHintsAreShown(t *testing.T) {
	controls := []welcome.Control{
		{Keys: "ctrl+enter", Label: "send"},
		{Keys: "ctrl+p", Label: "preferences"},
		{Keys: "f1", Label: "help"},
		{Keys: "alt+x", Label: "cancel"},
	}

	configuredLines := view(configured(), 80, 24, controls)
	require.Contains(t, joined(configuredLines), "ctrl+enter send   f1 help")

	working := configured()
	working.Working = true
	require.Contains(t, joined(view(working, 80, 24, controls)), "alt+x cancel   f1 help")

	require.Contains(t, joined(view(unconfigured(), 80, 24, controls)), "ctrl+p set up a model   f1 help")

	// Missing controls fall back to the documented defaults instead of
	// dropping the primary action.
	require.Contains(t, joined(view(configured(), 80, 24, nil)), "enter send   ? help")
}

func TestNarrowWidthsTruncateSafely(t *testing.T) {
	working := configured()
	working.Working = true
	statuses := []welcome.Status{configured(), unconfigured(), working}

	for _, width := range []int{1, 2, 5, 8, 12, 20, 32, 48} {
		for _, status := range statuses {
			lines := view(status, width, 24, welcome.DefaultControls())
			require.Len(t, lines, 24, "width %d", width)
			requireAtMostThree(t, lines)
			for i, line := range lines {
				require.LessOrEqual(t, xansi.StringWidth(line), width, "width %d line %d: %q", width, i, line)
				require.NotContains(t, line, "\n")
			}
		}
	}
}

func TestRenderRejectsAnEmptyArea(t *testing.T) {
	require.Nil(t, welcome.Render(nil, welcome.Status{}, 80, 24, nil))
	require.Nil(t, view(welcome.Status{}, 0, 24, nil))
	require.Nil(t, view(welcome.Status{}, 80, 0, nil))
}
