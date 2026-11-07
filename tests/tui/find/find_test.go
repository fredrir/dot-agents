package find_test

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/find"
)

func mustCompile(t *testing.T, text string, caseSensitive, regex bool) find.Query {
	t.Helper()
	q, err := find.Compile(text, caseSensitive, regex)
	require.NoError(t, err)
	return q
}

func TestLiteralCaseSensitive(t *testing.T) {
	q := mustCompile(t, "foo", true, false)
	require.Equal(t, [][2]int{{8, 11}}, q.Match("Foo bar foo"))
	require.Empty(t, q.Match("FOO BAR"))
}

func TestLiteralCaseInsensitive(t *testing.T) {
	q := mustCompile(t, "foo", false, false)
	require.Equal(t, [][2]int{{0, 3}, {8, 11}}, q.Match("Foo bar foo"))
}

func TestLiteralMetacharactersAreQuoted(t *testing.T) {
	q := mustCompile(t, "a+b", true, false)
	require.Equal(t, [][2]int{{1, 4}}, q.Match("xa+b"))
	require.Empty(t, q.Match("aab"))
}

func TestRegex(t *testing.T) {
	q := mustCompile(t, `f.o`, true, true)
	require.Equal(t, [][2]int{{0, 3}, {4, 7}}, q.Match("foo fxo bar"))

	// Case folding applies to regular expressions too.
	upper := mustCompile(t, "FOO", false, true)
	require.Equal(t, [][2]int{{0, 3}}, upper.Match("foo"))

	// Zero-width regex matches are ignored.
	require.Empty(t, mustCompile(t, `^`, true, true).Match("anything"))
}

func TestInvalidRegex(t *testing.T) {
	q, err := find.Compile("(", true, true)
	require.Error(t, err)
	require.Equal(t, "(", q.Text)
	require.Empty(t, q.Match("anything"))
}

func TestUnicodeRuneOffsets(t *testing.T) {
	q := mustCompile(t, "héllo", true, false)
	require.Equal(t, [][2]int{{2, 7}}, q.Match("🎉 héllo wörld"))

	// Unicode case folding, not just ASCII.
	folded := mustCompile(t, "HÉLLO", false, false)
	require.Equal(t, [][2]int{{2, 7}}, folded.Match("🎉 héllo wörld"))

	// Rune offsets stay correct when a match follows an emoji.
	emoji := mustCompile(t, "foo", true, false)
	require.Equal(t, [][2]int{{1, 4}}, emoji.Match("🎉foo🎉"))

	// Regex matches are also reported in rune offsets.
	accents := mustCompile(t, "é+", true, true)
	require.Equal(t, [][2]int{{3, 4}, {5, 7}}, accents.Match("café éé"))
}

func TestMatchIgnoresANSI(t *testing.T) {
	line := "\x1b[31mfoo\x1b[0m bar"
	require.Equal(t, [][2]int{{0, 3}}, mustCompile(t, "foo", true, false).Match(line))
	require.Equal(t, [][2]int{{4, 7}}, mustCompile(t, "bar", true, false).Match(line))
	require.Equal(t, [][2]int{{0, 3}, {4, 7}}, mustCompile(t, "foo|bar", true, true).Match(line))
}

func TestQueryFieldChangesRecompile(t *testing.T) {
	q := mustCompile(t, "foo", true, false)
	q.Text = "bar"
	require.Equal(t, [][2]int{{0, 3}}, q.Match("bar"))

	q.Regex = true
	q.Text = `\d+`
	require.Equal(t, [][2]int{{1, 3}}, q.Match("x12"))

	folded := mustCompile(t, "foo", true, false)
	folded.CaseSensitive = false
	require.Equal(t, [][2]int{{0, 3}}, folded.Match("FOO"))
}

func TestEmptyQueryMatchesNothing(t *testing.T) {
	q, err := find.Compile("", false, true)
	require.NoError(t, err)
	require.Empty(t, q.Match("anything"))

	var zero find.Query
	require.Empty(t, zero.Match("anything"))
}

