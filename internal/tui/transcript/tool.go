package transcript

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/textsafe"
	"github.com/fredrir/dot-agents/internal/tui/diff"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const (
	// toolPreviewLines is how many body lines a collapsed tool shows at the
	// normal density; toolPreviewCompactLines is the compact-mode size.
	toolPreviewLines        = 8
	toolPreviewCompactLines = 4
	// toolTabWidth is the tab stop used when presenting tool output.
	toolTabWidth = 4
	// hintOpen names the action that opens the full output in the viewer.
	hintOpen = "ctrl+x open"
	// toolBodyCacheBytes bounds the rendered body a Tool retains. A running
	// tool is animated, so the viewport renders it every frame; caching the
	// body is what keeps that cost flat. The cache is per Tool and replaced on
	// any key change, so this only bounds how much one block can pin. Bodies
	// above the limit are rendered but not cached.
	toolBodyCacheBytes = 1 << 20
	// toolDiffPrefixSlack is how many raw lines beyond the preview the
	// collapsed diff path parses. One raw diff line renders at least one body
	// line, so preview+slack raw lines always cover the preview; the slack
	// leaves room for the file headers that precede the first hunk.
	toolDiffPrefixSlack = 32
)

// Category groups tools that share a glyph and colour. It only drives
// presentation; the kernel remains the source of truth for whether a tool
// exists.
type Category int

const (
	CategoryUnknown Category = iota
	CategoryShell
	CategoryRead
	CategorySearch
	CategoryEdit
	CategorySubagent
	CategoryWait
	CategoryTask
	CategoryPin
)

func (c Category) String() string {
	switch c {
	case CategoryShell:
		return "shell"
	case CategoryRead:
		return "read"
	case CategorySearch:
		return "search"
	case CategoryEdit:
		return "edit"
	case CategorySubagent:
		return "subagent"
	case CategoryWait:
		return "wait"
	case CategoryTask:
		return "task"
	case CategoryPin:
		return "pin"
	default:
		return "unknown"
	}
}

// ToolCategory classifies a tool by its protocol name. Unknown tools remain
// visible (they get the neutral bullet) rather than disappearing.
func ToolCategory(name string) Category {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "bash", "shell":
		return CategoryShell
	case "read":
		return CategoryRead
	case "grep", "glob", "list", "ls", "find":
		return CategorySearch
	case "edit", "write":
		return CategoryEdit
	case "subagent", "subagent_fork", "send_message", "interrupt_agent":
		return CategorySubagent
	case "wait_agent":
		return CategoryWait
	case "pin":
		return CategoryPin
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), "team_task_") {
		return CategoryTask
	}
	return CategoryUnknown
}

type toolState int

const (
	toolRunning toolState = iota
	toolCompleted
	toolInterrupted
	toolFailed
)

// Tool is a tool call: a one-line header plus its output. Running tools
// animate; everything else is static.
type Tool struct {
	versioned
	ID      string
	Name    string
	Label   string
	Output  string
	Summary string
	Failed  bool
	Running bool
	Started time.Time
	Open    *bool

	// cached holds the last rendered body, so repeated frames (a running tool
	// animates) and repeated resize renders reuse it. The header is never
	// cached: its spinner and elapsed time must advance every frame.
	cached    toolRender
	cachedSet bool
	hits      int
	misses    int

	// cleanOutput caches the sanitized output for the current version and
	// output length. The body cache already avoids rebuilding a preview, but
	// the header and a resize miss still need the clean text; this keeps one
	// sanitize pass per output version.
	cleanOutput  string
	cleanVersion uint64
	cleanLen     int
	cleanSet     bool
}

// toolRenderKey identifies one cached body render. Every context value that
// changes the body belongs in the key, plus a cheap identity of the mutable
// display fields so a direct field write cannot serve a stale body (methods
// such as Finish and Toggle also bump the version, which is authoritative).
type toolRenderKey struct {
	version   uint64
	width     int
	open      bool
	compact   bool
	theme     *theme.Theme
	tabWidth  int
	outputLen int
	running   bool
	failed    bool
	summary   string
	label     string
	name      string
}

