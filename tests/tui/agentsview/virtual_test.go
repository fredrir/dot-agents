package agentsview_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/tui/agentsview"
)

var virtualBase = time.Date(2026, 2, 3, 12, 0, 0, 0, time.UTC)

// shortEntries builds one-line entries in chronological order. Text is unique
// so tests can tell exactly which window is visible.
func shortEntries(n int) []agentsview.Entry {
	entries := make([]agentsview.Entry, n)
	for i := range entries {
		entries[i] = agentsview.Entry{
			At: virtualBase.Add(time.Duration(i) * time.Second), Kind: agentsview.KindMessage,
			Agent: fmt.Sprintf("agent-%d", i%7), Text: fmt.Sprintf("event-%05d", i), Status: "ok",
		}
		if i%10 == 0 {
			entries[i].Unread = true
		}
	}
	return entries
}

func virtualViews(n int) []client.AgentView {
	views := make([]client.AgentView, 0, n)
	views = append(views, client.AgentView{
		ID: "lead", Name: "lead", Depth: 0, Status: "running",
		Description: "Coordinates the team", StartedAt: virtualBase.Add(-time.Hour),
	})
	for i := 1; i < n; i++ {
		views = append(views, client.AgentView{
			ID: fmt.Sprintf("id-%05d", i), Name: fmt.Sprintf("agent-%05d", i),
			Parent: "lead", Depth: 1, Status: "running",
			Description: fmt.Sprintf("task-%05d", i), StartedAt: virtualBase.Add(-time.Duration(i) * time.Second),
		})
	}
	return views
}

func timelineCacheLimit(height int) int { return 2*max(height-1, 1) + 64 }

// selectedRow reports whether some rendered line contains both the row marker
// and the given name. The marker and name are separated by the tree prefix and
// an icon, so a plain substring match would be too strict.
func selectedRow(lines []string, name string) bool {
	for _, line := range lines {
		plain := xansi.Strip(line)
		if strings.Contains(plain, "▸") && strings.Contains(plain, name) {
			return true
		}
	}
	return false
}

func TestTimelineRenderIsVirtualized(t *testing.T) {
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(shortEntries(10_000))
	environment := env(100, 30, testNow)

	lines := timeline.Render(environment)
	requireFits(t, lines, 100, 30)
	require.Contains(t, renderText(lines), "event-09999")
	require.NotContains(t, renderText(lines), "event-00000")

	stats := timeline.CacheStats()
	require.Equal(t, 10_000, stats.Entries)
	require.Positive(t, stats.Rendered)
	require.LessOrEqual(t, stats.Rendered, timelineCacheLimit(30), "only the visible window may be cached")
	require.LessOrEqual(t, stats.Lines, timelineCacheLimit(30), "one-line entries cache one line each")
	require.Less(t, stats.Rendered, 100, "10k entries must not all be rendered")

	// A second frame reuses every cached block and is byte identical.
	again := timeline.Render(environment)
	require.Equal(t, lines, again)
	require.Equal(t, stats, timeline.CacheStats())
}

func TestTimelineScrollKeepsCacheBounded(t *testing.T) {
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(shortEntries(10_000))
	environment := env(80, 12, testNow)
	_, _, _ = timeline.Handle(key("home"))

	for i := 0; i < 600; i++ {
		_, _, _ = timeline.Handle(key("down"))
		lines := timeline.Render(environment)
		requireFits(t, lines, 80, 12)
		if i%50 == 0 {
			stats := timeline.CacheStats()
			require.LessOrEqual(t, stats.Rendered, timelineCacheLimit(12), "step %d", i)
		}
	}
	// Jump to the tail: the window is far from the scroll start and the cache
	// must still be bounded.
	_, _, _ = timeline.Handle(key("end"))
	lines := timeline.Render(environment)
	requireFits(t, lines, 80, 12)
	require.Contains(t, renderText(lines), "event-09999")
	require.LessOrEqual(t, timeline.CacheStats().Rendered, timelineCacheLimit(12))
}

