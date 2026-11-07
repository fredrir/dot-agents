package agentsview_test

import (
	"fmt"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/tui/agentsview"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// Benchmarks cover the virtualized render paths: a warm frame should only
// touch the visible window, while cold frames additionally count every entry.
// Run with:
//
//	go test -run '^$' -bench . -benchmem ./tests/tui/agentsview
const (
	benchWidth  = 100
	benchHeight = 30
)

var benchNow = time.Date(2026, 2, 3, 14, 5, 6, 0, time.UTC)

var (
	benchTheme = theme.New(true)
	benchLines []string
	benchTime  string
)

func benchEnvAt(width, height int) overlay.Env {
	return overlay.Env{Width: width, Height: height, Theme: benchTheme, Now: benchNow}
}

func benchEntries(n int) []agentsview.Entry {
	kinds := [...]string{
		agentsview.KindDelegation, agentsview.KindMessage, agentsview.KindTool,
		agentsview.KindResult, agentsview.KindError,
	}
	statuses := [...]string{"ok", "running", "failed", "blocked", ""}
	entries := make([]agentsview.Entry, n)
	for i := range entries {
		entries[i] = agentsview.Entry{
			At:     benchNow.Add(-time.Duration(n-i) * time.Second),
			Kind:   kinds[i%len(kinds)],
			Agent:  fmt.Sprintf("lead/agent-%d", i%50),
			Text:   fmt.Sprintf("entry %d: agent finished inspecting package %d and reported its findings to the reviewer", i, i%17),
			Status: statuses[i%len(statuses)],
			Unread: i%7 == 0,
		}
	}
	return entries
}

func benchViews(n int) []client.AgentView {
	statuses := [...]string{"running", "queued", "idle", "stopped", "failed", "blocked"}
	views := make([]client.AgentView, 0, n)
	views = append(views, client.AgentView{
		ID: "lead", Name: "lead", Depth: 0, Status: "running",
		Description: "Coordinates the team and reviews results",
		StartedAt:   benchNow.Add(-time.Hour), ContextTokens: 64_000, Turns: 42, ToolCalls: 120,
	})
	for i := 1; i < n; i++ {
		view := client.AgentView{
			ID: fmt.Sprintf("id-%04d", i), Name: fmt.Sprintf("agent-%04d", i),
			Parent: "lead", Depth: 1, Status: statuses[i%len(statuses)],
			Description:   fmt.Sprintf("Benchmark delegation number %d: inspect package %d", i, i%17),
			CurrentTool:   fmt.Sprintf("bash %d", i),
			StartedAt:     benchNow.Add(-time.Duration(i) * time.Minute),
			ContextTokens: int64(i * 1_000), Turns: int64(i), ToolCalls: int64(i * 3),
		}
		if view.Status == "failed" {
			view.LastError = "command exited with status 1"
		}
		views = append(views, view)
	}
	return views
}

func benchUnread(views []client.AgentView) map[string]int {
	unread := make(map[string]int, len(views)/4)
	for i, view := range views {
		if i%4 == 0 {
			unread[view.Name] = i%5 + 1
		}
	}
	return unread
}

func BenchmarkTimelineRender(b *testing.B) {
	environment := benchEnvAt(benchWidth, benchHeight)
	for _, size := range []int{10_000, 100_000} {
		entries := benchEntries(size)

		b.Run(fmt.Sprintf("%d/warm", size), func(b *testing.B) {
			timeline := agentsview.NewTimeline()
			timeline.SetEntries(entries)
			timeline.Render(environment)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				benchLines = timeline.Render(environment)
			}
		})

		b.Run(fmt.Sprintf("%d/cold", size), func(b *testing.B) {
			b.ReportAllocs()
			b.StopTimer()
			for range b.N {
				timeline := agentsview.NewTimeline()
				timeline.SetEntries(entries)
				b.StartTimer()
				benchLines = timeline.Render(environment)
				b.StopTimer()
			}
		})

		b.Run(fmt.Sprintf("%d/double", size), func(b *testing.B) {
			timeline := agentsview.NewTimeline()
			timeline.SetEntries(entries)
			timeline.Render(environment)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				timeline.Render(environment)
				benchLines = timeline.Render(environment)
			}
		})

		b.Run(fmt.Sprintf("%d/scroll", size), func(b *testing.B) {
			timeline := agentsview.NewTimeline()
			timeline.SetEntries(entries)
			timeline.Render(environment)
			_, _, _ = timeline.Handle(tea.KeyPressMsg{Code: tea.KeyHome})
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				if i%256 == 0 {
					_, _, _ = timeline.Handle(tea.KeyPressMsg{Code: tea.KeyHome})
				}
				_, _, _ = timeline.Handle(tea.KeyPressMsg{Code: tea.KeyDown})
				benchLines = timeline.Render(environment)
			}
		})
	}
}

