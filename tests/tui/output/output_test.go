package output_test

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/output"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func render(m *output.Model, width, height int) []string {
	lines := m.Render(overlay.Env{Width: width, Height: height, Theme: theme.New(true)})
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = xansi.Strip(line)
	}
	return out
}

func press(m *output.Model, msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	return m.Handle(msg)
}

func key(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code} }

func typed(text string) tea.KeyPressMsg {
	r := []rune(text)
	return tea.KeyPressMsg{Code: r[0], Text: text}
}

func clip(t *testing.T, cmd tea.Cmd) string {
	t.Helper()
	require.NotNil(t, cmd, "copy should return a clipboard command")
	return fmt.Sprint(cmd())
}

func numbered(n int) []string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %03d", i+1)
	}
	return lines
}

func TestRenderWrapsAndNumbersLines(t *testing.T) {
	m := output.New("bash", []string{"alpha beta gamma delta", "short"})
	lines := render(m, 14, 6)
	require.Len(t, lines, 6, "Render always fills Env.Height")
	require.Contains(t, lines[0], "1")
	require.Contains(t, lines[0], "alpha beta")
	require.Contains(t, lines[1], "gamma")
	require.Contains(t, lines[2], "delta")
	require.Contains(t, lines[3], "2")
	require.Contains(t, lines[3], "short")
	for i, line := range lines {
		require.LessOrEqual(t, lipgloss.Width(line), 14, "line %d is clipped to Env.Width", i)
	}
}

func TestScrollKeysClampToContent(t *testing.T) {
	m := output.New("out", numbered(100))
	require.Contains(t, render(m, 40, 5)[0], "line 001")

	press(m, key(tea.KeyDown))
	press(m, key(tea.KeyDown))
	press(m, key(tea.KeyDown))
	require.Contains(t, render(m, 40, 5)[0], "line 004")

	for range 200 {
		press(m, key(tea.KeyDown))
	}
	bottom := render(m, 40, 5)
	require.Contains(t, bottom[4], "line 100", "down clamps at the last line")
	require.NotContains(t, bottom[0], "line 101")

	press(m, key(tea.KeyUp))
	require.Contains(t, render(m, 40, 5)[0], "line 095")

	press(m, typed("g"))
	require.Contains(t, render(m, 40, 5)[0], "line 001")
	press(m, key(tea.KeyPgDown))
	require.Contains(t, render(m, 40, 5)[0], "line 005", "a page keeps one line of overlap")
	press(m, key(tea.KeyPgUp))
	require.Contains(t, render(m, 40, 5)[0], "line 001")

	press(m, key(tea.KeyEnd))
	require.Contains(t, render(m, 40, 5)[4], "line 100")
	press(m, tea.KeyPressMsg{Code: tea.KeyHome, Mod: tea.ModCtrl})
	require.Contains(t, render(m, 40, 5)[0], "line 001")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl})
	require.Contains(t, render(m, 40, 5)[4], "line 100")

	press(m, typed("G"))
	require.Contains(t, render(m, 40, 5)[4], "line 100")
}

func TestSearchFindsAndNavigates(t *testing.T) {
	lines := numbered(30)
	lines[2] = "line 003 needle"
	lines[20] = "line 021 needle"
	m := output.New("out", lines)
	render(m, 50, 10)

	press(m, typed("/"))
	press(m, typed("n"))
	press(m, typed("e"))
	press(m, typed("e"))
	press(m, typed("d"))
	press(m, typed("l"))
	press(m, typed("e"))

	view := render(m, 50, 10)
	first := -1
	for i, line := range view {
		if strings.Contains(line, "line 003") {
			first = i
			break
		}
	}
	require.GreaterOrEqual(t, first, 0)
	require.Contains(t, view[first], "needle")
	require.Contains(t, view[first], "▸", "the first match is selected")
	require.Contains(t, xansi.Strip(m.Footer(overlay.Env{Width: 50, Height: 10, Theme: theme.New(true)})), "1/2")

	press(m, key(tea.KeyEnter))
	press(m, typed("n"))
	view = render(m, 50, 10)
	second := -1
	for i, line := range view {
		if strings.Contains(line, "line 021") {
			second = i
			break
		}
	}
	require.GreaterOrEqual(t, second, 0, "the second match is revealed")
	require.Contains(t, view[second], "needle")
	require.Contains(t, view[second], "▸")

	press(m, typed("N"))
	view = render(m, 50, 10)
	require.Contains(t, view[0], "line 003")
	require.Contains(t, view[0], "▸")

	// A search that finds nothing still reports a stable count and leaves the view alive.
	press(m, typed("/"))
	press(m, typed("z"))
	press(m, typed("z"))
	footer := xansi.Strip(m.Footer(overlay.Env{Width: 50, Height: 10, Theme: theme.New(true)}))
	require.Contains(t, footer, "0/0")
}

