package markdown

import (
	"container/list"
	"hash/maphash"
	"strings"
	"sync"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/ansi"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const (
	cachedWidths = 4

	// DefaultCacheEntries and DefaultCacheBytes bound the committed document
	// cache. Rendered prose for the visible transcript is kept across frames,
	// resizes and theme changes (a theme change builds a new Renderer), so the
	// cache is deliberately small: old off-screen messages are re-rendered if
	// the user scrolls back rather than pinning the whole history.
	DefaultCacheEntries = 64
	DefaultCacheBytes   = 8 << 20

	// streamFullRenderLimit is the size below which a streaming block still
	// uses glamour. Small deltas are cheap to render completely, and full
	// rendering avoids a visible formatting jump when the message commits.
	streamFullRenderLimit = 1 << 10
)

// CacheStats reports document cache activity. It exists mainly for tests and
// benchmarks; the counters are monotonic until ResetStats.
type CacheStats struct {
	Hits      uint64
	Misses    uint64
	Evictions uint64
	Entries   int
	Bytes     int

	EntryLimit int
	ByteLimit  int
}

// cacheKey identifies one rendered document. The style identity is part of the
// key even though the cache is per Renderer: a future Renderer that swaps its
// style config in place must not serve stale lines.
type cacheKey struct {
	hash    uint64
	length  int
	width   int
	styleID uint64
}

type cacheEntry struct {
	key   cacheKey
	lines []string
	bytes int
}

// Renderer renders Markdown with the theme, caching one glamour renderer per
// width and the rendered lines of committed documents. A Renderer is safe for
// concurrent use, though the TUI normally calls it from one goroutine.
type Renderer struct {
	mu sync.Mutex

	style   ansi.StyleConfig
	inline  inlineStyles
	seed    maphash.Seed
	styleID uint64

	byWidth map[int]*glamour.TermRenderer
	order   []int

	cache      map[cacheKey]*list.Element
	lru        *list.List
	cacheBytes int

	entryLimit int
	byteLimit  int

	hits      uint64
	misses    uint64
	evictions uint64
}

func New(t *theme.Theme) *Renderer {
	seed := maphash.MakeSeed()
	r := &Renderer{
		style:      style(t),
		inline:     newInlineStyles(t),
		seed:       seed,
		styleID:    styleID(t, seed),
		byWidth:    map[int]*glamour.TermRenderer{},
		cache:      map[cacheKey]*list.Element{},
		lru:        list.New(),
		entryLimit: DefaultCacheEntries,
		byteLimit:  DefaultCacheBytes,
	}
	return r
}

// Render renders committed Markdown, returning lines that the caller owns and
// may modify. Identical text at the same width and style is served from the
// bounded LRU cache, so redrawing, resizing back and forth or toggling a theme
// does not invoke glamour again.
func (r *Renderer) Render(text string, width int) []string {
	text = normalize(text)
	if text == "" {
		return nil
	}
	width = max(width, 10)

	r.mu.Lock()
	defer r.mu.Unlock()

	key := cacheKey{
		hash:    maphash.String(r.seed, text),
		length:  len(text),
		width:   width,
		styleID: r.styleID,
	}
	if element, ok := r.cache[key]; ok {
		r.lru.MoveToFront(element)
		r.hits++
		return cloneLines(element.Value.(*cacheEntry).lines)
	}

	r.misses++
	lines := r.render(text, width)
	r.store(key, lines)
	// The cached copy is immutable; hand the caller its own slice header so a
	// block or viewport that edits lines cannot corrupt later renders.
	return cloneLines(lines)
}