func TestTimelineRenderDoesNotChangeScrollOrFilter(t *testing.T) {
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(shortEntries(500))
	timeline.SetAgents([]string{"agent-0", "agent-1"})
	environment := env(80, 12, testNow)

	// Following the tail: rendering twice must not move the window.
	tail := timeline.Render(environment)
	require.Contains(t, renderText(tail), "event-00498")
	require.Equal(t, "all", timeline.Filter())
	require.Equal(t, tail, timeline.Render(environment))
	require.Equal(t, "all", timeline.Filter())

	// Scrolled to the top: rendering repeatedly must keep the same first line
	// and must not silently pin the feed back to the tail.
	_, _, _ = timeline.Handle(key("home"))
	top := timeline.Render(environment)
	require.Contains(t, renderText(top), "event-00000")
	require.NotContains(t, renderText(top), "event-00498")
	for range 5 {
		require.Equal(t, top, timeline.Render(environment))
	}
	footer := xansi.Strip(timeline.Footer(environment))
	require.Contains(t, footer, "↓")
	require.NotContains(t, footer, "↑")

	// Filter state survives rendering too.
	_, _, _ = timeline.Handle(key("tab"))
	filtered := timeline.Filter()
	require.NotEqual(t, "all", filtered)
	first := timeline.Render(environment)
	require.Equal(t, filtered, timeline.Filter())
	require.Equal(t, first, timeline.Render(environment))
	require.Equal(t, filtered, timeline.Filter())
}

func TestTimelineTailFollowOnlyMovesOnInput(t *testing.T) {
	timeline := agentsview.NewTimeline()
	entries := shortEntries(5_000)
	timeline.SetEntries(entries)
	environment := env(100, 20, testNow)
	require.Contains(t, renderText(timeline.Render(environment)), "event-04999")

	// Still following: a new entry appears at the tail without key input.
	entries = append(entries, agentsview.Entry{
		At: virtualBase.Add(10 * time.Hour), Kind: agentsview.KindResult,
		Agent: "agent-1", Text: "newest-event", Status: "completed",
	})
	timeline.SetEntries(entries)
	lines := timeline.Render(environment)
	require.Contains(t, renderText(lines), "newest-event")
	require.Equal(t, lines, timeline.Render(environment), "rendering must not disturb follow mode")

	// Scrolled away: new entries do not move the window until End.
	_, _, _ = timeline.Handle(key("home"))
	entries = append(entries, agentsview.Entry{
		At: virtualBase.Add(20 * time.Hour), Kind: agentsview.KindResult,
		Agent: "agent-1", Text: "later-event", Status: "completed",
	})
	timeline.SetEntries(entries)
	top := timeline.Render(environment)
	require.Contains(t, renderText(top), "event-00000")
	require.NotContains(t, renderText(top), "later-event")
	require.Equal(t, top, timeline.Render(environment))

	_, _, _ = timeline.Handle(key("end"))
	require.Contains(t, renderText(timeline.Render(environment)), "later-event")
}

func TestTimelineFilterVirtualizesAndPreservesState(t *testing.T) {
	entries := make([]agentsview.Entry, 0, 4_000)
	for i := range 4_000 {
		agent := "alpha"
		if i%2 == 1 {
			agent = "beta"
		}
		entries = append(entries, agentsview.Entry{
			At: virtualBase.Add(time.Duration(i) * time.Second), Kind: agentsview.KindMessage,
			Agent: agent, Text: fmt.Sprintf("%s-event-%05d", agent, i), Status: "ok",
		})
	}
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(entries)
	timeline.SetAgents([]string{"alpha", "beta", "ghost"})
	environment := env(100, 24, testNow)

	timeline.SetFilter("alpha")
	lines := timeline.Render(environment)
	requireFits(t, lines, 100, 24)
	text := renderText(lines)
	require.Contains(t, text, "agent: alpha")
	require.Contains(t, text, "alpha-event-03998")
	require.NotContains(t, text, "beta-event")
	stats := timeline.CacheStats()
	require.Equal(t, 2_000, stats.Entries)
	require.LessOrEqual(t, stats.Rendered, timelineCacheLimit(24))

	// Render must not clear or change the filter.
	require.Equal(t, "alpha", timeline.Filter())
	require.Equal(t, lines, timeline.Render(environment))
	require.Equal(t, "alpha", timeline.Filter())

	timeline.SetFilter("ghost")
	empty := renderText(timeline.Render(environment))
	require.Contains(t, empty, "No entries for ghost")
	require.Equal(t, 0, timeline.CacheStats().Entries)

	timeline.SetFilter("all")
	text = renderText(timeline.Render(environment))
	require.Contains(t, text, "all agents")
	require.Contains(t, text, "beta-event-03999")
	require.Equal(t, 4_000, timeline.CacheStats().Entries)
}

func TestTimelineUnreadMarkersInVirtualizedWindow(t *testing.T) {
	entries := shortEntries(2_000)
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(entries)
	_, _, _ = timeline.Handle(key("home"))

	lines := timeline.Render(env(100, 16, testNow))
	requireFits(t, lines, 100, 16)
	var unreadLine, readLine string
	for _, line := range lines {
		plain := xansi.Strip(line)
		switch {
		case strings.Contains(plain, "event-00000"):
			unreadLine = plain
		case strings.Contains(plain, "event-00001"):
			readLine = plain
		}
	}
	require.Contains(t, unreadLine, "●")
	require.NotContains(t, readLine, "●")

	// The header counts unread entries, not just the visible ones.
	footerless := renderText(timeline.Render(env(100, 16, testNow)))
	require.Contains(t, footerless, "200 unread")
}