func TestCopyCurrentLineAndVisibleScreen(t *testing.T) {
	m := output.New("out", []string{"first line", "second line", "third line"})
	render(m, 30, 3)

	press(m, tea.MouseClickMsg{X: 0, Y: 1, Button: tea.MouseLeft})
	_, cmd, handled := press(m, typed("y"))
	require.True(t, handled)
	require.Equal(t, "second line", clip(t, cmd))
	require.Contains(t, xansi.Strip(m.Footer(overlay.Env{Width: 30, Theme: theme.New(true)})), "copied line 2")

	_, cmd, _ = press(m, typed("Y"))
	require.Equal(t, "first line\nsecond line\nthird line", clip(t, cmd))
	require.Contains(t, xansi.Strip(m.Footer(overlay.Env{Width: 30, Theme: theme.New(true)})), "copied 3 lines")
}

func TestFooterShowsScrollPosition(t *testing.T) {
	m := output.New("out", numbered(100))
	render(m, 40, 5)
	footer := xansi.Strip(m.Footer(overlay.Env{Width: 40, Theme: theme.New(true)}))
	require.Contains(t, footer, "1–5/100")

	press(m, key(tea.KeyDown))
	press(m, key(tea.KeyDown))
	render(m, 40, 5)
	footer = xansi.Strip(m.Footer(overlay.Env{Width: 40, Theme: theme.New(true)}))
	require.Contains(t, footer, "3–7/100", "the footer shows the visible line range and total")

	press(m, key(tea.KeyEnd))
	render(m, 40, 5)
	footer = xansi.Strip(m.Footer(overlay.Env{Width: 40, Theme: theme.New(true)}))
	require.Contains(t, footer, "96–100/100")
}

func TestEmptyViewerShowsNoOutput(t *testing.T) {
	m := output.New("out", nil)
	view := render(m, 40, 5)
	require.Contains(t, strings.Join(view, "\n"), "no output", "an empty viewer has an empty state")

	footer := xansi.Strip(m.Footer(overlay.Env{Width: 40, Theme: theme.New(true)}))
	require.Contains(t, footer, "no output")

	_, cmd, handled := press(m, typed("y"))
	require.True(t, handled)
	require.Nil(t, cmd, "nothing is copied from an empty viewer")
	footer = xansi.Strip(m.Footer(overlay.Env{Width: 40, Theme: theme.New(true)}))
	require.Contains(t, footer, "nothing to copy")

	_, cmd, handled = press(m, typed("Y"))
	require.True(t, handled)
	require.Nil(t, cmd)
}

func TestResizeKeepsTheAnchoredLine(t *testing.T) {
	m := output.New("out", numbered(100))
	render(m, 50, 5)
	for range 10 {
		press(m, key(tea.KeyDown))
	}
	require.Contains(t, render(m, 50, 5)[0], "line 011")

	narrow := render(m, 12, 5)
	require.Contains(t, narrow[0], "11")
	require.Contains(t, narrow[0], "line", "the anchored source line stays at the top")
	require.Contains(t, narrow[1], "011", "the rest of the wrapped line follows it")

	wide := render(m, 50, 5)
	require.Contains(t, wide[0], "line 011")
}