// RenderStreaming renders a still-growing message. It avoids a full glamour
// parse for large documents and produces readable, width-safe lines for the
// common Markdown constructs. Once the message commits, callers use Render so
// the final output gets complete glamour formatting (tables, syntax
// highlighting, nested lists and exact spacing).
//
// Small documents still go through glamour: they are cheap, and keeping them
// fully formatted avoids a visible jump on commit.
func (r *Renderer) RenderStreaming(text string, width int) []string {
	text = normalize(text)
	if text == "" {
		return nil
	}
	width = max(width, 10)

	r.mu.Lock()
	defer r.mu.Unlock()
	if len(text) <= streamFullRenderLimit {
		// Do not fill the committed cache with every intermediate delta.
		return r.render(text, width)
	}
	return r.renderStreaming(text, width)
}

// ResetCache drops every cached document, for benchmarks and tests.
func (r *Renderer) ResetCache() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resetCache()
}

// SetCacheLimits changes the document cache bounds. Non-positive values
// restore the defaults. Existing entries are evicted immediately when the new
// limits are smaller.
func (r *Renderer) SetCacheLimits(entries, bytes int) {
	if entries <= 0 {
		entries = DefaultCacheEntries
	}
	if bytes <= 0 {
		bytes = DefaultCacheBytes
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entryLimit, r.byteLimit = entries, bytes
	r.trim()
}

// CacheStats reports hit/miss counters and current cache occupancy.
func (r *Renderer) CacheStats() CacheStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return CacheStats{
		Hits:       r.hits,
		Misses:     r.misses,
		Evictions:  r.evictions,
		Entries:    len(r.cache),
		Bytes:      r.cacheBytes,
		EntryLimit: r.entryLimit,
		ByteLimit:  r.byteLimit,
	}
}

// ResetStats zeroes hit/miss counters without dropping cached lines.
func (r *Renderer) ResetStats() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hits, r.misses, r.evictions = 0, 0, 0
}

func (r *Renderer) render(text string, width int) []string {
	renderer := r.renderer(width)
	if renderer == nil {
		return plain(text, width)
	}
	out, err := renderer.Render(text)
	if err != nil {
		return plain(text, width)
	}
	return trimBlank(strings.Split(strings.TrimRight(out, "\n"), "\n"))
}

func (r *Renderer) store(key cacheKey, lines []string) {
	if len(lines) == 0 || r.entryLimit <= 0 || r.byteLimit <= 0 {
		return
	}
	bytes := linesBytes(lines)
	// A single huge document is still served uncached: caching it would blow
	// the byte budget and immediately evict every useful entry.
	if bytes > r.byteLimit {
		return
	}
	if element, ok := r.cache[key]; ok {
		entry := element.Value.(*cacheEntry)
		r.cacheBytes += bytes - entry.bytes
		entry.lines, entry.bytes = lines, bytes
		r.lru.MoveToFront(element)
	} else {
		element = r.lru.PushFront(&cacheEntry{key: key, lines: lines, bytes: bytes})
		r.cache[key] = element
		r.cacheBytes += bytes
	}
	r.trim()
}

func (r *Renderer) trim() {
	for r.lru.Len() > r.entryLimit || r.cacheBytes > r.byteLimit {
		element := r.lru.Back()
		if element == nil {
			break
		}
		entry := element.Value.(*cacheEntry)
		r.lru.Remove(element)
		delete(r.cache, entry.key)
		r.cacheBytes -= entry.bytes
		if r.cacheBytes < 0 {
			r.cacheBytes = 0
		}
		r.evictions++
	}
}

func (r *Renderer) resetCache() {
	r.cache = map[cacheKey]*list.Element{}
	r.lru.Init()
	r.cacheBytes = 0
}

func (r *Renderer) renderer(width int) *glamour.TermRenderer {
	if renderer, ok := r.byWidth[width]; ok {
		return renderer
	}
	renderer, err := glamour.NewTermRenderer(glamour.WithStyles(r.style), glamour.WithWordWrap(width))
	if err != nil {
		return nil
	}
	if len(r.order) >= cachedWidths {
		delete(r.byWidth, r.order[0])
		r.order = r.order[1:]
	}
	r.byWidth[width] = renderer
	r.order = append(r.order, width)
	return renderer
}

