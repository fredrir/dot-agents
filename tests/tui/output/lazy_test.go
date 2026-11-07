package output_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/output"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// footer is the stripped footer for the given viewport.
func footer(m *output.Model, width, height int) string {
	return xansi.Strip(m.Footer(overlay.Env{Width: width, Height: height, Theme: theme.New(true)}))
}

// rowWith returns the index of the first rendered row containing want, or -1.
func rowWith(view []string, want string) int {
	for i, line := range view {
		if strings.Contains(line, want) {
			return i
		}
	}
	return -1
}

func searchType(t *testing.T, m *output.Model, query string) {
	t.Helper()
	press(m, typed("/"))
	for _, r := range query {
		press(m, typed(string(r)))
	}
}

func TestSearchKeepsCurrentMatchWhileQueryGrows(t *testing.T) {
	m := output.New("out", []string{"alpha needle one", "beta needles two", "gamma nothing"})
	render(m, 60, 6)
	searchType(t, m, "needle")
	require.Contains(t, footer(m, 60, 6), "1/2")

	// Move to the second hit while the prompt is open, then extend the query.
	press(m, key(tea.KeyDown))
	require.Contains(t, footer(m, 60, 6), "2/2")
	press(m, typed("s"))

	require.Contains(t, footer(m, 60, 6), "1/1", "only the plural line still matches")
	view := render(m, 60, 6)
	beta := rowWith(view, "beta needles")
	require.GreaterOrEqual(t, beta, 0)
	require.Contains(t, view[beta], "▸", "the current hit stays on the same line instead of jumping to the first")
}

func TestSearchBackspaceRestoresMatchesAndCurrent(t *testing.T) {
	m := output.New("out", []string{"alpha needle one", "beta needless two", "gamma nothing"})
	render(m, 60, 6)
	searchType(t, m, "needle")
	require.Contains(t, footer(m, 60, 6), "1/2")

	press(m, key(tea.KeyDown))
	require.Contains(t, footer(m, 60, 6), "2/2")
	press(m, key(tea.KeyBackspace))

	require.Contains(t, footer(m, 60, 6), "2/2", "the shorter query keeps both hits")
	view := render(m, 60, 6)
	beta := rowWith(view, "beta needless")
	require.GreaterOrEqual(t, beta, 0)
	require.Contains(t, view[beta], "▸", "backspacing keeps the current match")

	press(m, typed("e"))
	require.Contains(t, footer(m, 60, 6), "2/2", "retyping the prefix reuses both hits")
	press(m, typed("s"))
	require.Contains(t, footer(m, 60, 6), "1/1", "growing again filters to the plural line")
}

func TestSetLinesAppendKeepsAnchorAndSearch(t *testing.T) {
	lines := numbered(20)
	lines[10] = "line 011 needle"
	m := output.New("out", lines)
	render(m, 40, 5)
	for range 5 {
		press(m, key(tea.KeyDown))
	}
	require.Contains(t, render(m, 40, 5)[0], "line 006")

	searchType(t, m, "needle")
	require.Contains(t, footer(m, 40, 5), "1/1")
	press(m, key(tea.KeyEnter))
	top := render(m, 40, 5)[0]

	grown := append(append([]string(nil), lines...), "line 021 needle")
	m.SetLines(grown)

	require.Equal(t, 21, m.Lines())
	view := render(m, 40, 5)
	require.Equal(t, top, view[0], "appending keeps the scroll anchor")
	require.Contains(t, footer(m, 40, 5), "1/2", "the appended line is indexed by the active search")

	press(m, typed("n"))
	require.Contains(t, footer(m, 40, 5), "2/2")
	view = render(m, 40, 5)
	last := rowWith(view, "line 021")
	require.GreaterOrEqual(t, last, 0)
	require.Contains(t, view[last], "▸")
}

func TestSetLinesRewriteReindexesSearch(t *testing.T) {
	m := output.New("out", []string{"one", "two needle", "three", "four"})
	render(m, 40, 5)
	searchType(t, m, "needle")
	require.Contains(t, footer(m, 40, 5), "1/1")

	rewritten := []string{"zero", "one", "two", "three needle", "four", "five needle"}
	m.SetLines(rewritten)
	require.Equal(t, 6, m.Lines())
	require.Contains(t, footer(m, 40, 5), "1/2", "a rewritten buffer is reindexed for the open query")
}