// toolRender is one cached body render: either the collapsed preview or the
// whole expanded body. hidden is the number of body lines the collapsed hint
// reports; info carries the diff facts the header needs without holding the
// parsed diff.
type toolRender struct {
	key    toolRenderKey
	body   []string
	hidden int
	info   toolInfo
	bytes  int
}

// toolInfo is the header-relevant summary of the body. It is populated when
// the output is a unified diff; diff tells the header to use the diff path and
// line stats instead of the tool summary.
type toolInfo struct {
	path    string
	added   int
	removed int
	diff    bool
}

// CacheInfo reports rendered body cache activity and size. It is mainly for
// tests and profiling; the counters are monotonic for the life of the Tool.
type CacheInfo struct {
	Hits   int
	Misses int
	Cached bool
	Lines  int
	Bytes  int
}

// CacheInfo returns the state of this tool's rendered body cache.
func (b *Tool) CacheInfo() CacheInfo {
	return CacheInfo{
		Hits: b.hits, Misses: b.misses, Cached: b.cachedSet,
		Lines: len(b.cached.body), Bytes: b.cached.bytes,
	}
}

func (b *Tool) Animated() bool   { return b.Running }
func (b *Tool) Compact() bool    { return true }
func (b *Tool) Toggle(c Context) { flip(&b.Open, c.Tools); b.bump() }

// IsRunning reports whether the tool call is still in flight.
func (b *Tool) IsRunning() bool { return b.Running }

// Viewable reports whether the tool has output the app can show in a viewer.
func (b *Tool) Viewable() bool { return strings.TrimSpace(b.Output) != "" }

func (b *Tool) Finish(output, summary string, failed bool) {
	b.Output, b.Summary, b.Failed, b.Running = output, summary, failed, false
	b.bump()
}

func (b *Tool) state() toolState {
	switch {
	case b.Running:
		return toolRunning
	case interruptedSummary(b.Summary):
		// An abort is not a failure, even when the kernel marks the call failed.
		return toolInterrupted
	case b.Failed:
		return toolFailed
	default:
		return toolCompleted
	}
}

func interruptedSummary(summary string) bool {
	s := strings.ToLower(strings.TrimSpace(summary))
	return strings.HasPrefix(s, "aborted") || strings.HasPrefix(s, "interrupted") ||
		s == "cancelled" || s == "canceled"
}

func (b *Tool) category() Category { return ToolCategory(b.Name) }

func (b *Tool) name() string {
	name := textsafe.OneLine(b.Name)
	if name == "" {
		return "tool"
	}
	return name
}

// sanitizedOutput returns the tool output without terminal escape sequences.
// It is the only text the body renderer, the diff scanner and the header
// summary are allowed to read. The cache is invalidated by the block version
// (Finish/Toggle) or a length change from a direct field write.
func (b *Tool) sanitizedOutput() string {
	version := b.Version()
	if b.cleanSet && b.cleanVersion == version && b.cleanLen == len(b.Output) {
		return b.cleanOutput
	}
	b.cleanOutput = sanitizeText(b.Output)
	b.cleanVersion, b.cleanLen, b.cleanSet = version, len(b.Output), true
	return b.cleanOutput
}

func (b *Tool) icon() string {
	switch b.category() {
	case CategoryShell:
		return "$"
	case CategoryRead:
		return "→"
	case CategorySearch:
		return "⌕"
	case CategoryEdit:
		return "✎"
	case CategorySubagent:
		if b.state() == toolInterrupted {
			return "◇"
		}
		return "◆"
	case CategoryWait:
		return "◷"
	case CategoryTask:
		return "☰"
	case CategoryPin:
		return "⌖"
	default:
		return "•"
	}
}

func (b *Tool) nameStyle(t *theme.Theme) lipgloss.Style {
	switch b.category() {
	case CategoryShell:
		return t.Accent
	case CategoryRead, CategorySearch:
		return t.Muted
	case CategoryEdit:
		if b.state() == toolCompleted {
			return t.Success
		}
		return t.Warning
	case CategorySubagent:
		return t.Agent
	default:
		return t.Muted
	}
}

