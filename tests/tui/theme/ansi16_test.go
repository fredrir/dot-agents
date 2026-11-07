package theme_test

// ANSI-16 is the most degraded color profile that still carries color. The
// terminal owns the exact RGB values for indexes 0-15, so this test uses the
// xterm assignments every common terminal starts from. Text roles must stay
// readable on the terminal background, on Surface and on Selected; when a
// hue cannot do that, the render palette deliberately gives up the hue.

import (
	"image/color"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func TestANSI16ProfileMaintainsContrast(t *testing.T) {
	for _, dark := range []bool{true, false} {
		name := "light"
		terminal := "#FFFFFF"
		if dark {
			name = "dark"
			terminal = "#000000"
		}
		t.Run(name, func(t *testing.T) {
			th := theme.NewForProfile(dark, colorprofile.ANSI)
			backgrounds := []struct {
				name string
				bg   color.Color
			}{
				{"terminal", lipgloss.Color(terminal)},
				{"surface", th.Surface.GetBackground()},
				{"selected", th.Selected.GetBackground()},
			}
			roles := []struct {
				name  string
				style lipgloss.Style
			}{
				{"Text", th.Text},
				{"Muted", th.Muted},
				{"Faint", th.Faint},
				{"Accent", th.Accent},
				{"Agent", th.Agent},
				{"Success", th.Success},
				{"Warning", th.Warning},
				{"Error", th.Error},
			}
			for _, role := range roles {
				for _, bg := range backgrounds {
					got := contrast(role.style.GetForeground(), bg.bg)
					require.GreaterOrEqualf(t, got, 4.5,
						"%s %s on %s = %.2f:1", name, role.name, bg.name, got)
				}
			}

			// Selection still gets a distinct background, so it is not color
			// alone: rows also carry markers/bold at the call sites.
			require.NotEqual(t, th.Surface.GetBackground(), th.Selected.GetBackground())
		})
	}
}
