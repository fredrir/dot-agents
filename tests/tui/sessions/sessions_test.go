package sessions_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/sessions"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

var testNow = time.Date(2026, 2, 3, 14, 5, 6, 0, time.UTC)

func env(width, height int) overlay.Env {
	return overlay.Env{Width: width, Height: height, Theme: theme.New(true), Now: testNow}
}

func key(name string) tea.KeyPressMsg {
	switch name {
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown}
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome}
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "delete":
		return tea.KeyPressMsg{Code: tea.KeyDelete}
	case "space":
		return tea.KeyPressMsg{Code: ' ', Text: " "}
	case "ctrl+p":
		return tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}
	case "ctrl+n":
		return tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	case "ctrl+r":
		return tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}
	default:
		runes := []rune(name)
		return tea.KeyPressMsg{Code: runes[0], Text: name}
	}
}

func press(t *testing.T, m *sessions.Model, msg tea.Msg) (overlay.Event, tea.Cmd) {
	t.Helper()
	event, cmd, handled := m.Handle(msg)
	require.True(t, handled, "message was not handled: %T %v", msg, msg)
	return event, cmd
}

func typeText(t *testing.T, m *sessions.Model, text string) {
	t.Helper()
	for _, r := range text {
		press(t, m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func renderText(lines []string) string {
	plain := make([]string, len(lines))
	for i, line := range lines {
		plain[i] = xansi.Strip(line)
	}
	return strings.Join(plain, "\n")
}

func requireFits(t *testing.T, lines []string, width, height int) {
	t.Helper()
	require.LessOrEqual(t, len(lines), height, "rendered more lines than Env.Height")
	for i, line := range lines {
		require.NotContains(t, line, "\n", "line %d contains a newline", i)
		require.LessOrEqual(t, lipgloss.Width(line), width, "line %d is wider than Env.Width: %q", i, xansi.Strip(line))
	}
}

func fixture() []sessions.Item {
	return []sessions.Item{
		{
			ID: "s1", Name: "Alpha planning", Preview: "discuss the alpha roadmap",
			Project: "/work/alpha", UpdatedAt: testNow.Add(-2 * time.Hour), Messages: 12,
		},
		{
			ID: "s2", Name: "", Preview: "fix beta build",
			Project: "/work/beta", UpdatedAt: testNow.Add(-30 * time.Minute), Messages: 3,
		},
		{
			ID: "s3", Name: "Gamma notes", Preview: "",
			Project: "/work/alpha", UpdatedAt: testNow.Add(-72 * time.Hour), Messages: 1,
		},
	}
}

func projects() []sessions.Project {
	return []sessions.Project{
		{Cwd: "/work/alpha", Conversations: 2},
		{Cwd: "/work/beta", Conversations: 1},
	}
}

func chats(n int) []sessions.Item {
	items := make([]sessions.Item, 0, n)
	for i := range n {
		items = append(items, sessions.Item{
			ID:        "c" + string(rune('a'+i)),
			Name:      "Chat " + twoDigits(i),
			Preview:   "preview " + twoDigits(i),
			Project:   "/work/project",
			UpdatedAt: testNow.Add(-time.Duration(i) * time.Minute),
			Messages:  i,
		})
	}
	return items
}

func twoDigits(n int) string {
	if n < 10 {
		return "0" + string(rune('0'+n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}

func TestSortsByUpdatedAtDescending(t *testing.T) {
	m := sessions.New(sessions.Options{Items: fixture(), PageSize: 10})
	items := m.Items()
	require.Len(t, items, 3)
	require.Equal(t, []string{"s2", "s1", "s3"}, []string{items[0].ID, items[1].ID, items[2].ID})
}

func TestFilteringBySearch(t *testing.T) {
	m := sessions.New(sessions.Options{Items: fixture(), Projects: projects(), PageSize: 10})
	text := renderText(m.Render(env(100, 20)))
	require.Contains(t, text, "Alpha planning")
	require.Contains(t, text, "Untitled s2")
	require.Contains(t, text, "Gamma notes")

	press(t, m, key("/"))
	typeText(t, m, "planning")
	text = renderText(m.Render(env(100, 20)))
	require.Contains(t, text, "Alpha planning")
	require.NotContains(t, text, "Gamma notes")
	require.NotContains(t, text, "Untitled s2")

	event, cmd := press(t, m, key("enter"))
	require.Equal(t, "search", event.Kind)
	require.Equal(t, "planning", event.Value)
	require.Nil(t, cmd, "no loader means local filtering")
	require.Equal(t, "planning", m.Search())

	// Clearing the query through the search field restores every row.
	press(t, m, key("/"))
	press(t, m, key("ctrl+u"))
	event, _ = press(t, m, key("enter"))
	require.Equal(t, "search", event.Kind)
	require.Empty(t, event.Value)
	text = renderText(m.Render(env(100, 20)))
	require.Contains(t, text, "Gamma notes")
}

func TestLocalFilteringRecomputesTotal(t *testing.T) {
	m := sessions.New(sessions.Options{Items: fixture(), PageSize: 2, Total: 3})
	require.Equal(t, 3, m.Total())
	require.Contains(t, renderText([]string{m.Footer(env(100, 20))}), "page 1/2")

	press(t, m, key("/"))
	typeText(t, m, "planning")
	press(t, m, key("enter"))
	require.Equal(t, 1, m.Total())
	require.Contains(t, renderText([]string{m.Footer(env(100, 20))}), "page 1/1")
}

func TestFilteringByProject(t *testing.T) {
	m := sessions.New(sessions.Options{Items: fixture(), Projects: projects(), PageSize: 10})

	event, cmd := press(t, m, key("right"))
	require.Equal(t, "filter", event.Kind)
	require.Equal(t, "/work/alpha", event.Value)
	require.Nil(t, cmd)
	text := renderText(m.Render(env(100, 20)))
	require.Contains(t, text, "Alpha planning")
	require.Contains(t, text, "Gamma notes")
	require.NotContains(t, text, "Untitled s2")

	event, _ = press(t, m, key("ctrl+p"))
	require.Equal(t, "filter", event.Kind)
	require.Equal(t, "/work/beta", event.Value)
	text = renderText(m.Render(env(100, 20)))
	require.Contains(t, text, "Untitled s2")
	require.NotContains(t, text, "Gamma notes")

	event, _ = press(t, m, key("left"))
	require.Equal(t, "filter", event.Kind)
	require.Equal(t, "/work/alpha", event.Value)

	event, _ = press(t, m, key("ctrl+n"))
	require.Equal(t, "filter", event.Kind)
	require.Empty(t, event.Value)
	require.Contains(t, renderText(m.Render(env(100, 20))), "Gamma notes")
}

func TestLocalPaginationEvents(t *testing.T) {
	m := sessions.New(sessions.Options{Items: chats(5), PageSize: 2})
	text := renderText(m.Render(env(100, 20)))
	require.Contains(t, text, "Chat 00")
	require.Contains(t, text, "Chat 01")
	require.NotContains(t, text, "Chat 02")
	require.Contains(t, renderText([]string{m.Footer(env(100, 20))}), "page 1/3")

	event, cmd := press(t, m, key("]"))
	require.Equal(t, "page", event.Kind)
	require.Equal(t, 1, event.Index)
	require.Nil(t, cmd)
	text = renderText(m.Render(env(100, 20)))
	require.Contains(t, text, "Chat 02")
	require.Contains(t, text, "Chat 03")
	require.NotContains(t, text, "Chat 00")
	require.Contains(t, renderText([]string{m.Footer(env(100, 20))}), "page 2/3")

	event, _ = press(t, m, key("pgdown"))
	require.Equal(t, "page", event.Kind)
	require.Equal(t, 2, event.Index)
	text = renderText(m.Render(env(100, 20)))
	require.Contains(t, text, "Chat 04")
	require.NotContains(t, text, "Chat 02")

	event, _ = press(t, m, key("]"))
	require.Empty(t, event.Kind, "already on the last page")

	event, _ = press(t, m, key("["))
	require.Equal(t, "page", event.Kind)
	require.Equal(t, 1, event.Index)
	event, _ = press(t, m, key("pgup"))
	require.Equal(t, 0, event.Index)
}

type loadCall struct {
	query sessions.Query
	cmd   tea.Cmd
}

func loader(calls *[]loadCall) func(sessions.Query) tea.Cmd {
	return func(q sessions.Query) tea.Cmd {
		cmd := func() tea.Msg { return "loaded" }
		*calls = append(*calls, loadCall{query: q, cmd: cmd})
		return cmd
	}
}

func TestServerPaginationSearchAndFilterLoad(t *testing.T) {
	var calls []loadCall
	m := sessions.New(sessions.Options{
		Items: chats(2), Projects: projects(), PageSize: 2, Total: 5, Loader: loader(&calls),
	})
	require.Equal(t, 2, m.Query().Limit)
	require.Equal(t, 5, m.Total())

	event, cmd := press(t, m, key("]"))
	require.Equal(t, "page", event.Kind)
	require.Equal(t, 1, event.Index)
	require.NotNil(t, cmd)
	require.Len(t, calls, 1)
	require.Equal(t, sessions.Query{Offset: 2, Limit: 2}, calls[0].query)

	m.SetItems(chats(5)[2:4])
	m.SetTotal(5)
	m.SetLoading(false)
	text := renderText(m.Render(env(100, 20)))
	require.Contains(t, text, "Chat 02")
	require.Contains(t, text, "Chat 03")
	require.Contains(t, renderText([]string{m.Footer(env(100, 20))}), "page 2/3")

	// A committed search reloads page zero with the query.
	press(t, m, key("/"))
	typeText(t, m, "Chat")
	event, cmd = press(t, m, key("enter"))
	require.Equal(t, "search", event.Kind)
	require.Equal(t, "Chat", event.Value)
	require.NotNil(t, cmd)
	require.Equal(t, 2, len(calls))
	require.Equal(t, sessions.Query{Search: "Chat", Offset: 0, Limit: 2}, calls[1].query)
	require.Equal(t, 0, m.Page())

	// Cycling the project also reloads page zero with the filter.
	event, cmd = press(t, m, key("right"))
	require.Equal(t, "filter", event.Kind)
	require.Equal(t, "/work/alpha", event.Value)
	require.NotNil(t, cmd)
	require.Len(t, calls, 3)
	require.Equal(t, sessions.Query{Search: "Chat", Project: "/work/alpha", Offset: 0, Limit: 2}, calls[2].query)
}

func TestEventDrivenPagingWithoutLoader(t *testing.T) {
	all := chats(5)
	m := sessions.New(sessions.Options{Items: all[:2], PageSize: 2, Total: 5})
	require.Contains(t, renderText(m.Render(env(100, 20))), "Chat 00")

	event, cmd := press(t, m, key("]"))
	require.Equal(t, "page", event.Kind)
	require.Equal(t, 1, event.Index)
	require.Nil(t, cmd, "the app reacts to the event and reloads")

	// The app returns the next page; because Total > len(Items), the modal treats
	// Items as the current page instead of slicing the two rows again.
	m.SetItems(all[2:4])
	m.SetTotal(5)
	text := renderText(m.Render(env(100, 20)))
	require.Contains(t, text, "Chat 02")
	require.Contains(t, text, "Chat 03")
	require.NotContains(t, text, "Chat 00")
	require.Contains(t, renderText([]string{m.Footer(env(100, 20))}), "page 2/3")
}

func TestRename(t *testing.T) {
	renamed := ""
	m := sessions.New(sessions.Options{
		Items: fixture(), PageSize: 10,
		Renamer: func(id, name string) tea.Cmd {
			renamed = id + ":" + name
			return nil
		},
	})

	// The first row is the untitled beta session (newest).
	press(t, m, key("r"))
	cursor, ok := m.Cursor(env(100, 20))
	require.True(t, ok)
	require.Equal(t, 2, cursor.X)
	require.Equal(t, 3, cursor.Y)

	typeText(t, m, "Fixing beta")
	require.Contains(t, renderText(m.Render(env(100, 20))), "Fixing beta", "the inline field shows the draft")
	cursor, ok = m.Cursor(env(100, 20))
	require.True(t, ok)
	require.Equal(t, 2+len("Fixing beta"), cursor.X)
	event, cmd := press(t, m, key("enter"))
	require.Equal(t, "rename", event.Kind)
	require.Equal(t, "s2", event.Value)
	require.Equal(t, "Fixing beta", event.Data)
	require.Nil(t, cmd)
	require.Equal(t, "s2:Fixing beta", renamed)
	require.Contains(t, renderText(m.Render(env(100, 20))), "Fixing beta")
	_, ok = m.Cursor(env(100, 20))
	require.False(t, ok, "cursor disappears after rename")

	// Escape cancels without emitting an event.
	m = sessions.New(sessions.Options{Items: fixture(), PageSize: 10})
	press(t, m, key("r"))
	typeText(t, m, "oops")
	event, _ = press(t, m, key("esc"))
	require.Empty(t, event.Kind)
	require.NotContains(t, renderText(m.Render(env(100, 20))), "oops")

	// Editing an existing name starts with the current value and supports backspace.
	press(t, m, key("j"))
	press(t, m, key("r"))
	press(t, m, key("backspace"))
	press(t, m, key("backspace"))
	press(t, m, key("end"))
	typeText(t, m, "!")
	event, _ = press(t, m, key("enter"))
	require.Equal(t, "Alpha planni!", event.Data)
}

func TestOpenEvent(t *testing.T) {
	m := sessions.New(sessions.Options{Items: fixture(), PageSize: 10})
	event, _ := press(t, m, key("enter"))
	require.Equal(t, "open", event.Kind)
	require.Equal(t, "s2", event.Value)

	press(t, m, key("j"))
	event, _ = press(t, m, key("enter"))
	require.Equal(t, "open", event.Kind)
	require.Equal(t, "s1", event.Value)
}

func TestCloseEvent(t *testing.T) {
	m := sessions.New(sessions.Options{Items: fixture(), PageSize: 10})
	event, _ := press(t, m, key("esc"))
	require.Equal(t, "close", event.Kind)
	event, _ = press(t, m, key("q"))
	require.Equal(t, "close", event.Kind)
}

func TestEmptyLoadingAndErrorStates(t *testing.T) {
	m := sessions.New(sessions.Options{PageSize: 10})
	text := renderText(m.Render(env(80, 12)))
	require.Contains(t, text, "No saved conversations")

	m.SetLoading(true)
	text = renderText(m.Render(env(80, 12)))
	require.Contains(t, text, "Loading conversations")

	m.SetItems(fixture())
	m.SetLoading(false)
	require.Contains(t, renderText(m.Render(env(80, 12))), "Untitled s2")

	m.SetError(errors.New("kernel unavailable"))
	text = renderText(m.Render(env(80, 12)))
	require.Contains(t, text, "Error: kernel unavailable")

	m.SetLoading(true)
	text = renderText(m.Render(env(80, 12)))
	require.NotContains(t, text, "Error: kernel unavailable", "loading clears the error")
	require.Contains(t, text, "loading")

	m.SetError(nil)
	require.NotContains(t, renderText(m.Render(env(80, 12))), "Error")
}

func TestLoadErrorShowsRetryAndCtrlRReloads(t *testing.T) {
	calls := 0
	m := sessions.New(sessions.Options{
		PageSize: 10,
		Loader: func(sessions.Query) tea.Cmd {
			calls++
			return func() tea.Msg { return nil }
		},
	})
	m.SetError(errors.New("kernel unavailable"))

	text := renderText(m.Render(env(80, 12)))
	require.Contains(t, text, "Error: kernel unavailable")
	require.Contains(t, text, "ctrl+r retry")

	event, cmd := press(t, m, key("ctrl+r"))
	require.Equal(t, sessions.EventRetry, event.Kind)
	require.NotNil(t, cmd, "ctrl+r returns the loader command")
	require.Equal(t, 1, calls)
	require.NotContains(t, renderText(m.Render(env(80, 12))), "Error: kernel unavailable", "retry clears the error while loading")
	require.Contains(t, renderText(m.Render(env(80, 12))), "loading")
}

func TestEmptySearchStateMentionsFilters(t *testing.T) {
	m := sessions.New(sessions.Options{Items: fixture(), Projects: projects(), PageSize: 10})
	press(t, m, key("/"))
	typeText(t, m, "nothing-matches")
	press(t, m, key("enter"))
	require.Contains(t, renderText(m.Render(env(80, 12))), "No conversations match")
}

func TestSelectionStaysVisible(t *testing.T) {
	m := sessions.New(sessions.Options{Items: chats(20), PageSize: 20})
	area := env(80, 8) // three header lines and a five row list
	for range 12 {
		press(t, m, key("j"))
	}
	lines := m.Render(area)
	requireFits(t, lines, 80, 8)
	require.Contains(t, renderText(lines), "Chat 12")
	require.NotContains(t, renderText(lines), "Chat 00", "the list scrolled")

	press(t, m, key("G"))
	require.Contains(t, renderText(m.Render(area)), "Chat 19")
	press(t, m, key("g"))
	require.Contains(t, renderText(m.Render(area)), "Chat 00")

	// Wrapping selection also keeps the visible window sane.
	press(t, m, key("k"))
	require.Contains(t, renderText(m.Render(area)), "Chat 19")
}

func TestNameAndPreviewFallbacks(t *testing.T) {
	m := sessions.New(sessions.Options{
		Items: []sessions.Item{{
			ID: "abcdef123456", Name: "   ", Preview: "   ",
			Project: "/work/alpha", UpdatedAt: testNow.Add(-time.Minute), Messages: 0,
		}},
		PageSize: 10,
	})
	text := renderText(m.Render(env(100, 20)))
	require.Contains(t, text, "Untitled abcdef12")
	require.Contains(t, text, "(no preview)")
	require.Contains(t, text, "/work/alpha")
}

func TestCurrentSessionIsMarked(t *testing.T) {
	m := sessions.New(sessions.Options{Items: fixture(), Current: "s1", PageSize: 10})
	press(t, m, key("j"))
	text := renderText(m.Render(env(100, 20)))
	require.Contains(t, text, "(current session)")
}

func TestNarrowAndShortSafety(t *testing.T) {
	long := strings.Repeat("wordy content ", 80)
	items := []sessions.Item{{
		ID: "long-identifier-0123456789", Name: long, Preview: long,
		Project: "/a/very/long/project/path/that/keeps/going", UpdatedAt: testNow.Add(-time.Minute), Messages: 42,
	}}
	cases := []struct{ width, height int }{
		{0, 5}, {10, 1}, {12, 3}, {20, 5}, {30, 8}, {67, 6}, {68, 5}, {100, 4}, {40, 0},
	}
	for _, tc := range cases {
		m := sessions.New(sessions.Options{Items: items, PageSize: 10})
		lines := m.Render(env(tc.width, tc.height))
		requireFits(t, lines, max(tc.width, 0), max(tc.height, 0))
	}
}

func TestNarrowSearchAndRenameFits(t *testing.T) {
	for _, width := range []int{8, 14, 22, 40} {
		m := sessions.New(sessions.Options{Items: fixture(), Projects: projects(), PageSize: 10})
		press(t, m, key("/"))
		typeText(t, m, strings.Repeat("q", 40))
		requireFits(t, m.Render(env(width, 10)), width, 10)
		press(t, m, key("esc"))
		press(t, m, key("r"))
		typeText(t, m, strings.Repeat("n", 40))
		requireFits(t, m.Render(env(width, 10)), width, 10)
		cursor, ok := m.Cursor(env(width, 10))
		require.True(t, ok)
		require.GreaterOrEqual(t, cursor.X, 0)
		require.Less(t, cursor.X, width)
	}
}

func TestSearchCursor(t *testing.T) {
	m := sessions.New(sessions.Options{Items: fixture(), PageSize: 10})
	_, ok := m.Cursor(env(80, 12))
	require.False(t, ok)

	press(t, m, key("/"))
	cursor, ok := m.Cursor(env(80, 12))
	require.True(t, ok)
	require.Equal(t, 0, cursor.Y)
	require.Equal(t, len("Search: "), cursor.X)
	typeText(t, m, "ab")
	cursor, _ = m.Cursor(env(80, 12))
	require.Equal(t, len("Search: ")+2, cursor.X)
}

func TestClickSelectsRow(t *testing.T) {
	m := sessions.New(sessions.Options{Items: fixture(), PageSize: 10})
	lines := m.Render(env(100, 20))
	requireFits(t, lines, 100, 20)

	// Header is three rows; the second list row is the third item.
	press(t, m, tea.MouseClickMsg{X: 1, Y: 4, Button: tea.MouseLeft})
	item, ok := m.Selected()
	require.True(t, ok)
	require.Equal(t, "s1", item.ID)
}

func TestPasteGoesIntoActiveField(t *testing.T) {
	m := sessions.New(sessions.Options{Items: fixture(), PageSize: 10})
	event, cmd := press(t, m, tea.PasteMsg{Content: "ignored"})
	require.Empty(t, event.Kind)
	require.Nil(t, cmd)
	require.NotContains(t, renderText(m.Render(env(80, 12))), "ignored")

	press(t, m, key("/"))
	press(t, m, tea.PasteMsg{Content: "beta build"})
	require.Contains(t, renderText(m.Render(env(80, 12))), "Search: beta build")
	event, _ = press(t, m, key("enter"))
	require.Equal(t, "beta build", event.Value)

	press(t, m, key("r"))
	press(t, m, tea.PasteMsg{Content: " pasted"})
	event, _ = press(t, m, key("enter"))
	require.Equal(t, "pasted", event.Data)
}

func TestLoadStartsFirstFill(t *testing.T) {
	var calls []loadCall
	m := sessions.New(sessions.Options{PageSize: 3, Loader: loader(&calls)})
	cmd := m.Load()
	require.NotNil(t, cmd)
	require.Len(t, calls, 1)
	require.Equal(t, sessions.Query{Limit: 3}, calls[0].query)
	require.Contains(t, renderText(m.Render(env(80, 12))), "Loading conversations")
}
