package bench_test

import (
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/agentsview"
	"github.com/fredrir/dot-agents/internal/tui/diff"
	"github.com/fredrir/dot-agents/internal/tui/export"
	"github.com/fredrir/dot-agents/internal/tui/find"
	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/output"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

// TestBenchSmoke runs one pass of every expensive benchmark path. It is a
// panic/width-contract canary, not a performance assertion, and stays well
// under the default test timeout.
func TestBenchSmoke(t *testing.T) {
	t.Run("transcript", func(t *testing.T) {
		th := benchTheme()
		ctx := benchTranscriptContext(th, benchWidth)
		scr := benchCanvas(benchWidth, benchHeight)
		users := benchUserBlocks(2000)
		v := transcript.NewViewport()
		benchDraw(v, scr, users, ctx, benchWidth, benchHeight)
		if v.CacheSize() == 0 {
			t.Fatal("user viewport cached nothing")
		}

		mixed := benchMixedBlocks(500)
		mv := transcript.NewViewport()
		benchDraw(mv, scr, mixed, ctx, benchWidth, benchHeight)
		mv.Page(-2)
		benchDraw(mv, scr, mixed, ctx, benchWidth, benchHeight)

		open := true
		tool := &transcript.Tool{Name: "bash", Label: "seq", Output: benchLargeToolOutput(10_000), Open: &open}
		tv := transcript.NewViewport()
		benchDraw(tv, scr, []transcript.Block{tool}, ctx, benchWidth, benchHeight)

		for _, size := range []struct{ width, height int }{{80, 24}, {120, 40}, {140, 52}} {
			ctx.Width = size.width
			benchDraw(mv, scr, mixed, ctx, size.width, size.height)
		}

		sv := transcript.NewViewport()
		benchDraw(sv, scr, users, ctx, benchWidth, benchHeight)
		target := users[1995]
		sv.ClearSelection()
		sv.Select(target)
		if !sv.Reveal(target) {
			t.Fatal("reveal failed for a present block")
		}
		benchDraw(sv, scr, users, ctx, benchWidth, benchHeight)

		needles := benchUserBlocks(200)
		for i := 0; i < len(needles); i += 5 {
			needles[i].(*transcript.User).Text += " needle"
		}
		query, err := find.Compile("needle", false, false)
		if err != nil {
			t.Fatal(err)
		}
		ctx.Highlight = func(_ transcript.Block, _ int, text string) string {
			return find.Highlight(text, query.Match(text), th.Selected)
		}
		hv := transcript.NewViewport()
		benchDraw(hv, scr, needles, ctx, benchWidth, benchHeight)

		running := &transcript.Tool{Name: "bash", Running: true, Started: benchNow}
		rv := transcript.NewViewport()
		single := []transcript.Block{running}
		for i := 0; i < 5; i++ {
			ctx.Frame = i
			running.Output = benchLargeToolOutput(20 + i)
			benchDraw(rv, scr, single, ctx, benchWidth, benchHeight)
		}
	})

	t.Run("markdown", func(t *testing.T) {
		th := benchTheme()
		renderer := markdown.New(th)
		for _, size := range []int{1 << 10, 10 << 10, 100 << 10} {
			doc := benchMarkdownDocument(size)
			if lines := renderer.Render(doc, 100); len(lines) == 0 {
				t.Fatalf("no markdown output for %d bytes", size)
			}
		}
		prose := &transcript.Prose{Streaming: true}
		ctx := transcript.Context{Width: 100, Theme: th, Markdown: renderer, Now: benchNow}
		for i := 0; i < 3; i++ {
			prose.Text = benchMarkdownDocument(8 << 10)
			prose.Append(strings.Repeat("x", 512))
			ctx.Now = benchNow.Add(time.Duration(i+1) * time.Second)
			if lines := prose.Render(ctx); len(lines) == 0 {
				t.Fatal("no streaming markdown output")
			}
		}
	})

	t.Run("find", func(t *testing.T) {
		lines := benchFindLines(10_000)
		state := find.State{Query: find.Query{Text: "needle"}}
		state.Search(lines)
		if len(state.Matches) == 0 {
			t.Fatal("expected find matches")
		}
		style := benchTheme().Selected
		for i, line := range lines {
			if spans := state.Spans(i); len(spans) > 0 {
				_ = find.Highlight(line, spans, style)
			}
		}
		for range 10 {
			state.Next(1)
		}
		if _, ok := state.CurrentMatch(); !ok {
			t.Fatal("expected a current find match")
		}
	})

	t.Run("output", func(t *testing.T) {
		for _, n := range []int{10_000, 100_000} {
			m := output.New("bash", benchOutputLines(n))
			if len(m.Render(benchOutputEnv())) != benchHeight {
				t.Fatalf("%d-line viewer did not fill the frame", n)
			}
		}
		m := output.New("bash", benchOutputLines(10_000))
		env := benchOutputEnv()
		m.Render(env)
		m.Handle(tea.KeyPressMsg{Code: tea.KeyPgDown})
		m.Render(env)
		m.Handle(tea.KeyPressMsg{Code: '/', Text: "/"})
		for _, r := range "needle" {
			m.Handle(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
		if len(m.Render(env)) != benchHeight {
			t.Fatal("searching viewer did not fill the frame")
		}
	})

	t.Run("agentsview", func(t *testing.T) {
		overview := agentsview.NewOverview()
		overview.Set(benchAgentViews(50), map[string]int{"lead/agent-1": 2}, "lead/agent-1")
		if lines := overview.Render(benchOverviewEnv()); len(lines) == 0 {
			t.Fatal("overview rendered nothing")
		}
		timeline := agentsview.NewTimeline()
		timeline.SetEntries(benchTimelineEntries(10_000))
		if lines := timeline.Render(benchTimelineEnv()); len(lines) == 0 {
			t.Fatal("timeline rendered nothing")
		}
	})

	t.Run("diff", func(t *testing.T) {
		text := benchDiffText(5_000)
		file := diff.ParseWithPath(text, "internal/big.go")
		if len(file.Lines) == 0 {
			t.Fatal("diff parsed no lines")
		}
		options := benchDiffOptions()
		if lines := diff.Render(benchTheme(), file, benchWidth, options); len(lines) == 0 {
			t.Fatal("diff rendered nothing")
		}
		options.Preview = 20
		if lines := diff.Render(benchTheme(), file, benchWidth, options); len(lines) > 25 {
			t.Fatalf("preview rendered %d lines", len(lines))
		}
	})

	t.Run("export", func(t *testing.T) {
		th := benchTheme()
		blocks := benchExportBlocks(1000)
		ctx := benchTranscriptContext(th, 100)
		options := export.Options{
			Title: "smoke", Width: 100, IncludeThinking: true, IncludeTools: true,
			Theme: th, Cwd: "/tmp/project", Now: benchNow,
		}
		for _, format := range []export.Format{export.Markdown, export.HTML, export.Text} {
			options.Format = format
			if err := export.Write(io.Discard, blocks, ctx, options); err != nil {
				t.Fatal(err)
			}
		}
	})

}
