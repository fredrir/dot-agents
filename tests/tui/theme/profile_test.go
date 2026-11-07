package theme_test

import (
	"image/color"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func TestNewForProfileQuantizesColors(t *testing.T) {
	profiles := []struct {
		name    string
		profile colorprofile.Profile
		basic   bool
	}{
		{name: "ansi", profile: colorprofile.ANSI, basic: true},
		{name: "ansi256", profile: colorprofile.ANSI256, basic: false},
	}
	for _, profile := range profiles {
		for _, dark := range []bool{true, false} {
			name := profile.name
			if dark {
				name += "/dark"
			} else {
				name += "/light"
			}
			t.Run(name, func(t *testing.T) {
				th := theme.NewForProfile(dark, profile.profile)
				require.False(t, th.NoColor)
				require.True(t, th.ColorEnabled())
				require.Equal(t, profile.profile, th.Profile)
				require.Equal(t, theme.NewForProfile(dark, colorprofile.TrueColor).Palette, th.Palette,
					"the canonical palette stays available for HTML export")

				faint := th.Faint.GetForeground()
				surface := th.Surface.GetBackground()
				selected := th.Selected.GetBackground()
				require.NotEqual(t, surface, selected, "selected background must differ from the normal background")
				require.NotEqual(t, faint, surface, "Faint must not disappear into the background")

				if profile.basic {
					_, ok := faint.(xansi.BasicColor)
					require.True(t, ok, "ANSI colors must be basic 16-color values, got %T", faint)
					_, ok = surface.(xansi.BasicColor)
					require.True(t, ok, "ANSI background must be a basic 16-color value, got %T", surface)
					_, ok = selected.(xansi.BasicColor)
					require.True(t, ok, "ANSI selection must be a basic 16-color value, got %T", selected)
				} else {
					_, ok := faint.(xansi.IndexedColor)
					require.True(t, ok, "ANSI256 colors must be indexed values, got %T", faint)
					_, ok = surface.(xansi.IndexedColor)
					require.True(t, ok, "ANSI256 background must be an indexed value, got %T", surface)
					_, ok = selected.(xansi.IndexedColor)
					require.True(t, ok, "ANSI256 selection must be an indexed value, got %T", selected)
				}

				require.NotContains(t, th.Faint.Render("hint"), "38;2;", "profile colors must not be re-expanded to truecolor")
				require.NotContains(t, th.Selected.Render("row"), "48;2;", "profile backgrounds must not be re-expanded to truecolor")
			})
		}
	}
}

func TestANSI256ProfileMaintainsContrast(t *testing.T) {
	for _, dark := range []bool{true, false} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			th := theme.NewForProfile(dark, colorprofile.ANSI256)
			backgrounds := map[string]color.Color{
				"surface":  th.Surface.GetBackground(),
				"selected": th.Selected.GetBackground(),
			}
			styles := map[string]lipgloss.Style{
				"Text": th.Text, "Muted": th.Muted, "Faint": th.Faint,
				"Accent": th.Accent, "Agent": th.Agent, "Success": th.Success,
				"Warning": th.Warning, "Error": th.Error,
			}
			for role, style := range styles {
				for bgName, bg := range backgrounds {
					got := contrast(style.GetForeground(), bg)
					require.GreaterOrEqualf(t, got, 4.5, "%s %s on %s = %.2f:1", name, role, bgName, got)
				}
			}
		})
	}
}
