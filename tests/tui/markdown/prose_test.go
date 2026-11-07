package markdown_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func proseContext(t *testing.T, r *markdown.Renderer, now time.Time) transcript.Context {
	t.Helper()
	th := theme.New(true)
	return transcript.Context{Width: 60, Theme: th, Markdown: r, Now: now}
}

func TestProseStreamsThenCommitsWithFullRender(t *testing.T) {
	r := newRenderer()
	text := fixture()
	prose := &transcript.Prose{Text: text, Streaming: true}
	ctx := proseContext(t, r, time.Unix(100, 0))

	streamed := prose.Render(ctx)
	if len(streamed) == 0 {
		t.Fatal("streaming render produced no lines")
	}

	prose.Streaming = false
	ctx.Now = ctx.Now.Add(time.Second)
	committed := prose.Render(ctx)
	want := r.Render(text, ctx.Width)
	if !reflect.DeepEqual(committed, want) {
		t.Fatalf("commit did not run the full renderer")
	}
}

func TestProseThrottleAndNoDeltaReuse(t *testing.T) {
	r := newRenderer()
	prose := &transcript.Prose{Text: fixture(), Streaming: true}
	ctx := proseContext(t, r, time.Unix(100, 0))

	first := prose.Render(ctx)
	// Same text and width: return the previous render without touching Markdown.
	again := prose.Render(ctx)
	if !reflect.DeepEqual(first, again) {
		t.Fatal("unchanged prose re-rendered differently")
	}

	prose.Append("\nappended delta")
	before := strings.Join(prose.Render(ctx), "\n")
	if strings.Contains(before, "appended delta") {
		t.Fatal("throttle did not hold inside the window")
	}
	ctx.Now = ctx.Now.Add(60 * time.Millisecond)
	after := strings.Join(prose.Render(ctx), "\n")
	if !strings.Contains(after, "appended delta") {
		t.Fatal("append did not appear after the throttle window")
	}
}

func TestProseSmallStreamingMatchesCommitted(t *testing.T) {
	r := newRenderer()
	text := "A **small** message with `code`."
	prose := &transcript.Prose{Text: text, Streaming: true}
	ctx := proseContext(t, r, time.Unix(100, 0))
	streamed := prose.Render(ctx)
	prose.Streaming = false
	committed := prose.Render(ctx)
	if !reflect.DeepEqual(streamed, committed) {
		t.Fatalf("small streaming render differs from committed render")
	}
}

func TestProseRerendersWhenRendererChanges(t *testing.T) {
	text := fixture()
	prose := &transcript.Prose{Text: text, Streaming: true}
	dark := markdown.New(theme.New(true))
	light := markdown.New(theme.New(false))
	ctx := proseContext(t, dark, time.Unix(100, 0))

	darkLines := prose.Render(ctx)
	ctx.Markdown = light
	ctx.Theme = theme.New(false)
	ctx.Now = ctx.Now.Add(time.Second)
	got := prose.Render(ctx)
	want := light.RenderStreaming(text, ctx.Width)
	if !reflect.DeepEqual(got, want) {
		t.Fatal("prose kept lines from the previous markdown renderer")
	}
	if reflect.DeepEqual(got, darkLines) {
		t.Fatal("theme change produced the old render")
	}
}
