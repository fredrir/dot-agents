package theme_test

import (
	"image/color"
	"math"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// WCAG 2.x contrast ratio for two opaque colors.
func contrast(a, b color.Color) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func luminance(c color.Color) float64 {
	r, g, b, _ := c.RGBA()
	channel := func(v uint32) float64 {
		s := float64(v) / 65535
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(r) + 0.7152*channel(g) + 0.0722*channel(b)
}

func paletteColor(t *testing.T, p theme.Palette, field func(theme.Palette) string) color.Color {
	t.Helper()
	return lipgloss.Color(field(p))
}

func TestPaletteContrast(t *testing.T) {
	cases := []struct {
		name string
		dark bool
		bg   string
	}{
		{name: "dark", dark: true, bg: "#000000"},
		{name: "light", dark: false, bg: "#FFFFFF"},
	}
	fields := []struct {
		name string
		get  func(theme.Palette) string
	}{
		{"Text", func(p theme.Palette) string { return p.Text }},
		{"Muted", func(p theme.Palette) string { return p.Muted }},
		{"Faint", func(p theme.Palette) string { return p.Faint }},
		{"Accent", func(p theme.Palette) string { return p.Accent }},
		{"Agent", func(p theme.Palette) string { return p.Agent }},
		{"Success", func(p theme.Palette) string { return p.Success }},
		{"Warning", func(p theme.Palette) string { return p.Warning }},
		{"Error", func(p theme.Palette) string { return p.Error }},
		{"Inline", func(p theme.Palette) string { return p.Inline }},
		{"Link", func(p theme.Palette) string { return p.Link }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.NewForProfile(tc.dark, colorprofile.TrueColor).Palette
			backgrounds := []struct {
				name  string
				value string
			}{
				{"terminal", tc.bg},
				{"surface", p.Surface},
				{"selected", p.Selected},
			}
			for _, field := range fields {
				fg := paletteColor(t, p, field.get)
				for _, bg := range backgrounds {
					got := contrast(fg, lipgloss.Color(bg.value))
					require.GreaterOrEqualf(t, got, 4.5,
						"%s %s on %s: %s on %s = %.2f:1",
						tc.name, field.name, bg.name, field.get(p), bg.value, got)
				}
			}

			// The contrast floor must not flatten the hierarchy.
			base := lipgloss.Color(tc.bg)
			text := contrast(lipgloss.Color(p.Text), base)
			muted := contrast(lipgloss.Color(p.Muted), base)
			faint := contrast(lipgloss.Color(p.Faint), base)
			require.Greaterf(t, text, muted, "%s Text (%.2f) must be brighter than Muted (%.2f)", tc.name, text, muted)
			require.Greaterf(t, muted, faint, "%s Muted (%.2f) must be brighter than Faint (%.2f)", tc.name, muted, faint)
		})
	}
}
