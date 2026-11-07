package agentsview_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/tui/agentsview"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

var testNow = time.Date(2026, 2, 3, 14, 5, 6, 0, time.UTC)

func env(width, height int, now time.Time) overlay.Env {
	return overlay.Env{Width: width, Height: height, Theme: theme.New(true), Now: now}
}

func key(name string) tea.KeyPressMsg {
	switch name {
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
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
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	default:
		runes := []rune(name)
		return tea.KeyPressMsg{Code: runes[0], Text: name}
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

func fixture(now time.Time) []client.AgentView {
	return []client.AgentView{
		// Deliberately scrambled: Set must rebuild the tree from Parent/Depth.
		{
			ID: "tests", Name: "build/tests", Parent: "build", Depth: 2, Status: "stopped",
			Description: "Runs the test suite", LastError: "tests failed: boom",
			StartedAt: now.Add(-2*time.Minute - 10*time.Second), ContextTokens: 12000,
		},
		{
			ID: "lead", Name: "lead", Depth: 0, Status: "running",
			Description: "Coordinates the team", StartedAt: now.Add(-time.Hour), ContextTokens: 8000,
		},
		{
			ID: "build", Name: "build", Parent: "lead", Depth: 1, Status: "running",
			CurrentTool: "bash", Description: "Builds the parser",
			StartedAt: now.Add(-3 * time.Minute), ContextTokens: 12000,
		},
		{
			ID: "review", Name: "review", Parent: "lead", Depth: 1, Status: "stopped",
			Description: "Reviews the diff", StartedAt: now.Add(-2 * time.Minute),
		},
	}
}

func TestOverviewTreeOrderAndIndentation(t *testing.T) {
	overview := agentsview.NewOverview()
	overview.Set(fixture(testNow), nil, "")

	lines := overview.Render(env(120, 20, testNow))
	requireFits(t, lines, 120, 20)
	text := renderText(lines)
	for _, pair := range [][2]string{
		{"Coordinates the team", "Builds the parser"},
		{"Builds the parser", "Runs the test suite"},
		{"Runs the test suite", "Reviews the diff"},
	} {
		first, second := strings.Index(text, pair[0]), strings.Index(text, pair[1])
		require.GreaterOrEqual(t, first, 0, "missing %q", pair[0])
		require.GreaterOrEqual(t, second, 0, "missing %q", pair[1])
		require.Less(t, first, second, "tree order: %q must precede %q", pair[0], pair[1])
	}

	var rootLine, childLine string
	for _, line := range lines {
		plain := xansi.Strip(line)
		switch {
		case strings.Contains(plain, "Coordinates the team"):
			rootLine = plain
		case strings.Contains(plain, "Runs the test suite"):
			childLine = plain
		}
	}
	require.NotContains(t, rootLine, "└─")
	require.Contains(t, childLine, "└─")
	require.True(t, strings.HasPrefix(childLine, "    └─"), "depth 2 row should be indented: %q", childLine)
}

func TestOverviewSelectionWrapsAndEmitsEvents(t *testing.T) {
	overview := agentsview.NewOverview()
	overview.Set(fixture(testNow), nil, "")

	// Up from the first row wraps to the last row (review).
	_, _, handled := overview.Handle(key("up"))
	require.True(t, handled)
	event, _, handled := overview.Handle(key("enter"))
	require.True(t, handled)
	require.Equal(t, overlay.Event{Kind: "open", Value: "review"}, event)

	event, _, handled = overview.Handle(key("r"))
	require.True(t, handled)
	require.Equal(t, overlay.Event{Kind: "return"}, event)

	event, _, handled = overview.Handle(key("esc"))
	require.True(t, handled)
	require.Equal(t, overlay.Event{Kind: "close"}, event)

	// Four downs from lead walk the tree and wrap back to lead.
	overview.Set(fixture(testNow), nil, "")
	_, _, _ = overview.Handle(key("home"))
	for range 4 {
		_, _, _ = overview.Handle(key("down"))
	}
	event, _, _ = overview.Handle(key("enter"))
	require.Equal(t, overlay.Event{Kind: "open", Value: "lead"}, event)

	// j is the same as down.
	_, _, _ = overview.Handle(key("j"))
	event, _, _ = overview.Handle(key("enter"))
	require.Equal(t, overlay.Event{Kind: "open", Value: "build"}, event)

	_, _, handled = overview.Handle(key("z"))
	require.False(t, handled)
}

func TestOverviewPreservesSelectionAndFollowsCurrent(t *testing.T) {
	overview := agentsview.NewOverview()
	views := fixture(testNow)
	overview.Set(views, nil, "")
	_, _, _ = overview.Handle(key("down")) // build

	// A team refresh with the same current must keep the user's selection.
	overview.Set(views, nil, "")
	event, _, _ := overview.Handle(key("enter"))
	require.Equal(t, "build", event.Value)

	// A new current agent moves the selection.
	overview.Set(views, nil, "review")
	event, _, _ = overview.Handle(key("enter"))
	require.Equal(t, "review", event.Value)

	// While the current agent stays the same, the user can move away.
	_, _, _ = overview.Handle(key("up")) // build/tests
	overview.Set(views, nil, "review")
	event, _, _ = overview.Handle(key("enter"))
	require.Equal(t, "build/tests", event.Value)

	// current also accepts an agent ID.
	overview.Set(views, nil, "tests")
	event, _, _ = overview.Handle(key("enter"))
	require.Equal(t, "build/tests", event.Value)

	// Returning to the lead (empty current) selects the root row.
	overview.Set(views, nil, "")
	event, _, _ = overview.Handle(key("enter"))
	require.Equal(t, "lead", event.Value)
}

func TestOverviewRendersUnreadFailureTokensAndElapsed(t *testing.T) {
	overview := agentsview.NewOverview()
	overview.Set(fixture(testNow), map[string]int{"build/tests": 2}, "")
	_, _, _ = overview.Handle(key("down"))
	_, _, _ = overview.Handle(key("down")) // select build/tests

	lines := overview.Render(env(120, 22, testNow))
	requireFits(t, lines, 120, 22)
	text := renderText(lines)
	require.Contains(t, text, "2 new")
	require.Contains(t, text, "✖")
	require.Contains(t, text, "failed")
	require.Contains(t, text, "tests failed: boom")
	require.Contains(t, text, "2m10s")
	require.Contains(t, text, "12k")
	require.Contains(t, text, "2 unread")

	// The stopped-but-healthy agent gets the completed icon.
	require.Contains(t, text, "✔")

	// Even a short terminal keeps the selected agent's error visible.
	short := renderText(overview.Render(env(100, 10, testNow)))
	require.Contains(t, short, "tests failed: boom")
}

func TestOverviewHeaderCountsWorkingAndUnread(t *testing.T) {
	overview := agentsview.NewOverview()
	overview.Set(fixture(testNow), map[string]int{"build/tests": 2, "review": 1}, "")
	text := renderText(overview.Render(env(100, 18, testNow)))
	require.Contains(t, text, "4 agents")
	require.Contains(t, text, "2 working")
	require.Contains(t, text, "3 unread")
}

func TestOverviewEmptyState(t *testing.T) {
	for _, views := range [][]client.AgentView{
		nil,
		{{ID: "lead", Name: "lead", Depth: 0, Status: "running", StartedAt: testNow.Add(-time.Minute)}},
	} {
		overview := agentsview.NewOverview()
		overview.Set(views, nil, "")
		lines := overview.Render(env(60, 10, testNow))
		requireFits(t, lines, 60, 10)
		text := renderText(lines)
		require.Contains(t, text, "No subagents yet")
		require.Contains(t, text, "subagent tool")
	}

	// A short terminal only shows what fits.
	lines := agentsview.NewOverview().Render(env(30, 2, testNow))
	requireFits(t, lines, 30, 2)
}

func TestOverviewSelectionStaysVisibleWhileResizing(t *testing.T) {
	views := make([]client.AgentView, 0, 13)
	views = append(views, client.AgentView{ID: "lead", Name: "lead", Depth: 0, Status: "running", Description: "Coordinates the team", StartedAt: testNow.Add(-time.Hour)})
	for i := range 12 {
		views = append(views, client.AgentView{
			ID: fmt.Sprintf("agent-%02d", i), Name: fmt.Sprintf("agent-%02d", i), Parent: "lead", Depth: 1,
			Status: "running", Description: fmt.Sprintf("task number %02d", i),
			StartedAt: testNow.Add(-time.Duration(12-i) * time.Minute),
		})
	}
	overview := agentsview.NewOverview()
	overview.Set(views, nil, "")
	_, _, _ = overview.Handle(key("up")) // wrap to the last agent

	for _, size := range []struct{ width, height int }{{100, 6}, {100, 20}, {60, 8}, {120, 12}} {
		lines := overview.Render(env(size.width, size.height, testNow))
		requireFits(t, lines, size.width, size.height)
		text := renderText(lines)
		require.Contains(t, text, "agent-11", "selected last agent must remain visible at %dx%d", size.width, size.height)
		require.Contains(t, text, "task number 11")
	}

	_, _, _ = overview.Handle(key("home"))
	for _, height := range []int{5, 9, 21} {
		lines := overview.Render(env(100, height, testNow))
		requireFits(t, lines, 100, height)
		require.Contains(t, renderText(lines), "lead")
	}
}

func TestOverviewPagingKeys(t *testing.T) {
	views := make([]client.AgentView, 0, 31)
	views = append(views, client.AgentView{ID: "lead", Name: "lead", Depth: 0, Status: "running", StartedAt: testNow.Add(-time.Hour)})
	for i := range 30 {
		views = append(views, client.AgentView{
			ID: fmt.Sprintf("a%02d", i), Name: fmt.Sprintf("a%02d", i), Parent: "lead", Depth: 1,
			Status: "idle", Description: fmt.Sprintf("task %02d", i), StartedAt: testNow.Add(-time.Duration(30-i) * time.Minute),
		})
	}
	overview := agentsview.NewOverview()
	overview.Set(views, nil, "")
	lines := overview.Render(env(80, 12, testNow))
	requireFits(t, lines, 80, 12)

	_, _, _ = overview.Handle(key("end"))
	event, _, _ := overview.Handle(key("enter"))
	require.Equal(t, "a29", event.Value)

	_, _, _ = overview.Handle(key("pgup"))
	event, _, _ = overview.Handle(key("enter"))
	require.Equal(t, "a21", event.Value)

	_, _, _ = overview.Handle(key("pgdown"))
	event, _, _ = overview.Handle(key("enter"))
	require.Equal(t, "a29", event.Value)

	_, _, _ = overview.Handle(key("home"))
	event, _, _ = overview.Handle(key("enter"))
	require.Equal(t, "lead", event.Value)
}

func TestOverviewFooterAndCursor(t *testing.T) {
	overview := agentsview.NewOverview()
	require.Equal(t, overlay.Center, overview.Kind())
	require.Equal(t, "Agents", overview.Title())
	_, ok := overview.Cursor(env(80, 20, testNow))
	require.False(t, ok)

	for _, width := range []int{8, 24, 40, 80} {
		footer := overview.Footer(env(width, 20, testNow))
		require.LessOrEqual(t, lipgloss.Width(footer), width)
	}
	for _, width := range []int{16, 24, 40, 80} {
		require.Contains(t, xansi.Strip(overview.Footer(env(width, 20, testNow))), "esc")
	}
	require.Contains(t, xansi.Strip(overview.Footer(env(80, 20, testNow))), "enter")
	require.Contains(t, xansi.Strip(overview.Footer(env(80, 20, testNow))), "r")
}

func TestOverviewNarrowWidthsAreSafe(t *testing.T) {
	overview := agentsview.NewOverview()
	overview.Set(fixture(testNow), map[string]int{"build/tests": 2}, "")
	_, _, _ = overview.Handle(key("up")) // select the last row

	for width := 1; width <= 80; width++ {
		lines := overview.Render(env(width, 12, testNow))
		requireFits(t, lines, width, 12)
	}
	for height := 1; height <= 8; height++ {
		lines := overview.Render(env(40, height, testNow))
		requireFits(t, lines, 40, height)
	}
}

func TestElapsed(t *testing.T) {
	now := time.Date(2026, 2, 3, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		started time.Time
		want    string
	}{
		{time.Time{}, "—"},
		{now.Add(-3 * time.Second), "3s"},
		{now.Add(-59 * time.Second), "59s"},
		{now.Add(-time.Minute), "1m00s"},
		{now.Add(-2*time.Minute - 10*time.Second), "2m10s"},
		{now.Add(-time.Hour), "1h00m"},
		{now.Add(-time.Hour - 4*time.Minute - 30*time.Second), "1h04m"},
		{now.Add(-25 * time.Hour), "1d01h"},
		{now.Add(time.Minute), "0s"},
	} {
		require.Equal(t, test.want, agentsview.Elapsed(now, test.started))
	}
}

func TestPreview(t *testing.T) {
	require.Equal(t, "", agentsview.Preview("  \n\t ", 20))
	require.Equal(t, "", agentsview.Preview("hello", 0))
	require.Equal(t, "hello world", agentsview.Preview("  hello\n\nworld  ", 20))
	require.Equal(t, "abc…", agentsview.Preview("abcdef", 4))
	require.Equal(t, "…", agentsview.Preview("abcdef", 1))

	colored := "\x1b[31mabcdef\x1b[0m"
	preview := agentsview.Preview(colored, 4)
	require.Equal(t, "abc…", xansi.Strip(preview))
	require.LessOrEqual(t, lipgloss.Width(preview), 4)
}

func timelineEntries(base time.Time) []agentsview.Entry {
	return []agentsview.Entry{
		{At: base.Add(3 * time.Second), Kind: agentsview.KindResult, Agent: "build", Text: "finished parser", Status: "completed"},
		{At: base, Kind: agentsview.KindDelegation, Agent: "lead", Text: "delegated parser to build", Status: "running"},
		{At: base.Add(2 * time.Second), Kind: agentsview.KindTool, Agent: "build", Text: "go test ./...", Status: "running"},
		{At: base.Add(1 * time.Second), Kind: agentsview.KindMessage, Agent: "review", Text: "looks good", Status: "ok", Unread: true},
		{At: base.Add(4 * time.Second), Kind: agentsview.KindError, Agent: "review", Text: "lint failed", Status: "failed"},
	}
}

func TestTimelineChronologicalOrderIconsAndStatus(t *testing.T) {
	base := time.Date(2026, 2, 3, 14, 5, 0, 0, time.UTC)
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(timelineEntries(base))
	timeline.SetAgents([]string{"lead", "build", "review"})

	require.Equal(t, overlay.Full, timeline.Kind())
	require.Equal(t, "Timeline", timeline.Title())
	require.Equal(t, "all", timeline.Filter())

	lines := timeline.Render(env(110, 30, testNow))
	requireFits(t, lines, 110, 30)
	text := renderText(lines)

	last := -1
	for _, want := range []string{"14:05:00", "14:05:01", "14:05:02", "14:05:03", "14:05:04"} {
		index := strings.Index(text, want)
		require.GreaterOrEqual(t, index, 0, "missing timestamp %s", want)
		require.Greater(t, index, last, "timestamps must be chronological")
		last = index
	}
	last = -1
	for _, want := range []string{"delegated parser to build", "looks good", "go test ./...", "finished parser", "lint failed"} {
		index := strings.Index(text, want)
		require.GreaterOrEqual(t, index, 0, "missing %q", want)
		require.Greater(t, index, last, "entries must be chronological")
		last = index
	}

	for _, icon := range []string{"↳", "✉", "⚙", "✔", "✖"} {
		require.Contains(t, text, icon)
	}
	require.Contains(t, text, "[completed]")
	require.Contains(t, text, "[failed]")
	require.Contains(t, text, "delegation")
	require.Contains(t, text, "message")

	var unreadText, readText string
	for _, line := range lines {
		plain := xansi.Strip(line)
		switch {
		case strings.Contains(plain, "looks good"):
			unreadText = plain
		case strings.Contains(plain, "finished parser"):
			readText = plain
		}
	}
	require.Contains(t, unreadText, "●")
	require.NotContains(t, readText, "●")
}

func TestTimelineFilterCyclesAllAgents(t *testing.T) {
	base := time.Date(2026, 2, 3, 14, 5, 0, 0, time.UTC)
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(timelineEntries(base))
	timeline.SetAgents([]string{"lead", "build", "review"})

	check := func(filter string, present, absent []string) {
		t.Helper()
		require.Equal(t, filter, timeline.Filter())
		text := renderText(timeline.Render(env(110, 30, testNow)))
		for _, want := range present {
			require.Contains(t, text, want)
		}
		for _, unwanted := range absent {
			require.NotContains(t, text, unwanted)
		}
	}

	_, _, handled := timeline.Handle(key("tab"))
	require.True(t, handled)
	check("lead", []string{"delegated parser to build"}, []string{"go test ./...", "looks good", "finished parser"})

	_, _, _ = timeline.Handle(key("tab"))
	check("build", []string{"go test ./...", "finished parser"}, []string{"delegated parser to build", "looks good", "lint failed"})

	_, _, _ = timeline.Handle(key("tab"))
	check("review", []string{"looks good", "lint failed"}, []string{"delegated parser to build", "go test ./..."})

	_, _, _ = timeline.Handle(key("tab"))
	check("all", []string{"delegated parser to build", "go test ./...", "looks good", "finished parser", "lint failed"}, nil)

	_, _, _ = timeline.Handle(key("shift+tab"))
	check("review", []string{"looks good", "lint failed"}, []string{"delegated parser to build"})
}

func TestTimelineScrolling(t *testing.T) {
	base := time.Date(2026, 2, 3, 14, 5, 0, 0, time.UTC)
	entries := make([]agentsview.Entry, 50)
	for i := range entries {
		entries[i] = agentsview.Entry{
			At: base.Add(time.Duration(i) * time.Second), Kind: agentsview.KindMessage,
			Agent: "build", Text: fmt.Sprintf("entry-%02d", i), Status: "ok",
		}
	}
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(entries)
	timeline.SetAgents([]string{"build"})

	lines := timeline.Render(env(80, 12, testNow))
	requireFits(t, lines, 80, 12)
	text := renderText(lines)
	require.Contains(t, text, "entry-49")
	require.NotContains(t, text, "entry-00")

	_, _, _ = timeline.Handle(key("home"))
	text = renderText(timeline.Render(env(80, 12, testNow)))
	require.Contains(t, text, "entry-00")
	require.NotContains(t, text, "entry-49")

	_, _, _ = timeline.Handle(key("end"))
	text = renderText(timeline.Render(env(80, 12, testNow)))
	require.Contains(t, text, "entry-49")
	require.NotContains(t, text, "entry-00")

	_, _, _ = timeline.Handle(key("pgup"))
	text = renderText(timeline.Render(env(80, 12, testNow)))
	require.Contains(t, text, "entry-38")
	require.NotContains(t, text, "entry-49")

	_, _, _ = timeline.Handle(key("pgdown"))
	text = renderText(timeline.Render(env(80, 12, testNow)))
	require.Contains(t, text, "entry-49")

	_, _, _ = timeline.Handle(key("k"))
	text = renderText(timeline.Render(env(80, 12, testNow)))
	require.Contains(t, text, "entry-48")
	require.NotContains(t, text, "entry-49")

	_, _, _ = timeline.Handle(key("j"))
	text = renderText(timeline.Render(env(80, 12, testNow)))
	require.Contains(t, text, "entry-49")

	// Boundaries clamp instead of wrapping.
	_, _, _ = timeline.Handle(key("home"))
	_, _, _ = timeline.Handle(key("k"))
	text = renderText(timeline.Render(env(80, 12, testNow)))
	require.Contains(t, text, "entry-00")

	_, _, _ = timeline.Handle(key("end"))
	_, _, _ = timeline.Handle(key("j"))
	text = renderText(timeline.Render(env(80, 12, testNow)))
	require.Contains(t, text, "entry-49")
}

func TestTimelineFollowsTailUntilScrolledUp(t *testing.T) {
	base := time.Date(2026, 2, 3, 14, 5, 0, 0, time.UTC)
	entries := make([]agentsview.Entry, 0, 22)
	entries = append(entries, agentsview.Entry{At: base, Kind: agentsview.KindMessage, Agent: "build", Text: "old-entry", Status: "ok"})
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(entries)
	for i := range 20 {
		entries = append(entries, agentsview.Entry{
			At: base.Add(time.Duration(i+1) * time.Second), Kind: agentsview.KindTool,
			Agent: "build", Text: fmt.Sprintf("new-entry-%02d", i), Status: "running",
		})
	}
	timeline.SetEntries(entries)
	text := renderText(timeline.Render(env(80, 10, testNow)))
	require.Contains(t, text, "new-entry-19")
	require.NotContains(t, text, "old-entry")

	_, _, _ = timeline.Handle(key("home"))
	timeline.SetEntries(append(entries, agentsview.Entry{
		At: base.Add(time.Hour), Kind: agentsview.KindResult, Agent: "build", Text: "late-entry", Status: "completed",
	}))
	text = renderText(timeline.Render(env(80, 10, testNow)))
	require.Contains(t, text, "old-entry")
	require.NotContains(t, text, "late-entry")

	_, _, _ = timeline.Handle(key("end"))
	text = renderText(timeline.Render(env(80, 10, testNow)))
	require.Contains(t, text, "late-entry")
}

func TestTimelineEmptyStates(t *testing.T) {
	timeline := agentsview.NewTimeline()
	lines := timeline.Render(env(60, 10, testNow))
	requireFits(t, lines, 60, 10)
	text := renderText(lines)
	require.Contains(t, text, "No activity yet")
	require.Contains(t, text, "Delegation")

	base := time.Date(2026, 2, 3, 14, 5, 0, 0, time.UTC)
	timeline.SetEntries([]agentsview.Entry{{At: base, Kind: agentsview.KindTool, Agent: "build", Text: "go test", Status: "running"}})
	timeline.SetAgents([]string{"lead", "build"})
	_, _, _ = timeline.Handle(key("tab")) // lead
	text = renderText(timeline.Render(env(60, 10, testNow)))
	require.Contains(t, text, "No entries for lead")
	require.Contains(t, text, "Press tab")
}

func TestTimelineFooterAndCursor(t *testing.T) {
	timeline := agentsview.NewTimeline()
	require.Equal(t, overlay.Full, timeline.Kind())
	require.Equal(t, "Timeline", timeline.Title())
	_, ok := timeline.Cursor(env(80, 20, testNow))
	require.False(t, ok)

	for _, width := range []int{2, 10, 24, 44, 70, 120} {
		footer := timeline.Footer(env(width, 20, testNow))
		require.LessOrEqual(t, lipgloss.Width(footer), width)
	}
	require.Contains(t, xansi.Strip(timeline.Footer(env(80, 20, testNow))), "tab")
	require.Contains(t, xansi.Strip(timeline.Footer(env(80, 20, testNow))), "esc")

	event, _, handled := timeline.Handle(key("esc"))
	require.True(t, handled)
	require.Equal(t, overlay.Event{Kind: "close"}, event)

	// Unknown keys are left for the app.
	_, _, handled = timeline.Handle(key("z"))
	require.False(t, handled)
}

func TestTimelineFooterShowsScrollPosition(t *testing.T) {
	base := time.Date(2026, 2, 3, 14, 5, 0, 0, time.UTC)
	timeline := agentsview.NewTimeline()
	entries := make([]agentsview.Entry, 0, 20)
	for i := range 20 {
		entries = append(entries, agentsview.Entry{
			At: base.Add(time.Duration(i) * time.Second), Kind: agentsview.KindMessage,
			Agent: "build", Text: fmt.Sprintf("event %02d", i), Status: "ok",
		})
	}
	timeline.SetEntries(entries)

	requireFits(t, timeline.Render(env(80, 8, testNow)), 80, 8)
	footer := xansi.Strip(timeline.Footer(env(80, 8, testNow)))
	require.Contains(t, footer, "↑")
	require.Contains(t, footer, "more", "the footer shows how much is hidden above")
	require.NotContains(t, footer, "↓", "following the tail hides nothing below")

	_, _, _ = timeline.Handle(key("home"))
	requireFits(t, timeline.Render(env(80, 8, testNow)), 80, 8)
	footer = xansi.Strip(timeline.Footer(env(80, 8, testNow)))
	require.Contains(t, footer, "↓")
	require.Contains(t, footer, "more")
	require.NotContains(t, footer, "↑")

	_, _, _ = timeline.Handle(key("down"))
	requireFits(t, timeline.Render(env(80, 8, testNow)), 80, 8)
	footer = xansi.Strip(timeline.Footer(env(80, 8, testNow)))
	require.Contains(t, footer, "↑")
	require.Contains(t, footer, "↓")
	require.LessOrEqual(t, lipgloss.Width(footer), 80)
}

func TestTimelineNarrowWidthsAreSafe(t *testing.T) {
	base := time.Date(2026, 2, 3, 14, 5, 0, 0, time.UTC)
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(timelineEntries(base))
	timeline.SetAgents([]string{"lead", "build", "review"})

	for width := 1; width <= 80; width++ {
		lines := timeline.Render(env(width, 12, testNow))
		requireFits(t, lines, width, 12)
	}
	for height := 1; height <= 8; height++ {
		lines := timeline.Render(env(40, height, testNow))
		requireFits(t, lines, 40, height)
	}
	// Very long unbroken text must still fit.
	timeline.SetEntries([]agentsview.Entry{{
		At: base, Kind: agentsview.KindMessage, Agent: "very-long-agent-name-that-keeps-going",
		Text: strings.Repeat("x", 400), Status: "running", Unread: true,
	}})
	for _, width := range []int{3, 12, 25, 40} {
		requireFits(t, timeline.Render(env(width, 6, testNow)), width, 6)
	}
}

func TestTimelineSortsEqualTimesStably(t *testing.T) {
	at := time.Date(2026, 2, 3, 14, 5, 0, 0, time.UTC)
	timeline := agentsview.NewTimeline()
	timeline.SetEntries([]agentsview.Entry{
		{At: at, Kind: agentsview.KindMessage, Agent: "a", Text: "first", Status: "ok"},
		{At: at, Kind: agentsview.KindMessage, Agent: "a", Text: "second", Status: "ok"},
	})
	text := renderText(timeline.Render(env(80, 10, testNow)))
	require.Less(t, strings.Index(text, "first"), strings.Index(text, "second"))
}

func TestOverviewFailedAndBlockedStatesWithoutLastError(t *testing.T) {
	views := []client.AgentView{
		{ID: "lead", Name: "lead", Depth: 0, Status: "running", Description: "Coordinates the team", StartedAt: testNow.Add(-time.Hour)},
		{ID: "failed", Name: "failed-agent", Parent: "lead", Depth: 1, Status: "failed", Description: "Could not finish", StartedAt: testNow.Add(-time.Minute)},
		{ID: "blocked", Name: "blocked-agent", Parent: "lead", Depth: 1, Status: "blocked", Description: "Waiting on a dependency", StartedAt: testNow.Add(-time.Minute)},
	}
	overview := agentsview.NewOverview()
	overview.Set(views, nil, "")
	text := renderText(overview.Render(env(100, 20, testNow)))
	require.Contains(t, text, "✖")
	require.Contains(t, text, "failed")
	require.Contains(t, text, "⊘")
	require.Contains(t, text, "blocked")
}

func TestOverviewKeepsSiblingOrderFromTheApp(t *testing.T) {
	// Team updates already arrive in spawn/tree order. Siblings must not be
	// re-sorted (zero StartedAt would otherwise fall back to name order).
	views := []client.AgentView{
		{ID: "z", Name: "zulu", Parent: "lead", Depth: 1, Description: "task zulu"},
		{ID: "a", Name: "alpha", Parent: "lead", Depth: 1, Description: "task alpha"},
		{ID: "lead", Name: "lead", Depth: 0, Description: "Coordinates the team"},
	}
	overview := agentsview.NewOverview()
	overview.Set(views, nil, "")
	text := renderText(overview.Render(env(100, 20, testNow)))
	require.Less(t, strings.Index(text, "task zulu"), strings.Index(text, "task alpha"))
}

func TestModalsConsumePasteAndClicks(t *testing.T) {
	for _, modal := range []overlay.Modal{agentsview.NewOverview(), agentsview.NewTimeline()} {
		_, _, handled := modal.Handle(tea.PasteMsg{Content: "should not reach the composer"})
		require.True(t, handled)
		_, _, handled = modal.Handle(tea.MouseClickMsg{X: 1, Y: 1, Button: tea.MouseLeft})
		require.True(t, handled)
	}
}