func TestTimelineWrappedEntriesScrollByLines(t *testing.T) {
	entries := make([]agentsview.Entry, 120)
	for i := range entries {
		entries[i] = agentsview.Entry{
			At: virtualBase.Add(time.Duration(i) * time.Second), Kind: agentsview.KindTool,
			Agent: "agent-1", Status: "running",
			Text: strings.Repeat(fmt.Sprintf("mark-%03d ", i), 40),
		}
	}
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(entries)
	_, _, _ = timeline.Handle(key("home"))
	environment := env(40, 15, testNow)

	top := timeline.Render(environment)
	requireFits(t, top, 40, 15)
	require.Contains(t, renderText(top), "mark-000")
	require.NotContains(t, renderText(top), "mark-119")
	// Each entry wraps over many lines, so only a couple are in the window.
	stats := timeline.CacheStats()
	require.LessOrEqual(t, stats.Rendered, timelineCacheLimit(15))
	require.Less(t, stats.Rendered, 20)
	require.LessOrEqual(t, stats.Lines, 4*15+8)

	footer := xansi.Strip(timeline.Footer(environment))
	require.Contains(t, footer, "↓")
	require.NotContains(t, footer, "↑")

	for range 4 {
		_, _, _ = timeline.Handle(key("pgdown"))
	}
	middle := timeline.Render(environment)
	requireFits(t, middle, 40, 15)
	require.NotContains(t, renderText(middle), "mark-000")

	_, _, _ = timeline.Handle(key("end"))
	tail := timeline.Render(environment)
	requireFits(t, tail, 40, 15)
	require.Contains(t, renderText(tail), "mark-119")
	require.NotContains(t, renderText(tail), "mark-000")
	footer = xansi.Strip(timeline.Footer(environment))
	require.Contains(t, footer, "↑")
	require.NotContains(t, footer, "↓")
}

func TestTimelineResizeRebuildsCountsSafely(t *testing.T) {
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(shortEntries(10_000))
	_, _, _ = timeline.Handle(key("end"))

	for _, size := range []struct{ width, height int }{
		{100, 30}, {60, 12}, {40, 6}, {120, 40}, {100, 30},
	} {
		lines := timeline.Render(env(size.width, size.height, testNow))
		requireFits(t, lines, size.width, size.height)
		require.Contains(t, renderText(lines), "event-09999", "tail must survive resizes at %dx%d", size.width, size.height)
		require.LessOrEqual(t, timeline.CacheStats().Rendered, timelineCacheLimit(size.height))
	}

	// Narrow and short sweeps remain panic and width safe.
	for width := 1; width <= 40; width++ {
		requireFits(t, timeline.Render(env(width, 8, testNow)), width, 8)
	}
	for height := 1; height <= 8; height++ {
		requireFits(t, timeline.Render(env(40, height, testNow)), 40, height)
	}
}

func TestTimelineEmptyRenderIsStable(t *testing.T) {
	timeline := agentsview.NewTimeline()
	for _, size := range []struct{ width, height int }{{60, 10}, {1, 1}, {24, 3}, {100, 30}} {
		lines := timeline.Render(env(size.width, size.height, testNow))
		requireFits(t, lines, size.width, size.height)
		if size.width >= 40 && size.height >= 4 {
			require.Contains(t, renderText(lines), "No activity yet")
		}
		require.Equal(t, "all", timeline.Filter())
		require.Equal(t, lines, timeline.Render(env(size.width, size.height, testNow)))
	}

	// Entries arriving after an empty frame still follow the tail.
	timeline.SetEntries(shortEntries(100))
	lines := timeline.Render(env(80, 12, testNow))
	require.Contains(t, renderText(lines), "event-00099")
}