func BenchmarkOverviewRender(b *testing.B) {
	environment := benchEnvAt(benchWidth, benchHeight)
	for _, size := range []int{500, 4_000} {
		views := benchViews(size)
		unread := benchUnread(views)

		b.Run(fmt.Sprintf("%d/warm", size), func(b *testing.B) {
			overview := agentsview.NewOverview()
			overview.Set(views, unread, "")
			overview.Render(environment)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				benchLines = overview.Render(environment)
			}
		})

		b.Run(fmt.Sprintf("%d/cold", size), func(b *testing.B) {
			b.ReportAllocs()
			b.StopTimer()
			for range b.N {
				overview := agentsview.NewOverview()
				overview.Set(views, unread, "")
				b.StartTimer()
				benchLines = overview.Render(environment)
				b.StopTimer()
			}
		})

		b.Run(fmt.Sprintf("%d/resize", size), func(b *testing.B) {
			overview := agentsview.NewOverview()
			overview.Set(views, unread, "")
			sizes := [...]overlay.Env{benchEnvAt(100, 30), benchEnvAt(60, 20), benchEnvAt(40, 16)}
			overview.Render(sizes[0])
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				benchLines = overview.Render(sizes[i%len(sizes)])
			}
		})

		b.Run(fmt.Sprintf("%d/animate", size), func(b *testing.B) {
			overview := agentsview.NewOverview()
			overview.Set(views, unread, "")
			frames := [...]overlay.Env{benchEnvAt(100, 30), {Width: 100, Height: 30, Theme: benchTheme, Now: benchNow, Frame: 1}}
			overview.Render(frames[0])
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				benchLines = overview.Render(frames[i%len(frames)])
			}
		})

		b.Run(fmt.Sprintf("%d/double", size), func(b *testing.B) {
			overview := agentsview.NewOverview()
			overview.Set(views, unread, "")
			overview.Render(environment)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				overview.Render(environment)
				benchLines = overview.Render(environment)
			}
		})

		b.Run(fmt.Sprintf("%d/selection", size), func(b *testing.B) {
			overview := agentsview.NewOverview()
			overview.Set(views, unread, "")
			overview.Render(environment)
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				code := tea.KeyEnd
				if i%2 == 0 {
					code = tea.KeyHome
				}
				_, _, _ = overview.Handle(tea.KeyPressMsg{Code: code})
				benchLines = overview.Render(environment)
			}
		})
	}
}

func BenchmarkOverviewSetRender(b *testing.B) {
	environment := benchEnvAt(benchWidth, benchHeight)
	for _, size := range []int{500, 4_000} {
		views := benchViews(size)
		unread := benchUnread(views)
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			overview := agentsview.NewOverview()
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				overview.Set(views, unread, views[i%(len(views)-1)+1].Name)
				benchLines = overview.Render(environment)
			}
		})
	}
}

func BenchmarkTimelineFilterRender(b *testing.B) {
	entries := benchEntries(10_000)
	environment := benchEnvAt(benchWidth, benchHeight)
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(entries)
	timeline.SetAgents([]string{"lead/agent-1"})
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if i%2 == 0 {
			timeline.SetFilter("lead/agent-1")
		} else {
			timeline.SetFilter("all")
		}
		benchTime = timeline.Filter()
		benchLines = timeline.Render(environment)
	}
}