func TestMouseWheelScrollsAndClickSelects(t *testing.T) {
	m := output.New("out", numbered(30))
	render(m, 40, 5)

	_, _, handled := press(m, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	require.True(t, handled)
	require.Contains(t, render(m, 40, 5)[0], "line 004")

	_, _, handled = press(m, tea.MouseClickMsg{X: 2, Y: 0, Button: tea.MouseLeft})
	require.True(t, handled)
	_, cmd, _ := press(m, typed("y"))
	require.Equal(t, "line 004", clip(t, cmd))

	press(m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	require.Contains(t, render(m, 40, 5)[0], "line 001")
}

func TestClosePasteAndUnknownKeys(t *testing.T) {
	m := output.New("out", numbered(5))

	event, _, handled := press(m, key(tea.KeyEscape))
	require.True(t, handled)
	require.Equal(t, "close", event.Kind)

	event, _, handled = press(m, typed("q"))
	require.True(t, handled)
	require.Equal(t, "close", event.Kind)

	_, _, handled = press(m, typed("x"))
	require.False(t, handled, "unknown keys stay available to the app")

	_, _, handled = press(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	require.False(t, handled, "global quit reaches the app")

	_, _, handled = press(m, tea.PasteMsg{Content: "leaked"})
	require.True(t, handled, "paste is consumed by the viewer")
	require.NotContains(t, strings.Join(render(m, 40, 5), "\n"), "leaked")

	press(m, typed("/"))
	press(m, typed("q"))
	require.NotContains(t, strings.Join(render(m, 40, 5), "\n"), "q", "q types into search")
	_, _, handled = press(m, key(tea.KeyEscape))
	require.True(t, handled)
	require.NotContains(t, strings.Join(render(m, 40, 5), "\n"), "q")
	event, _, _ = press(m, key(tea.KeyEscape))
	require.Equal(t, "close", event.Kind, "the second escape closes the viewer")
}

func TestAnsiAndUnicodeContentSearchAndCopy(t *testing.T) {
	raw := "\x1b[31mhéllo needle world\x1b[0m"
	m := output.New("out", []string{raw, "ααα needle βββ"})
	view := render(m, 16, 4)
	require.Contains(t, strings.Join(view, "\n"), "héllo")
	require.LessOrEqual(t, lipgloss.Width(view[0]), 16)

	press(m, typed("/"))
	for _, r := range "needle" {
		press(m, typed(string(r)))
	}
	footer := xansi.Strip(m.Footer(overlay.Env{Width: 40, Theme: theme.New(true)}))
	require.Contains(t, footer, "1/2")

	press(m, key(tea.KeyEnter))
	_, cmd, _ := press(m, typed("y"))
	require.Equal(t, "héllo needle world", clip(t, cmd), "copy strips ANSI but keeps the text")

	press(m, typed("n"))
	_, cmd, _ = press(m, typed("y"))
	require.Equal(t, "ααα needle βββ", clip(t, cmd))
}

func TestSetLinesClampsOffsets(t *testing.T) {
	m := output.New("out", numbered(100))
	render(m, 40, 5)
	press(m, key(tea.KeyEnd))
	require.Contains(t, render(m, 40, 5)[4], "line 100")

	m.SetLines(numbered(5))
	view := render(m, 40, 5)
	require.Contains(t, view[0], "line 001")
	require.Contains(t, view[4], "line 005")
	require.Equal(t, 5, m.Lines())
}

func TestHelpToggleChangesFooter(t *testing.T) {
	m := output.New("my output", numbered(3))
	require.Contains(t, xansi.Strip(m.Footer(overlay.Env{Width: 80, Theme: theme.New(true)})), "my output")

	press(m, typed("?"))
	footer := xansi.Strip(m.Footer(overlay.Env{Width: 80, Theme: theme.New(true)}))
	require.Contains(t, footer, "pgup/pgdn page")
	require.Contains(t, footer, "n/N next")

	press(m, typed("?"))
	require.NotContains(t, xansi.Strip(m.Footer(overlay.Env{Width: 80, Theme: theme.New(true)})), "pgup/pgdn page")
}

func TestRenderAndFooterFitNarrowWidths(t *testing.T) {
	m := output.New("a long title", []string{"alpha beta gamma delta epsilon", "", "\x1b[31mstyled\x1b[0m tail"})
	press(m, typed("?"))
	for width := 1; width < 40; width++ {
		for height := 1; height <= 4; height++ {
			lines := m.Render(overlay.Env{Width: width, Height: height, Theme: theme.New(true)})
			require.Len(t, lines, height)
			for _, line := range lines {
				require.LessOrEqual(t, lipgloss.Width(line), width)
			}
		}
		footer := m.Footer(overlay.Env{Width: width, Theme: theme.New(true)})
		require.LessOrEqual(t, lipgloss.Width(footer), width, "footer width %d", width)
	}
}