// Render draws the header and the body preview (or the whole body when the
// block is open). Every returned line fits in c.Width cells. The body is
// cached per (version, width, open, compact, theme); only the header is built
// on every call, because a running tool's spinner and elapsed time move while
// its output does not. A collapsed tool builds just its preview lines, never
// the whole output.
func (b *Tool) Render(c Context) []string {
	width := max(c.Width, 1)
	c.Theme = c.themeOrDefault()
	body, hidden, info := b.bodyFor(c, width, expanded(b.Open, c.Tools))
	// The header is built every frame (spinner and elapsed time move), and it
	// is the only line that needs the final width guard: cached body lines are
	// already truncated and prefixed for this exact width.
	out := make([]string, 0, len(body)+2)
	out = append(out, xansi.Truncate(b.header(c, width, info), width, ""))
	out = append(out, body...)
	if hidden > 0 {
		out = append(out, b.hint(c, hidden, width))
	}
	// Body lines are built for this width and need no second pass, but the
	// two-cell gutter can exceed a terminal narrower than three cells.
	if width < 3 {
		for i := range out {
			out[i] = xansi.Truncate(out[i], width, "")
		}
	}
	return out
}

// PreviewLines returns the body lines a collapsed tool would show at width,
// without the header and without the truncation hint. It is safe to call on a
// tool with no output (it returns nil). The returned lines are the cached
// preview; callers must not modify them.
func (b *Tool) PreviewLines(width int, c Context) []string {
	c.Width = width
	c.Theme = c.themeOrDefault()
	body, _, _ := b.bodyFor(c, max(width, 1), false)
	return body
}

// bodyFor returns the cached body for this render, building it on a miss.
func (b *Tool) bodyFor(c Context, width int, open bool) ([]string, int, toolInfo) {
	key := b.renderKey(c, width, open)
	if b.cachedSet && b.cached.key == key {
		b.hits++
		return b.cached.body, b.cached.hidden, b.cached.info
	}
	b.misses++
	body, hidden, info := b.buildBody(c, width, open)
	render := toolRender{key: key, body: body, hidden: hidden, info: info, bytes: bodyBytes(body)}
	if render.bytes > toolBodyCacheBytes {
		// A pathological body stays unrendered-in-cache instead of pinning
		// megabytes for the lifetime of the block.
		b.cached, b.cachedSet = toolRender{}, false
		return body, hidden, info
	}
	b.cached, b.cachedSet = render, true
	return body, hidden, info
}

func (b *Tool) renderKey(c Context, width int, open bool) toolRenderKey {
	return toolRenderKey{
		version: b.Version(), width: width, open: open, compact: c.Compact,
		theme: c.Theme, tabWidth: toolTabWidth,
		// Cheap identity of the mutable display fields: a direct field write
		// that changes the output length or state invalidates the cached
		// body even when the version was not bumped. Toggle and Finish also
		// bump the version, which is the authoritative invalidation.
		outputLen: len(b.Output), running: b.Running, failed: b.Failed,
		summary: b.Summary, label: b.Label, name: b.Name,
	}
}

// buildBody renders the collapsed preview or the full body. Collapsed output
// only walks the raw lines to count the hidden remainder; it does not style
// them. Diffs get a cheaper path still: a raw scan for stats and line counts
// plus a parse of the preview prefix.
func (b *Tool) buildBody(c Context, width int, open bool) ([]string, int, toolInfo) {
	preview := toolPreviewLines
	if c.Compact {
		preview = toolPreviewCompactLines
	}
	preview = max(preview, 1)
	output := b.sanitizedOutput()
	if b.category() == CategoryEdit && strings.TrimSpace(output) != "" {
		if info, body, hidden, ok := b.diffBody(c, width, preview, open, output); ok {
			return body, hidden, info
		}
	}
	limit := 0
	if !open {
		limit = preview
	}
	body, total := plainBodyLines(c, output, max(width-2, 1), limit)
	hidden := 0
	if !open && total > len(body) {
		hidden = total - len(body)
	}
	return body, hidden, toolInfo{}
}