func TestStateSearchAndWrapAround(t *testing.T) {
	state := find.State{Query: mustCompile(t, "foo", true, false)}
	state.Search([]string{"alpha foo beta", "no match", "foo foo"})
	require.True(t, state.Open)
	require.NoError(t, state.Err)
	require.Len(t, state.Matches, 3)
	require.Equal(t, 0, state.Current)

	current, ok := state.CurrentMatch()
	require.True(t, ok)
	require.Equal(t, find.Match{Line: 0, Start: 6, End: 9, Text: "foo"}, current)

	state.Next(1)
	current, _ = state.CurrentMatch()
	require.Equal(t, 2, current.Line)
	require.Equal(t, 0, current.Start)

	state.Next(1)
	current, _ = state.CurrentMatch()
	require.Equal(t, 4, current.Start)

	state.Next(1) // wraps forward
	current, _ = state.CurrentMatch()
	require.Equal(t, 0, current.Line)
	require.Equal(t, 6, current.Start)

	state.Next(-1) // wraps backward
	current, _ = state.CurrentMatch()
	require.Equal(t, 2, current.Line)
	require.Equal(t, 4, current.Start)

	state.Next(-7)
	current, _ = state.CurrentMatch()
	require.Equal(t, 2, current.Line)
	require.Equal(t, 0, current.Start)

	one, total := state.Count()
	require.Equal(t, 2, one)
	require.Equal(t, 3, total)
}

func TestStateNextWithoutMatches(t *testing.T) {
	state := find.State{Query: mustCompile(t, "nope", true, false)}
	state.Current = 4
	state.Search([]string{"alpha", "beta"})
	state.Next(3)
	require.Equal(t, 0, state.Current)
	_, ok := state.CurrentMatch()
	require.False(t, ok)
	one, total := state.Count()
	require.Zero(t, one)
	require.Zero(t, total)
}

func TestStateEmptyQueryCloses(t *testing.T) {
	state := find.State{Query: mustCompile(t, "foo", true, false)}
	state.Search([]string{"foo"})
	require.True(t, state.Open)
	require.Len(t, state.Matches, 1)

	state.Query = find.Query{}
	state.Search([]string{"foo"})
	require.False(t, state.Open)
	require.Empty(t, state.Matches)
	require.NoError(t, state.Err)
	require.Zero(t, state.Current)
}

func TestStateInvalidRegex(t *testing.T) {
	state := find.State{Query: find.Query{Text: "(", Regex: true}}
	state.Search([]string{"anything"})
	require.Error(t, state.Err)
	require.True(t, state.Open)
	require.Empty(t, state.Matches)

	// A later valid pattern clears the error.
	state.Query = find.Query{Text: "any"}
	state.Search([]string{"anything"})
	require.NoError(t, state.Err)
	require.Len(t, state.Matches, 1)
}

func TestStateSearchPreservesClosestMatch(t *testing.T) {
	state := find.State{Query: mustCompile(t, "foo", true, false)}
	state.Search([]string{"a foo b", "c bar d"})
	require.Equal(t, 0, state.Current)
	current, ok := state.CurrentMatch()
	require.True(t, ok)
	require.Equal(t, find.Match{Line: 0, Start: 2, End: 5, Text: "foo"}, current)

	// Insert a line above; the old index is clamped and still points at the same text.
	state.Search([]string{"new", "a foo b", "c bar d"})
	current, _ = state.CurrentMatch()
	require.Equal(t, find.Match{Line: 1, Start: 2, End: 5, Text: "foo"}, current)

	// A rebuild that keeps the current line also keeps the nearest start offset.
	state.Search([]string{"a foo b", "c foo d foo e"})
	current, _ = state.CurrentMatch()
	require.Equal(t, find.Match{Line: 1, Start: 2, End: 5, Text: "foo"}, current)
	state.Search([]string{"zzz", "c foo d foo e"})
	current, _ = state.CurrentMatch()
	require.Equal(t, find.Match{Line: 1, Start: 2, End: 5, Text: "foo"}, current)
}

