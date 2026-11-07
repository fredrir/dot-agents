package theme_test

// Complementary ANSI-16 accessibility checks. ansi16_test covers the text
// roles against every background; this file covers the selection pair itself
// and the requirement that a 16-color theme never emits a higher-color value.

import (
	"strconv"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func TestAccessibleANSI16SelectionTextContrast(t *testing.T) {
	for _, dark := range []bool{true, false} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			th := theme.NewForProfile(dark, colorprofile.ANSI)
			bg := th.Selected.GetBackground()
			require.NotNil(t, bg)
			for _, role := range []struct {
				name  string
				style lipgloss.Style
			}{
				{"Selected", th.Selected},
				{"SelectedAccent", th.SelectedAccent},
			} {
				fg := role.style.GetForeground()
				require.NotNilf(t, fg, "%s %s has no foreground", name, role.name)
				require.GreaterOrEqualf(t, contrast(fg, bg), 4.5,
					"%s %s on selection = %.2f:1", name, role.name, contrast(fg, bg))
			}
			// Selection must still be distinguishable from the normal surface.
			require.NotEqual(t, th.Surface.GetBackground(), bg)
		})
	}
}

func TestAccessibleANSI16RenderPaletteStaysInRange(t *testing.T) {
	for _, dark := range []bool{true, false} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			p := theme.NewForProfile(dark, colorprofile.ANSI).RenderPalette
			for field, value := range map[string]string{
				"Text": p.Text, "Muted": p.Muted, "Faint": p.Faint, "Rule": p.Rule,
				"Surface": p.Surface, "Selected": p.Selected, "Accent": p.Accent,
				"Agent": p.Agent, "Success": p.Success, "Warning": p.Warning,
				"Error": p.Error, "Code": p.Code, "Inline": p.Inline, "Link": p.Link,
			} {
				index, err := strconv.Atoi(value)
				require.NoErrorf(t, err, "%s %s is not a numeric index: %q", name, field, value)
				require.GreaterOrEqualf(t, index, 0, "%s %s index", name, field)
				require.Lessf(t, index, 16, "%s %s must stay in the 16-color range", name, field)
			}
		})
	}
}

func TestAccessibleANSI16TextRolesContrast(t *testing.T) {
	for _, dark := range []bool{true, false} {
		name := "light"
		terminal := "15"
		if dark {
			name = "dark"
			terminal = "0"
		}
		t.Run(name, func(t *testing.T) {
			th := theme.NewForProfile(dark, colorprofile.ANSI)
			backgrounds := []struct {
				name string
				bg   ansi.BasicColor
			}{
				{"terminal", ansi.BasicColor(a11yBasicIndex(t, terminal))},
				{"surface", th.Surface.GetBackground().(ansi.BasicColor)},
				{"selected", th.Selected.GetBackground().(ansi.BasicColor)},
			}
			roles := []struct {
				name  string
				value string
			}{
				{"Text", th.RenderPalette.Text},
				{"Muted", th.RenderPalette.Muted},
				{"Faint", th.RenderPalette.Faint},
				{"Accent", th.RenderPalette.Accent},
				{"Agent", th.RenderPalette.Agent},
				{"Success", th.RenderPalette.Success},
				{"Warning", th.RenderPalette.Warning},
				{"Error", th.RenderPalette.Error},
				{"Inline", th.RenderPalette.Inline},
				{"Link", th.RenderPalette.Link},
			}
			for _, role := range roles {
				fg := ansi.BasicColor(a11yBasicIndex(t, role.value))
				for _, background := range backgrounds {
					got := contrast(fg, background.bg)
					require.GreaterOrEqualf(t, got, 4.5,
						"%s %s on %s = %.2f:1", name, role.name, background.name, got)
				}
			}
		})
	}
}

func a11yBasicIndex(t *testing.T, value string) uint8 {
	t.Helper()
	index, err := strconv.Atoi(value)
	require.NoError(t, err)
	require.GreaterOrEqual(t, index, 0)
	require.Less(t, index, 16)
	return uint8(index)
}