func TestUnicodeSearchFoldsCaseAndVerifiesWithRegexp(t *testing.T) {
	m := output.New("out", []string{
		"ÄPFEL und Birnen",
		"straße",
		"\x1b[32mKelvin: \u212A\x1b[0m",
	})
	render(m, 60, 6)

	searchType(t, m, "äpfel")
	require.Contains(t, footer(m, 60, 6), "1/1", "non-ASCII case folding matches")

	press(m, key(tea.KeyEscape))
	searchType(t, m, "kelvin")
	require.Contains(t, footer(m, 60, 6), "1/1", "the Kelvin sign folds with k")

	press(m, key(tea.KeyEscape))
	searchType(t, m, "STRASSE")
	require.Contains(t, footer(m, 60, 6), "0/0", "ß is not a simple fold of ss")
}

func TestScrollingWrappedLinesKeepsSourceAnchor(t *testing.T) {
	long := strings.Repeat("ab ", 40) // wraps over several rows at width 20
	m := output.New("out", []string{long, "tail"})
	view := render(m, 20, 5)
	require.Contains(t, footer(m, 20, 5), "line 1/2")
	require.Len(t, view, 5)

	first := view[0]
	press(m, key(tea.KeyDown))
	view = render(m, 20, 5)
	require.NotEqual(t, first, view[0], "scrolling moves by wrapped row inside one source line")
	require.Contains(t, footer(m, 20, 5), "line 1/2")

	press(m, key(tea.KeyPgDown))
	view = render(m, 20, 5)
	require.GreaterOrEqual(t, rowWith(view, "tail"), 0, "paging reaches the next source line")

	press(m, key(tea.KeyEnd))
	view = render(m, 20, 5)
	require.Contains(t, view[4], "tail")

	press(m, typed("g"))
	require.Contains(t, render(m, 20, 5)[0], "ab", "going home returns to the first wrapped row")
	require.Contains(t, footer(m, 20, 5), "line 1/2")
}

func TestEmptyAndShrunkBuffersClampTheViewport(t *testing.T) {
	m := output.New("out", numbered(50))
	render(m, 40, 5)
	press(m, key(tea.KeyEnd))
	require.Contains(t, render(m, 40, 5)[4], "line 050")

	m.SetLines(numbered(3))
	view := render(m, 40, 5)
	require.Contains(t, view[0], "line 001")
	require.Contains(t, view[2], "line 003")
	require.Contains(t, footer(m, 40, 5), "1–3/3")

	m.SetLines(nil)
	require.Contains(t, strings.Join(render(m, 40, 5), "\n"), "no output")
	require.Contains(t, footer(m, 40, 5), "no output")
}

// TestLargeBufferOpenIsLazy guards the core property of the rewrite: opening and rendering a
// 100k-line buffer must not touch every line. A per-line implementation allocates well over
// 100k times; the lazy viewer only allocates for the source slice, the row-count table and the
// visible window.
func TestLargeBufferOpenIsLazy(t *testing.T) {
	lines := numbered(100_000)
	env := overlay.Env{Width: 120, Height: 40, Theme: theme.New(true)}
	allocs := testing.AllocsPerRun(3, func() {
		m := output.New("out", lines)
		if got := len(m.Render(env)); got != 40 {
			t.Fatalf("render returned %d rows, want 40", got)
		}
	})
	require.Less(t, allocs, 8000.0, "cold open must not allocate per source line")
}

// TestWarmRenderAllocations keeps the per-frame allocation count tied to the viewport rather
// than to the buffer size.
func TestWarmRenderAllocations(t *testing.T) {
	m := output.New("out", numbered(100_000))
	env := overlay.Env{Width: 120, Height: 40, Theme: theme.New(true)}
	m.Render(env)
	allocs := testing.AllocsPerRun(10, func() {
		if got := len(m.Render(env)); got != 40 {
			t.Fatalf("render returned %d rows, want 40", got)
		}
	})
	require.Less(t, allocs, 2500.0, "a warm frame allocates for visible rows only")
}
