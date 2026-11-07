package markdown_test

import (
	"reflect"
	"strings"
	"sync"
	"testing"

	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func fixture() string {
	var b strings.Builder
	b.WriteString("# Streaming heading\n\n")
	b.WriteString("A paragraph with **bold text**, *italic text*, `inline code`, and a [link](https://example.test/path). ")
	b.WriteString("It has enough words to wrap across several terminal lines.\n\n")
	b.WriteString("- first bullet\n- second bullet with `code`\n- [ ] pending task\n- [x] finished task\n\n")
	b.WriteString("1. first ordered\n2. second ordered\n\n")
	b.WriteString("> quoted text that should be muted\n\n")
	b.WriteString("```go\nfunc main() {\n\tprintln(\"hi\")\n}\n```\n\n")
	b.WriteString("| Column A | Column B |\n|---|---|\n| alpha | beta |\n\n")
	b.WriteString("---\n\n")
	b.WriteString(strings.Repeat("Filler sentence with enough words to exceed the streaming threshold and wrap across lines. ", 20))
	return b.String()
}

func stripped(lines []string) string {
	return xansi.Strip(strings.Join(lines, "\n"))
}

func newRenderer() *markdown.Renderer { return markdown.New(theme.New(true)) }

func TestRenderEmpty(t *testing.T) {
	r := newRenderer()
	if lines := r.Render("   \n\t", 80); lines != nil {
		t.Fatalf("Render(empty) = %#v, want nil", lines)
	}
	if lines := r.RenderStreaming("   \n\t", 80); lines != nil {
		t.Fatalf("RenderStreaming(empty) = %#v, want nil", lines)
	}
}

func TestRenderCachesCommittedDocuments(t *testing.T) {
	r := newRenderer()
	text := "## Cached\n\nA paragraph with **bold** words."

	first := r.Render(text, 80)
	stats := r.CacheStats()
	if stats.Misses != 1 || stats.Hits != 0 || stats.Entries != 1 {
		t.Fatalf("after first render: %+v", stats)
	}

	second := r.Render(text, 80)
	stats = r.CacheStats()
	if stats.Hits != 1 || stats.Misses != 1 {
		t.Fatalf("cache hit not counted: %+v", stats)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("cached lines differ:\nfirst:  %#v\nsecond: %#v", first, second)
	}

	// Width is part of the key.
	wide := r.Render(text, 100)
	if reflect.DeepEqual(first, wide) {
		t.Fatal("different widths returned identical lines")
	}
	if stats := r.CacheStats(); stats.Entries != 2 {
		t.Fatalf("width did not create a second entry: %+v", stats)
	}
}

func TestCacheReturnedLinesDoNotMutateCache(t *testing.T) {
	r := newRenderer()
	text := "A paragraph that stays stable."
	first := r.Render(text, 40)
	if len(first) == 0 {
		t.Fatal("no lines")
	}
	want := append([]string(nil), first...)
	first[0] = "mutated by a caller"

	second := r.Render(text, 40)
	if !reflect.DeepEqual(second, want) {
		t.Fatalf("caller mutation leaked into cache: got %#v want %#v", second, want)
	}
}

func TestCacheEviction(t *testing.T) {
	r := newRenderer()
	r.SetCacheLimits(2, 1<<20)

	for _, text := range []string{"one", "two", "three"} {
		r.Render(text, 40)
	}
	stats := r.CacheStats()
	if stats.Entries != 2 || stats.Evictions == 0 {
		t.Fatalf("entries=%d evictions=%d, want 2 and >0", stats.Entries, stats.Evictions)
	}

	before := stats.Misses
	r.Render("one", 40) // was evicted (LRU)
	after := r.CacheStats()
	if after.Misses != before+1 {
		t.Fatalf("evicted document should miss: before=%d after=%+v", before, after)
	}
}

func TestCacheByteLimit(t *testing.T) {
	r := newRenderer()
	r.SetCacheLimits(64, 512)
	doc := strings.Repeat("word with some length ", 100)
	for i := 0; i < 8; i++ {
		r.Render(doc+string(rune('a'+i)), 80)
	}
	stats := r.CacheStats()
	if stats.Bytes > stats.ByteLimit {
		t.Fatalf("cache bytes %d exceed limit %d", stats.Bytes, stats.ByteLimit)
	}
}

func TestCacheStatsReset(t *testing.T) {
	r := newRenderer()
	r.Render("doc", 40)
	r.Render("doc", 40)
	r.ResetStats()
	stats := r.CacheStats()
	if stats.Hits != 0 || stats.Misses != 0 || stats.Evictions != 0 {
		t.Fatalf("stats not reset: %+v", stats)
	}
	if stats.Entries != 1 {
		t.Fatalf("ResetStats dropped cache entries: %+v", stats)
	}
}

func TestThemeChangeInvalidatesCache(t *testing.T) {
	text := "# Heading\n\nBody text with **weight**."
	dark := markdown.New(theme.New(true)).Render(text, 60)
	light := markdown.New(theme.New(false)).Render(text, 60)
	if reflect.DeepEqual(dark, light) {
		t.Fatal("dark and light themes rendered identical ANSI")
	}
	joined := strings.Join(dark, "\n") + strings.Join(light, "\n")
	if !strings.Contains(joined, "\x1b[") {
		t.Fatal("rendered lines contain no ANSI styling")
	}
}

func TestRenderConcurrent(t *testing.T) {
	r := newRenderer()
	docs := []string{
		"first **document** with a list\n\n- one\n- two\n",
		"second document\n\n> a quote\n\n```go\nfunc x() {}\n```\n",
		strings.Repeat("a longer paragraph with *emphasis* and `code`. ", 50),
	}
	want := make([][]string, len(docs))
	for i, doc := range docs {
		want[i] = r.Render(doc, 72)
	}

	const workers = 8
	errs := make(chan string, workers)
	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for iteration := 0; iteration < 50; iteration++ {
				index := (worker + iteration) % len(docs)
				got := r.Render(docs[index], 72)
				if !reflect.DeepEqual(got, want[index]) {
					errs <- "concurrent render returned different lines for document " + docs[index][:12]
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