func bodyBytes(lines []string) int {
	bytes := len(lines) * 24
	for _, line := range lines {
		bytes += len(line)
	}
	return bytes
}

func (b *Tool) hint(c Context, hidden, width int) string {
	text := fmt.Sprintf("… %d more lines, %s, click to expand", hidden, hintOpen)
	return "  " + c.Theme.Faint.Render(xansi.Truncate(text, max(width-2, 1), "…"))
}

func (b *Tool) header(c Context, width int, info toolInfo) string {
	right := b.stateLabel(c, info)
	rightWidth := lipgloss.Width(right)
	if rightWidth > width {
		right = xansi.Truncate(right, width, "…")
		rightWidth = lipgloss.Width(right)
	}
	room := width - rightWidth
	if right != "" {
		room--
	}
	if room < 1 {
		if right != "" {
			return right
		}
		room = width
	}
	left := b.leftHeader(c, room, info)
	if lipgloss.Width(left) > room {
		left = xansi.Truncate(left, room, "…")
	}
	if right == "" {
		return left
	}
	return left + strings.Repeat(" ", max(width-lipgloss.Width(left)-rightWidth, 1)) + right
}

func (b *Tool) leftHeader(c Context, room int, info toolInfo) string {
	t := c.Theme
	label := singleLine(b.Label)
	if label == "" && info.diff {
		label = singleLine(info.path)
	}
	if c.Accessible {
		// Linear mode names the role and the tool instead of relying on a
		// glyph or color. Running state is a static ellipsis, never a spinner.
		left := t.Muted.Render("Tool ") + b.nameStyle(t).Render(b.name()) + t.Muted.Render(":")
		if label != "" {
			left += " " + t.Faint.Render(label)
		}
		if b.state() == toolRunning {
			left += t.Accent.Render(" …")
		}
		if lipgloss.Width(left) > room {
			left = xansi.Truncate(left, max(room, 1), "…")
		}
		return left
	}
	icon := b.icon()
	iconStyle := b.nameStyle(t)
	switch b.state() {
	case toolRunning:
		if c.Frame > 0 {
			icon = Spinner(c.Frame)
		} else {
			// Frame zero is the static first frame (and the reduced-motion
			// presentation): an ellipsis instead of a frozen spinner.
			icon = "…"
		}
		iconStyle = t.Accent
	case toolFailed:
		iconStyle = t.Error
	case toolInterrupted:
		iconStyle = t.Muted
	case toolCompleted:
		// The category style already fits a completed call.
	}
	gutter := iconStyle.Render(icon)
	if pad := 2 - lipgloss.Width(icon); pad > 0 {
		gutter += strings.Repeat(" ", pad)
	}
	left := gutter + b.nameStyle(t).Render(b.name())
	if label != "" {
		left += "  " + t.Faint.Render(label)
	}
	if lipgloss.Width(left) > room {
		left = xansi.Truncate(left, max(room, 1), "…")
	}
	return left
}

func (b *Tool) stateLabel(c Context, info toolInfo) string {
	t := c.Theme
	switch b.state() {
	case toolRunning:
		if !b.Started.IsZero() && !c.Now.IsZero() {
			if elapsed := c.Now.Sub(b.Started); elapsed >= time.Second {
				return t.Faint.Render(seconds(elapsed))
			}
		}
		return ""
	case toolInterrupted:
		return t.Muted.Render("⏸ interrupted")
	case toolFailed:
		summary := singleLine(b.Summary)
		if summary == "" {
			summary = firstLine(b.Output)
		}
		if summary == "" {
			return t.Error.Render("✗ failed")
		}
		return t.Error.Render("✗ " + summary)
	default:
		summary := b.completedSummary(info)
		if summary == "" {
			return t.Faint.Render("✓")
		}
		return t.Faint.Render("✓ " + summary)
	}
}