func TestOverviewRenderIsVirtualized(t *testing.T) {
	views := virtualViews(4_000)
	unread := map[string]int{"lead": 3, "agent-00002": 4}
	overview := agentsview.NewOverview()
	overview.Set(views, unread, "")
	environment := env(100, 30, testNow)

	lines := overview.Render(environment)
	requireFits(t, lines, 100, 30)
	text := renderText(lines)
	require.Contains(t, text, "4000 agents")
	require.Contains(t, text, "Coordinates the team")
	require.NotContains(t, text, "agent-02000", "rows outside the window must not render")

	stats := overview.CacheStats()
	require.Equal(t, 4_000, stats.Entries)
	require.Positive(t, stats.Rendered)
	require.LessOrEqual(t, stats.Rendered, 2*(30-1-5)+64)
	require.Less(t, stats.Rendered, 100)
	require.Equal(t, lines, overview.Render(environment), "warm frame must be identical")
	require.Equal(t, stats, overview.CacheStats())

	// Selection can travel the whole roster with a bounded cache.
	_, _, _ = overview.Handle(key("end"))
	tailLines := overview.Render(environment)
	require.Contains(t, renderText(tailLines), "agent-03999")
	require.True(t, selectedRow(tailLines, "agent-03999"), "tail selection must carry the row marker")
	require.LessOrEqual(t, overview.CacheStats().Rendered, 2*(30-1-5)+64)

	_, _, _ = overview.Handle(key("home"))
	require.True(t, selectedRow(overview.Render(environment), "lead"))
}

func TestOverviewVirtualizedSelectionStaysVisible(t *testing.T) {
	views := virtualViews(4_000)
	overview := agentsview.NewOverview()
	overview.Set(views, nil, "")
	_, _, _ = overview.Handle(key("end"))

	for _, size := range []struct{ width, height int }{
		{100, 30}, {100, 12}, {100, 6}, {60, 20}, {40, 16}, {100, 30},
	} {
		lines := overview.Render(env(size.width, size.height, testNow))
		requireFits(t, lines, size.width, size.height)
		require.Contains(t, renderText(lines), "agent-03999",
			"selected row must stay visible at %dx%d", size.width, size.height)
		require.LessOrEqual(t, overview.CacheStats().Rendered, 2*size.height+64)
	}

	// Paging through a large roster keeps working.
	overview.Render(env(100, 20, testNow)) // sizes the page to this height
	_, _, _ = overview.Handle(key("home"))
	_, _, _ = overview.Handle(key("pgdown"))
	require.True(t, selectedRow(overview.Render(env(100, 20, testNow)), "agent-00014"))
}

func TestOverviewNarrowVirtualization(t *testing.T) {
	views := virtualViews(4_000)
	overview := agentsview.NewOverview()
	overview.Set(views, nil, "agent-03999")
	environment := env(36, 18, testNow)

	lines := overview.Render(environment)
	requireFits(t, lines, 36, 18)
	text := renderText(lines)
	require.Contains(t, text, "agent-03999")
	require.LessOrEqual(t, overview.CacheStats().Rendered, 2*18+64)
	// Narrow rows are two lines tall; the window still only holds visible rows.
	require.Less(t, overview.CacheStats().Rendered, 40)

	// Very narrow widths still render the selected row and fit every cell.
	for width := 1; width <= 43; width++ {
		requireFits(t, overview.Render(env(width, 12, testNow)), width, 12)
	}
}

func TestOverviewRowCacheRefreshesOnSet(t *testing.T) {
	views := virtualViews(500)
	overview := agentsview.NewOverview()
	overview.Set(views, map[string]int{"agent-00001": 2}, "agent-00001")
	text := renderText(overview.Render(env(100, 20, testNow)))
	require.Contains(t, text, "2 new")
	require.Contains(t, text, "2 unread")

	// A new snapshot without unread must not reuse the old row rendering.
	overview.Set(views, nil, "agent-00001")
	text = renderText(overview.Render(env(100, 20, testNow)))
	require.NotContains(t, text, "2 new")
	require.NotContains(t, text, "2 unread")
	require.Contains(t, text, "agent-00001")
}

func TestOverviewCacheBoundedWhileScrolling(t *testing.T) {
	views := virtualViews(4_000)
	overview := agentsview.NewOverview()
	overview.Set(views, nil, "")
	environment := env(80, 16, testNow)
	_, _, _ = overview.Handle(key("home"))

	for i := 0; i < 300; i++ {
		_, _, _ = overview.Handle(key("down"))
		lines := overview.Render(environment)
		requireFits(t, lines, 80, 16)
		if i%25 == 0 {
			require.LessOrEqual(t, overview.CacheStats().Rendered, 2*16+64, "step %d", i)
		}
	}
	require.True(t, selectedRow(overview.Render(environment), "agent-00300"))
}

func TestOverviewEmptyRenderStable(t *testing.T) {
	overview := agentsview.NewOverview()
	for _, size := range []struct{ width, height int }{{60, 10}, {1, 1}, {30, 2}, {100, 30}} {
		lines := overview.Render(env(size.width, size.height, testNow))
		requireFits(t, lines, size.width, size.height)
		if size.width >= 30 && size.height >= 4 {
			require.Contains(t, renderText(lines), "No subagents yet")
		}
		require.Equal(t, lines, overview.Render(env(size.width, size.height, testNow)))
	}
	require.Equal(t, 0, overview.CacheStats().Entries)
}