func TestStateSearchClampsIndex(t *testing.T) {
	state := find.State{Query: mustCompile(t, "foo", true, false)}
	state.Search([]string{"foo", "foo", "foo", "foo", "foo"})
	require.Len(t, state.Matches, 5)
	state.Current = 4

	state.Search([]string{"foo", "foo", "bar"})
	require.Len(t, state.Matches, 2)
	require.Equal(t, 1, state.Current)
	one, total := state.Count()
	require.Equal(t, 2, one)
	require.Equal(t, 2, total)
}

func TestStateSearchPreservesWhenMatchesExist(t *testing.T) {
	state := find.State{Query: mustCompile(t, "foo", true, false)}
	state.Search([]string{"foo foo foo"})
	state.Next(1)
	require.Equal(t, 1, state.Current)

	state.Search([]string{"x", "foo foo foo"})
	current, ok := state.CurrentMatch()
	require.True(t, ok)
	require.Equal(t, 1, state.Current)
	require.Equal(t, find.Match{Line: 1, Start: 4, End: 7, Text: "foo"}, current)
}

func TestSpans(t *testing.T) {
	state := find.State{Query: mustCompile(t, "foo", true, false)}
	state.Search([]string{"foo foo", "bar", "foo"})
	require.Equal(t, [][2]int{{0, 3}, {4, 7}}, state.Spans(0))
	require.Empty(t, state.Spans(1))
	require.Equal(t, [][2]int{{0, 3}}, state.Spans(2))
	require.Empty(t, state.Spans(3))
	require.Empty(t, state.Spans(-1))
}

func TestStateSearchOnStyledLines(t *testing.T) {
	line := "\x1b[31mfoo\x1b[0m bar"
	state := find.State{Query: mustCompile(t, "foo", true, false)}
	state.Search([]string{line})
	require.Len(t, state.Matches, 1)
	require.Equal(t, find.Match{Line: 0, Start: 0, End: 3, Text: "foo"}, state.Matches[0])
	require.Equal(t, [][2]int{{0, 3}}, state.Spans(0))

	style := lipgloss.NewStyle().Background(lipgloss.Color("#ffcc00"))
	got := find.Highlight(line, state.Spans(0), style)
	require.Equal(t, "foo bar", ansi.Strip(got))
}

func TestHighlightPreservesVisibleText(t *testing.T) {
	style := lipgloss.NewStyle().
		Background(lipgloss.Color("#ffcc00")).
		Foreground(lipgloss.Color("#000000")).
		Bold(true)

	line := "hello world"
	got := find.Highlight(line, [][2]int{{6, 11}}, style)
	require.Equal(t, line, ansi.Strip(got))
	require.NotEqual(t, line, got)
	require.Contains(t, got, "world")
}

func TestHighlightStyledText(t *testing.T) {
	style := lipgloss.NewStyle().Background(lipgloss.Color("#ffcc00"))
	line := "\x1b[31mred\x1b[0m and \x1b[1mblue\x1b[0m"
	q := mustCompile(t, "and", true, false)
	spans := q.Match(line)
	require.Equal(t, [][2]int{{4, 7}}, spans)

	got := find.Highlight(line, spans, style)
	require.Equal(t, ansi.Strip(line), ansi.Strip(got))
	require.Contains(t, got, "\x1b[31m")
	require.Contains(t, got, "\x1b[1m")
}

func TestHighlightRestoresActiveStyleAfterSpan(t *testing.T) {
	style := lipgloss.NewStyle().Background(lipgloss.Color("#ffcc00"))
	line := "\x1b[31mred and blue\x1b[0m"
	got := find.Highlight(line, [][2]int{{4, 7}}, style)
	require.Equal(t, "red and blue", ansi.Strip(got))

	tail := got[len("\x1b[31mred and"):]
	redAt := strings.Index(tail, "\x1b[31m")
	blueAt := strings.Index(tail, " blue")
	require.GreaterOrEqual(t, redAt, 0, "the red style must be restored after the highlight")
	require.Less(t, redAt, blueAt)
}