func (b *Tool) completedSummary(info toolInfo) string {
	if info.diff && (info.added > 0 || info.removed > 0) {
		return fmt.Sprintf("+%d −%d", info.added, info.removed)
	}
	if summary := singleLine(b.Summary); summary != "" {
		return summary
	}
	switch b.category() {
	case CategoryRead, CategorySearch:
		if n := lineCount(b.sanitizedOutput()); n > 0 {
			return fmt.Sprintf("%d lines", n)
		}
	case CategoryShell:
		return "done"
	default:
		// Unknown, edit, delegation and task tools have no line-count summary.
	}
	return ""
}

// diffBody parses edit/write output. It returns ok=false when the output is
// not a diff, in which case the caller falls back to plain output. Collapsed
// diffs only parse the preview prefix; the hidden count and the header stats
// come from a raw line scan that mirrors the diff parser without allocating a
// Line per line.
func (b *Tool) diffBody(c Context, width, preview int, open bool, output string) (toolInfo, []string, int, bool) {
	scan := scanDiff(output, preview+toolDiffPrefixSlack)
	diffOutput := scan.hunks > 0 || scan.added > 0 || scan.removed > 0 ||
		(scan.lines == 0 && scan.edited != "")
	if !diffOutput {
		return toolInfo{}, nil, 0, false
	}
	if open {
		file := diff.ParseWithPath(output, b.Label)
		if len(file.Lines) == 0 && file.Path == "" {
			return toolInfo{}, nil, 0, false
		}
		if file.Hunks == 0 && file.Added == 0 && file.Removed == 0 {
			if len(file.Lines) == 0 {
				// A write may report only "edited path"; the header already
				// shows the path and the summary, so the body is empty.
				return toolInfo{diff: true, path: file.Path}, nil, 0, true
			}
			return toolInfo{}, nil, 0, false
		}
		info := toolInfo{diff: true, path: file.Path, added: file.Added, removed: file.Removed}
		return info, renderDiffBody(c, file, width, file.Added, file.Removed), 0, true
	}

	// Collapsed: parse only the prefix needed for the preview. The raw scan
	// already knows the full stats and line count, so the header and the hint
	// stay exact without touching the rest of the diff.
	prefix := strings.Join(scan.prefix, "\n")
	if scan.edited != "" {
		// Keep the tool's own "edited <path>" line so the prefix parser picks
		// the same path the full parse would.
		prefix = scan.edited + "\n" + prefix
	}
	file := diff.ParseWithPath(prefix, b.Label)
	info := toolInfo{diff: true, path: file.Path, added: scan.added, removed: scan.removed}
	lines := renderDiffBody(c, file, width, scan.added, scan.removed)
	if len(lines) > preview {
		lines = lines[:preview]
	}
	hidden := max(scan.visible-len(lines), 0)
	return info, lines, hidden, true
}

// renderDiffBody renders a parsed diff as tool body lines: the diff's own path
// line is dropped (the tool header carries the path) and the stats are only
// emitted as a body line when the diff has no path at all, matching the
// renderer's header behavior.
func renderDiffBody(c Context, file diff.File, width, added, removed int) []string {
	available := max(width-2, 1)
	lines := diff.Render(c.Theme, file, available, diff.Options{
		LineNumbers: true,
		TabWidth:    toolTabWidth,
	})
	if file.Path != "" && len(lines) > 0 {
		lines = lines[1:]
	} else if file.Path == "" && (added > 0 || removed > 0) {
		stats := c.Theme.Success.Render("+"+strconv.Itoa(added)) + " " + c.Theme.Error.Render("-"+strconv.Itoa(removed))
		lines = append([]string{xansi.Truncate(stats, available, "")}, lines...)
	}
	for i := range lines {
		lines[i] = "  " + lines[i]
	}
	return lines
}

