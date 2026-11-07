package theme_test

import (
	"os"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// unsetColorEnv clears every variable New reacts to, restoring the original
// environment after the test.
func unsetColorEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"NO_COLOR", "CLICOLOR", "CLICOLOR_FORCE", "COLORTERM", "TERM"} {
		old, ok := os.LookupEnv(key)
		require.NoError(t, os.Unsetenv(key))
		t.Cleanup(func() {
			if ok {
				_ = os.Setenv(key, old)
				return
			}
			_ = os.Unsetenv(key)
		})
	}
}

func TestNewDefaultsToTrueColor(t *testing.T) {
	unsetColorEnv(t)
	th := theme.New(true)
	require.False(t, th.NoColor)
	require.Equal(t, colorprofile.TrueColor, th.Profile)
	require.True(t, theme.ColorEnabled())
	require.Contains(t, th.Faint.Render("hint"), "38;2;")
	require.NotNil(t, th.Color(th.Palette.Accent))
}

func TestNewUsesEnvironmentProfile(t *testing.T) {
	cases := []struct {
		name    string
		term    string
		color   string
		profile colorprofile.Profile
	}{
		{name: "ansi256", term: "xterm-256color", profile: colorprofile.ANSI256},
		{name: "ansi", term: "xterm", profile: colorprofile.ANSI},
		{name: "truecolor overrides term", term: "xterm-256color", color: "truecolor", profile: colorprofile.TrueColor},
		{name: "24bit", term: "xterm", color: "24bit", profile: colorprofile.TrueColor},
		{name: "unset defaults truecolor", profile: colorprofile.TrueColor},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			unsetColorEnv(t)
			if tc.term != "" {
				t.Setenv("TERM", tc.term)
			}
			if tc.color != "" {
				t.Setenv("COLORTERM", tc.color)
			}
			th := theme.New(true)
			require.Equal(t, tc.profile, th.Profile)
			require.Equal(t, tc.profile > colorprofile.ASCII, th.ColorEnabled())
		})
	}
}

func TestNewHonorsNoColorEnvironment(t *testing.T) {
	cases := []struct {
		name  string
		key   string
		value string
	}{
		{name: "NO_COLOR", key: "NO_COLOR", value: "1"},
		{name: "NO_COLOR zero", key: "NO_COLOR", value: "0"},
		{name: "NO_COLOR empty", key: "NO_COLOR", value: ""},
		{name: "CLICOLOR zero", key: "CLICOLOR", value: "0"},
		{name: "TERM dumb", key: "TERM", value: "dumb"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			unsetColorEnv(t)
			t.Setenv(tc.key, tc.value)

			th := theme.New(true)
			require.True(t, th.NoColor)
			require.False(t, th.ColorEnabled())
			require.False(t, theme.ColorEnabled())
			require.Equal(t, colorprofile.ASCII, th.Profile)

			for name, style := range map[string]lipgloss.Style{
				"text": th.Text, "faint": th.Faint, "accent": th.Accent,
				"surface": th.Surface, "selected": th.Selected,
			} {
				require.Equal(t, lipgloss.NoColor{}, style.GetForeground(), "%s foreground", name)
				require.Equal(t, lipgloss.NoColor{}, style.GetBackground(), "%s background", name)
				require.NotContains(t, style.Render("x"), "\x1b[", "%s must not emit ANSI color", name)
			}

			// Attributes may remain so reduced-color mode still has emphasis.
			require.True(t, th.Thinking.GetItalic())
			require.Contains(t, th.Thinking.Render("x"), "\x1b[3m")
			require.Nil(t, th.Color(th.Palette.Accent), "cursor colors fall back to the terminal default")
		})
	}
}
