package bench_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/tui/agentsview"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
)

func benchAgentViews(n int) []client.AgentView {
	statuses := [...]string{"running", "queued", "idle", "stopped", "failed", "blocked"}
	views := make([]client.AgentView, 0, n)
	views = append(views, client.AgentView{
		ID: "lead", Name: "lead", Depth: 0, Status: "running",
		Description: "Coordinates the team and reviews results", StartedAt: benchNow.Add(-time.Hour),
		ContextTokens: 64_000, Turns: 42, ToolCalls: 120,
	})
	for i := 1; i < n; i++ {
		parent, depth := "lead", int32(1)
		if i > 5 && i%5 == 0 {
			parent, depth = fmt.Sprintf("lead/agent-%d", i-1), 2
		}
		status := statuses[i%len(statuses)]
		view := client.AgentView{
			ID: fmt.Sprintf("id-%02d", i), Name: fmt.Sprintf("lead/agent-%d", i),
			Parent: parent, Depth: depth, Status: status,
			Description:   fmt.Sprintf("Benchmark delegation number %d: inspect package %d and report findings", i, i%17),
			CurrentTool:   fmt.Sprintf("bash %d", i),
			StartedAt:     benchNow.Add(-time.Duration(i) * time.Minute),
			ContextTokens: int64(i * 1_000), Turns: int64(i), ToolCalls: int64(i * 3),
		}
		if status == "failed" {
			view.LastError = "command exited with status 1"
		}
		views = append(views, view)
	}
	return views
}

func benchOverviewEnv() overlay.Env {
	return overlay.Env{Width: benchWidth, Height: benchHeight, Theme: benchTheme(), Now: benchNow}
}

// BenchmarkAgentsOverview50SetRender rebuilds the 50-agent roster and renders
// one frame of the overview dialog.
func BenchmarkAgentsOverview50SetRender(b *testing.B) {
	views := benchAgentViews(50)
	unread := map[string]int{}
	for i := range views {
		if i%4 == 0 {
			unread[views[i].Name] = i%5 + 1
		}
	}
	overview := agentsview.NewOverview()
	env := benchOverviewEnv()
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		overview.Set(views, unread, views[(i%49)+1].Name)
		benchSinkLines = overview.Render(env)
		i++
	}
}

// BenchmarkAgentsOverview50Render isolates the render pass; Set is run once.
func BenchmarkAgentsOverview50Render(b *testing.B) {
	views := benchAgentViews(50)
	unread := map[string]int{"lead/agent-1": 2, "lead/agent-7": 1}
	overview := agentsview.NewOverview()
	overview.Set(views, unread, "lead/agent-1")
	env := benchOverviewEnv()
	overview.Render(env)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		benchSinkLines = overview.Render(env)
	}
}

func benchTimelineEntries(n int) []agentsview.Entry {
	kinds := [...]string{
		agentsview.KindDelegation, agentsview.KindMessage, agentsview.KindTool,
		agentsview.KindResult, agentsview.KindError,
	}
	statuses := [...]string{"ok", "running", "failed", "blocked", ""}
	entries := make([]agentsview.Entry, n)
	for i := range entries {
		entries[i] = agentsview.Entry{
			// Reverse chronological input forces SetEntries to sort.
			At:     benchNow.Add(-time.Duration(i) * time.Second),
			Kind:   kinds[i%len(kinds)],
			Agent:  fmt.Sprintf("lead/agent-%d", i%50),
			Text:   fmt.Sprintf("entry %d: agent finished inspecting package %d and reported its findings", i, i%17),
			Status: statuses[i%len(statuses)],
			Unread: i%7 == 0,
		}
	}
	return entries
}

func benchTimelineEnv() overlay.Env {
	return overlay.Env{Width: benchWidth, Height: benchHeight, Theme: benchTheme(), Now: benchNow}
}

// BenchmarkTimeline10kSetEntries measures copying and stable-sorting 10k
// events, which SetEntries does on every team update.
func BenchmarkTimeline10kSetEntries(b *testing.B) {
	entries := benchTimelineEntries(10_000)
	timeline := agentsview.NewTimeline()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		timeline.SetEntries(entries)
		benchSinkString = timeline.Filter()
	}
}

// BenchmarkTimeline10kRender measures one frame with 10k entries. Render builds
// the complete line list before slicing the visible window.
func BenchmarkTimeline10kRender(b *testing.B) {
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(benchTimelineEntries(10_000))
	env := benchTimelineEnv()
	timeline.Render(env)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		benchSinkLines = timeline.Render(env)
	}
}
