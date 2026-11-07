package markdown_test

import (
	"reflect"
	"strings"
	"testing"

	xansi "github.com/charmbracelet/x/ansi"
)

func TestStreamingCommonMarkdown(t *testing.T) {
	r := newRenderer()
	lines := r.RenderStreaming(fixture(), 60)
	if len(lines) == 0 {
		t.Fatal("no streaming lines")
	}
	text := stripped(lines)

	for _, want := range []string{
		"Streaming heading",
		"bold text",
		"italic text",
		"inline code",
		"link",
		"first bullet",
		"second bullet with code",
		"○ pending task",
		"✓ finished task",
		"1. first ordered",
		"│ quoted text",
		"println",
		"alpha",
		"Filler sentence",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("streaming output missing %q:\n%s", want, text)
		}
	}

	for _, raw := range []string{"**", "```", "](", "|---", "[ ]", "[x]", "*italic text*", "`inline code`"} {
		if strings.Contains(text, raw) {
			t.Errorf("streaming output contains raw Markdown %q:\n%s", raw, text)
		}
	}

	for _, line := range lines {
		if strings.Contains(line, "println") && !strings.Contains(line, "    println") {
			t.Errorf("code indentation lost: %q", xansi.Strip(line))
		}
	}
}

func TestStreamingWideCharactersAndLongWordsStayWithinWidth(t *testing.T) {
	r := newRenderer()
	doc := fixture() + "\nA long URL https://example.test/" + strings.Repeat("segment/", 30) + " and 日本語のテキスト 😀🚀."
	for _, width := range []int{10, 12, 20, 37, 80, 120} {
		lines := r.RenderStreaming(doc, width)
		if len(lines) == 0 {
			t.Fatalf("width %d: no lines", width)
		}
		for i, line := range lines {
			if got := xansi.StringWidth(line); got > width {
				t.Errorf("width %d line %d is %d cells: %q", width, i, got, xansi.Strip(line))
			}
		}
	}
}

func TestStreamingPartialMarkersAreHidden(t *testing.T) {
	r := newRenderer()
	// Padding keeps this above the full-render threshold so the streaming fast
	// path is exercised; the trailing constructs are deliberately unfinished.
	doc := "## Heading\n\n**bold without close and `code without close and ~~strike\n\n" +
		strings.Repeat("padding sentence for the streaming threshold. ", 40)
	text := stripped(r.RenderStreaming(doc, 50))
	if strings.Contains(text, "**") || strings.Contains(text, "~~") {
		t.Fatalf("partial emphasis markers leaked:\n%s", text)
	}
	if strings.Contains(text, "`") {
		t.Fatalf("partial code marker leaked:\n%s", text)
	}
	if !strings.Contains(text, "bold without close") {
		t.Fatalf("partial content missing:\n%s", text)
	}
}

func TestStreamingUnclosedFenceStillRendersCode(t *testing.T) {
	r := newRenderer()
	doc := "Intro paragraph.\n\n```go\nfunc broken() {\n    return\n\n" +
		strings.Repeat("more code lines that are indented with spaces. ", 30)
	lines := r.RenderStreaming(doc, 60)
	text := stripped(lines)
	if strings.Contains(text, "```") {
		t.Fatalf("fence marker leaked:\n%s", text)
	}
	if !strings.Contains(text, "func broken()") {
		t.Fatalf("code content missing:\n%s", text)
	}
}

func TestStreamingSmallDocumentsUseFullRenderer(t *testing.T) {
	r := newRenderer()
	text := "A **small** paragraph with `code`."
	streamed := r.RenderStreaming(text, 60)
	committed := r.Render(text, 60)
	if !reflect.DeepEqual(streamed, committed) {
		t.Fatalf("small streaming render should match full render:\nstreamed: %#v\ncommitted: %#v", streamed, committed)
	}
}

func TestStreamingFastPathDoesNotPolluteCommittedCache(t *testing.T) {
	r := newRenderer()
	text := strings.Repeat("small delta ", 20) // below threshold
	r.RenderStreaming(text, 60)
	r.RenderStreaming(text+"more ", 60)
	if stats := r.CacheStats(); stats.Entries != 0 || stats.Misses != 0 {
		t.Fatalf("streaming small renders used the committed cache: %+v", stats)
	}
}

func TestStreamingDoesNotMutateBetweenCalls(t *testing.T) {
	r := newRenderer()
	doc := fixture()
	first := r.RenderStreaming(doc, 60)
	want := append([]string(nil), first...)
	first[0] = "caller mutation"
	second := r.RenderStreaming(doc, 60)
	if !reflect.DeepEqual(second, want) {
		t.Fatal("streaming output is shared between calls")
	}
}

func TestStreamingTableSeparatorIsNotShown(t *testing.T) {
	r := newRenderer()
	doc := "| A | B |\n|---|---|\n| one | two |\n\n" +
		strings.Repeat("padding sentence for the streaming threshold. ", 30)
	text := stripped(r.RenderStreaming(doc, 50))
	if strings.Contains(text, "|---") {
		t.Fatalf("table separator leaked:\n%s", text)
	}
	if !strings.Contains(text, "one") || !strings.Contains(text, "two") {
		t.Fatalf("table cells missing:\n%s", text)
	}
}

func TestRenderStreamingWidthMinimum(t *testing.T) {
	r := newRenderer()
	lines := r.RenderStreaming("# hi\n\nsome text", 1)
	if len(lines) == 0 {
		t.Fatal("no lines at narrow width")
	}
	for _, line := range lines {
		if width := xansi.StringWidth(line); width > 10 {
			t.Fatalf("minimum width was not applied: %d cells for %q", width, xansi.Strip(line))
		}
	}
}

func TestStreamingNestedListAndBoldItalic(t *testing.T) {
	r := newRenderer()
	doc := "- top item\n  - nested item\n    continuation of the nested item that is long enough to wrap\n\n" +
		"A ***bold italic phrase*** and a ~~struck phrase~~ live here.\n\n" +
		strings.Repeat("padding sentence for the streaming threshold. ", 30)
	lines := r.RenderStreaming(doc, 50)
	text := stripped(lines)
	if !strings.Contains(text, "  • nested item") {
		t.Fatalf("nested list indentation missing:\n%s", text)
	}
	if !strings.Contains(text, "    continuation of the nested") {
		t.Fatalf("nested list continuation missing:\n%s", text)
	}
	for _, marker := range []string{"***", "~~"} {
		if strings.Contains(text, marker) {
			t.Fatalf("raw marker %q leaked:\n%s", marker, text)
		}
	}
	if !strings.Contains(text, "bold italic phrase") || !strings.Contains(text, "struck phrase") {
		t.Fatalf("styled inline content missing:\n%s", text)
	}
}

func TestStreamingTruncationClosesANSI(t *testing.T) {
	r := newRenderer()
	doc := strings.Repeat("> ", 20) + "deep quote\n\n" +
		strings.Repeat("padding sentence for the streaming threshold. ", 30)
	for _, line := range r.RenderStreaming(doc, 10) {
		if strings.IndexByte(line, 0x1b) < 0 {
			continue
		}
		if !strings.HasSuffix(line, "\x1b[m") && !strings.HasSuffix(line, "\x1b[0m") {
			t.Fatalf("styled line left ANSI open: %q", line)
		}
		if width := xansi.StringWidth(line); width > 10 {
			t.Fatalf("line is %d cells: %q", width, xansi.Strip(line))
		}
	}
}