func TestHighlightPreservesHyperlinks(t *testing.T) {
	style := lipgloss.NewStyle().Background(lipgloss.Color("#ffcc00"))
	line := "\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\ tail"
	got := find.Highlight(line, [][2]int{{0, 4}}, style)
	require.Equal(t, "link tail", ansi.Strip(got))
	require.Contains(t, got, "\x1b]8;;https://example.com\x1b\\")
	require.True(t, strings.HasPrefix(got, "\x1b]8;;"))
}

func TestHighlightNoop(t *testing.T) {
	style := lipgloss.NewStyle().Background(lipgloss.Color("#ffcc00"))
	line := "\x1b[2mplain\x1b[0m"
	require.Equal(t, line, find.Highlight(line, nil, style))
	require.Equal(t, line, find.Highlight(line, [][2]int{{0, 5}}, lipgloss.NewStyle()))
	require.Equal(t, line, find.Highlight(line, [][2]int{{-3, 0}}, style))
	require.Equal(t, line, find.Highlight(line, [][2]int{{50, 90}}, style))
}

func TestHighlightClampsSpans(t *testing.T) {
	style := lipgloss.NewStyle().Underline(true)
	got := find.Highlight("abc", [][2]int{{-2, 2}, {2, 99}}, style)
	require.Equal(t, "abc", ansi.Strip(got))
	require.NotEqual(t, "abc", got)
	require.Contains(t, got, "\x1b[")
}

func TestHighlightPreservesInvalidUTF8(t *testing.T) {
	style := lipgloss.NewStyle().Background(lipgloss.Color("#ffcc00"))
	line := "\xffabc"
	got := find.Highlight(line, [][2]int{{0, 4}}, style)
	require.Contains(t, got, line)
	require.NotEqual(t, line, got)
}

func TestFilterHistoryEmptyQueryNewestFirst(t *testing.T) {
	items := []string{"first", "second", "third"}
	require.Equal(t, []int{2, 1, 0}, find.FilterHistory(items, "", 0))
	require.Equal(t, []int{2, 1}, find.FilterHistory(items, "", 2))
	require.Equal(t, []int{2, 1, 0}, find.FilterHistory(items, "   ", 0))
}

func TestFilterHistoryRanking(t *testing.T) {
	items := []string{"git", "gitx", "xgit", "gxixt"}
	require.Equal(t, []int{0, 1, 2, 3}, find.FilterHistory(items, "git", 0))

	// Case-insensitive and newest first among equally ranked prefix matches.
	prompts := []string{"git status", "ls", "git commit -m wip", "GIT push"}
	require.Equal(t, []int{3, 2, 0}, find.FilterHistory(prompts, "git", 0))
	require.Equal(t, []int{3, 2, 0}, find.FilterHistory(prompts, "GIT", 0))
}

func TestFilterHistoryFuzzy(t *testing.T) {
	items := []string{"git commit -m wip", "status"}
	require.Equal(t, []int{0}, find.FilterHistory(items, "gco", 0))
}

func TestFilterHistoryLimit(t *testing.T) {
	items := []string{"git", "gitx", "xgit", "gxixt"}
	require.Equal(t, []int{0, 1}, find.FilterHistory(items, "git", 2))
	require.Empty(t, find.FilterHistory([]string{"alpha"}, "zzz", 0))
	require.Empty(t, find.FilterHistory(nil, "git", 3))
}

func TestFilterHistoryTiesPreferNewest(t *testing.T) {
	items := []string{"fix bug", "fix bug"}
	require.Equal(t, []int{1, 0}, find.FilterHistory(items, "fix", 0))
}