func normalize(text string) string {
	text = strings.TrimSpace(text)
	if strings.IndexByte(text, '\t') >= 0 {
		text = strings.ReplaceAll(text, "\t", "    ")
	}
	return text
}

func cloneLines(lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	out := make([]string, len(lines))
	copy(out, lines)
	return out
}

func linesBytes(lines []string) int {
	// Rough accounting: string bytes plus the slice header and one word of
	// overhead per retained line. Exactness is not important, bounded memory is.
	total := len(lines) * 24
	for _, line := range lines {
		total += len(line)
	}
	return total
}

func styleID(t *theme.Theme, seed maphash.Seed) uint64 {
	var h maphash.Hash
	h.SetSeed(seed)
	p := t.Palette
	for _, value := range []string{
		p.Text, p.Muted, p.Faint, p.Rule, p.Surface, p.Selected,
		p.Accent, p.Agent, p.Success, p.Warning, p.Error, p.Code, p.Inline, p.Link,
	} {
		h.WriteString(value)
		h.WriteByte(0)
	}
	if t.Dark {
		h.WriteByte(1)
	} else {
		h.WriteByte(0)
	}
	return h.Sum64()
}

func plain(text string, width int) []string {
	return strings.Split(lipgloss.NewStyle().Width(width).Render(text), "\n")
}

func trimBlank(lines []string) []string {
	start, end := 0, len(lines)
	for start < end && strings.TrimSpace(xansi.Strip(lines[start])) == "" {
		start++
	}
	for end > start && strings.TrimSpace(xansi.Strip(lines[end-1])) == "" {
		end--
	}
	return lines[start:end]
}

func style(t *theme.Theme) ansi.StyleConfig {
	p := t.Palette
	color := func(hex string) *string { return &hex }
	yes, zero, two := true, uint(0), uint(2)
	quote := "│ "
	chroma := "onedark"
	if !t.Dark {
		chroma = "github"
	}
	return ansi.StyleConfig{
		Document:   ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Text)}, Margin: &zero},
		Paragraph:  ansi.StyleBlock{},
		BlockQuote: ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Muted)}, Indent: &zero, IndentToken: &quote},
		List:       ansi.StyleList{LevelIndent: 2},
		Heading:    ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{BlockSuffix: "\n", Bold: &yes, Color: color(p.Text)}},
		H1:         ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Accent), Bold: &yes}},
		H2:         ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Text), Bold: &yes}},
		H3:         ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Muted), Bold: &yes}},
		H4:         ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Muted)}},
		H5:         ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Muted)}},
		H6:         ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Faint)}},
		Text:       ansi.StylePrimitive{},
		Strong:     ansi.StylePrimitive{Bold: &yes},
		Emph:       ansi.StylePrimitive{Italic: &yes},

		Strikethrough:  ansi.StylePrimitive{CrossedOut: &yes},
		HorizontalRule: ansi.StylePrimitive{Color: color(p.Rule), Format: "\n────────\n"},
		Item:           ansi.StylePrimitive{BlockPrefix: "• "},
		Enumeration:    ansi.StylePrimitive{BlockPrefix: ". "},
		Task:           ansi.StyleTask{Ticked: "✓ ", Unticked: "○ "},
		Link:           ansi.StylePrimitive{Color: color(p.Link), Underline: &yes},
		LinkText:       ansi.StylePrimitive{Color: color(p.Link)},
		Image:          ansi.StylePrimitive{Color: color(p.Link), Underline: &yes},
		ImageText:      ansi.StylePrimitive{Color: color(p.Muted), Format: "image: {{.text}}"},
		Code:           ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Inline)}},
		CodeBlock: ansi.StyleCodeBlock{
			StyleBlock: ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Muted)}, Margin: &two},
			Theme:      chroma,
		},
		Table: ansi.StyleTable{StyleBlock: ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Text)}}},
	}
}