// plainBodyLines renders tool output lines. A positive limit stops after that
// many rendered lines and reports the total the full body would have, so a
// collapsed tool pays for its preview and a cheap width scan only. A limit of
// zero renders the whole body and reports no total.
func plainBodyLines(c Context, output string, available, limit int) ([]string, int) {
	text := strings.TrimRight(output, "\n")
	if strings.TrimSpace(text) == "" {
		return nil, 0
	}
	raw := strings.Split(text, "\n")
	var out []string
	if limit > 0 {
		// Wrapping can make a few raw lines fill the preview, so the raw
		// line count only bounds the allocation, never the preview size.
		out = make([]string, 0, min(limit, len(raw)))
	}
	total := 0
	for _, rawLine := range raw {
		line := expandTabs(strings.TrimSuffix(rawLine, "\r"), toolTabWidth)
		if limit > 0 && len(out) >= limit {
			// The preview is complete; count the remaining rendered lines
			// without styling or retaining them.
			total += outputLineCount(line, available)
			continue
		}
		parts := outputLineParts(line, available)
		total += len(parts)
		for _, part := range parts {
			if limit > 0 && len(out) >= limit {
				break
			}
			part = xansi.Truncate(part, available, "")
			out = append(out, "  "+c.Theme.Faint.Render(part))
		}
	}
	return out, total
}

// outputLineParts splits one expanded output line into the display lines it
// occupies. A line whose byte length fits cannot exceed the width in cells, so
// only genuinely long lines pay for ANSI-aware wrapping.
func outputLineParts(line string, available int) []string {
	if len(line) <= available {
		return []string{line}
	}
	return strings.Split(xansi.Hardwrap(line, available, true), "\n")
}

// outputLineCount reports how many display lines one output line occupies
// without building them. ASCII text (the common case, ANSI escapes included)
// wraps on exact cell boundaries, so the count is a division; other text falls
// back to the ANSI-aware wrapper so wide graphemes stay accurate.
func outputLineCount(line string, available int) int {
	if len(line) <= available {
		return 1
	}
	width := xansi.StringWidth(line)
	if width <= available {
		return 1
	}
	ascii := true
	for i := 0; i < len(line); i++ {
		if line[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		return (width + available - 1) / available
	}
	return strings.Count(xansi.Hardwrap(line, available, true), "\n") + 1
}

func lineCount(text string) int {
	text = strings.TrimRight(text, "\n")
	if strings.TrimSpace(text) == "" {
		return 0
	}
	return strings.Count(text, "\n") + 1
}

func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if line = singleLine(line); line != "" {
			return line
		}
	}
	return ""
}

// singleLine sanitizes and flattens text for a one-line header field. It is
// the gate for tool names, labels, summaries and first output lines: none of
// them may carry terminal escapes or Unicode bidi controls.
func singleLine(text string) string {
	return textsafe.OneLine(text)
}

// expandTabs expands tabs on fixed-width tab stops, skipping ANSI escape
// sequences so styling does not shift the columns.
func expandTabs(text string, tabWidth int) string {
	if tabWidth < 1 || !strings.ContainsRune(text, '\t') {
		return text
	}
	var buf strings.Builder
	column := 0
	for i := 0; i < len(text); {
		if text[i] == 0x1b {
			j := escapeEnd(text, i)
			buf.WriteString(text[i:j])
			i = j
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == '\t' {
			spaces := tabWidth - column%tabWidth
			buf.WriteString(strings.Repeat(" ", spaces))
			column += spaces
			i += size
			continue
		}
		buf.WriteString(text[i : i+size])
		if r < utf8.RuneSelf {
			// Printable ASCII is one cell; avoid the allocating string(r)
			// conversion that lipgloss.Width needs for every rune.
			if r >= 0x20 && r != 0x7f {
				column++
			}
		} else {
			column += lipgloss.Width(string(r))
		}
		i += size
	}
	return buf.String()
}

// escapeEnd returns the index just past the ANSI sequence starting at i.
func escapeEnd(text string, i int) int {
	j := i + 1
	if j >= len(text) {
		return len(text)
	}
	if text[j] == '[' {
		j++
		for j < len(text) && (text[j] < 0x40 || text[j] > 0x7e) {
			j++
		}
		if j < len(text) {
			j++
		}
		return j
	}
	// Two-byte escapes (and the start of OSC/string sequences); keep the
	// introducer and the next byte together.
	return min(j+1, len(text))
}

// diffScan summarizes raw edit/write output without building a diff.File or
// rendering a line. It mirrors the parser and renderer in internal/tui/diff:
// the stats and line counts feed the tool header and the collapsed hint, while
// prefix keeps only the raw lines the preview parser needs.
type diffScan struct {
	prefix  []string // raw body lines for the preview parse (headers included)
	edited  string   // the tool's own "edited <path>" line, when present
	lines   int      // parser lines emitted, including dropped file headers
	visible int      // parser lines the diff renderer would actually show
	hunks   int
	added   int
	removed int
}

// diffScanState tracks a hunk while scanning, so additions and deletions are
// only counted where the parser would count them.
type diffScanState struct {
	inHunk           bool
	oldLeft, newLeft int
}

var (
	// diffHunkHeader and diffEditedLine mirror the diff parser, so the cheap
	// scan agrees with a full parse about what is a hunk or a tool path.
	diffHunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)
	diffEditedLine = regexp.MustCompile(`^edited (.+?)(?: \(\d+ replacements?\))?$`)
)

