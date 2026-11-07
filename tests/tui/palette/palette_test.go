package palette_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/palette"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func testPalette() *palette.Model {
	m := &palette.Model{}
	m.Open("test", "pick", []palette.Item{
		{Title: "alpha", Hint: "first", Value: "a"},
		{Title: "beta", Hint: "second", Value: "b"},
		{Title: "gamma", Hint: "third", Value: "c"},
	}, false, "")
	return m
}

func stripped(lines []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = xansi.Strip(line)
	}
	return out
}

func TestRenderMarksSelectedRow(t *testing.T) {
	m := testPalette()
	th := theme.NewForProfile(true, colorprofile.TrueColor)
	lines := m.Render(th, 40)
	plain := stripped(lines)
	require.Len(t, lines, 3)
	for i, line := range lines {
		require.Equal(t, 40, xansi.StringWidth(line), "line %d keeps the palette width", i)
	}
	require.Contains(t, plain[0], "› ")
	require.NotContains(t, plain[1], "› ")
	require.NotEqual(t, plain[0], plain[1])
	require.Regexp(t, regexp.MustCompile(`\x1b\[1(;|m)`), lines[0], "the selected row is bold")

	// Reserving the marker column keeps every title aligned.
	column := func(line, title string) int {
		before, _, found := strings.Cut(line, title)
		require.True(t, found, "title %q is rendered", title)
		return xansi.StringWidth(before)
	}
	for i, title := range []string{"alpha", "beta", "gamma"} {
		require.Equal(t, column(plain[0], "alpha"), column(plain[i], title))
	}
}

func TestSelectedRowStaysDistinctWithoutColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := testPalette()
	th := theme.New(true)
	lines := m.Render(th, 40)
	plain := stripped(lines)
	raw := strings.Join(lines, "\n")

	require.NotContains(t, raw, "\x1b[38;", "no foreground colors in monochrome mode")
	require.NotContains(t, raw, "\x1b[48;", "no background colors in monochrome mode")
	require.Contains(t, plain[0], "› ", "selection is marked by a glyph")
	require.NotEqual(t, plain[0], plain[1], "the selected row differs from its neighbour without color")
	require.Regexp(t, regexp.MustCompile(`\x1b\[1(;|m)`), lines[0], "bold survives monochrome mode")
	for i, line := range lines {
		require.Equal(t, 40, xansi.StringWidth(line), "line %d keeps the palette width", i)
	}
}

func TestSelectedRowStaysDistinctInANSI(t *testing.T) {
	m := testPalette()
	th := theme.NewForProfile(true, colorprofile.ANSI)
	lines := m.Render(th, 40)
	plain := stripped(lines)
	require.Contains(t, plain[0], "› ")
	require.NotEqual(t, plain[0], plain[1], "the selected row differs from its neighbour in 16-color mode")
	require.NotEqual(t, th.Surface.GetBackground(), th.Selected.GetBackground())
	for i, line := range lines {
		require.Equal(t, 40, xansi.StringWidth(line), "line %d keeps the palette width", i)
	}
}