// diffRedundantHeader reports whether the renderer drops a file header line
// because the diff's path header already summarizes it.
func diffRedundantHeader(line string) bool {
	for _, prefix := range []string{
		"diff --git ", "diff --cc ", "diff --combined ", "index ", "--- ", "+++ ",
	} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

// scanDiff classifies raw diff lines for the collapsed preview. prefixLimit
// bounds how many raw lines are retained for parsing; the rest are only
// counted, never kept.
func scanDiff(text string, prefixLimit int) diffScan {
	var s diffScan
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.ContainsRune(text, '\r') {
		text = strings.ReplaceAll(text, "\r", "\n")
	}
	lines := strings.Split(text, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > 0 && diffEditedLine.MatchString(lines[0]) {
		s.edited = lines[0]
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	st := diffScanState{}
	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if len(s.prefix) < prefixLimit {
			s.prefix = append(s.prefix, line)
		}
		if st.inHunk && s.hunkLine(line, &st) {
			continue
		}
		st.inHunk = false
		s.headerLine(line, &st)
	}
	return s
}

// hunkLine mirrors the diff parser's hunk body handling.
func (s *diffScan) hunkLine(line string, st *diffScanState) bool {
	if st.oldLeft == 0 && st.newLeft == 0 {
		return false
	}
	switch {
	case strings.HasPrefix(line, `\`):
		s.lines++
		s.visible++
		return true
	case line == "":
		if st.oldLeft <= 0 || st.newLeft <= 0 {
			return false
		}
		s.contextLine(st)
		return true
	case line[0] == ' ':
		if st.oldLeft <= 0 || st.newLeft <= 0 {
			return false
		}
		s.contextLine(st)
		return true
	case line[0] == '+':
		if st.newLeft <= 0 {
			return false
		}
		s.lines++
		s.visible++
		s.added++
		st.newLeft--
		return true
	case line[0] == '-':
		if st.oldLeft <= 0 {
			return false
		}
		s.lines++
		s.visible++
		s.removed++
		st.oldLeft--
		return true
	}
	return false
}

func (s *diffScan) contextLine(st *diffScanState) {
	s.lines++
	s.visible++
	st.oldLeft--
	st.newLeft--
}

// headerLine mirrors the diff parser's structure handling and the renderer's
// header filtering. Redundant file headers still count as parser lines (they
// decide whether an empty-change diff is a diff at all) but never as visible
// body lines.
func (s *diffScan) headerLine(line string, st *diffScanState) {
	switch {
	case diffRedundantHeader(line):
		s.lines++
	case strings.HasPrefix(line, "@@"):
		if m := diffHunkHeader.FindStringSubmatch(line); m != nil {
			oldCount, newCount := 1, 1
			if m[2] != "" {
				oldCount, _ = strconv.Atoi(m[2])
			}
			if m[4] != "" {
				newCount, _ = strconv.Atoi(m[4])
			}
			s.lines++
			s.visible++
			s.hunks++
			st.inHunk, st.oldLeft, st.newLeft = true, oldCount, newCount
			return
		}
		s.lines++
		s.visible++
	case strings.TrimSpace(line) == "":
		// Blank separators carry no rendered line.
	default:
		s.lines++
		s.visible++
	}
}
