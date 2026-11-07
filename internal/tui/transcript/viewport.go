package transcript

import (
	"reflect"
	"sort"

	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/ui"
)

const (
	// minCacheEntries is the smallest number of rendered blocks the viewport keeps.
	minCacheEntries = 64
	// minMeasureBudget bounds how many blocks a single scroll or reveal may render
	// while walking to its anchor. Blocks crossed by a page are measured anyway, so
	// this only stops pathological jumps through deep history from rendering it all.
	minMeasureBudget = 128
)

// cacheKey identifies one cached render of a block. Every context value that can
// change Render's output belongs in the key. Highlight is applied per draw to the
// cached raw lines, so a changing search query never invalidates the cache;
// highlight is a best-effort identity of the callback (0 when search is off) that
// only namespaces renders made while a particular highlighter is active.
type cacheKey struct {
	width     int
	version   uint64
	thinking  bool
	tools     bool
	compact   bool
	highlight uintptr
	gap       int
	frame     int
	theme     *theme.Theme
}

type rendered struct {
	key   cacheKey
	lines []string
	used  uint64
}

// anchor names a position by block identity plus a line offset, so replacing the
// blocks slice (streamed live blocks becoming committed ones, history inserted
// above) does not move the window. line may equal len(lines) as a transient "just
// past this block" position, which keeps the fallback below content-correct.
type anchor struct {
	block  Block
	before Block // block immediately before the anchor, used as a fallback landmark
	index  int
	line   int
}

type row struct {
	text  string
	block Block // nil for separator rows
	index int   // block index in the drawn slice
	line  int   // line index inside the cached lines, including the separator
	body  int   // line index inside Block.Render's result, -1 for a separator
}

// Viewport draws only the visible window of blocks. Its position is an anchor into
// the blocks, so blocks above or below the window are never rendered just to
// scroll. Following mode sticks to the bottom; scrolling up switches to anchored
// mode until the bottom is reached again.
type Viewport struct {
	cache  map[Block]*rendered
	follow bool
	top    anchor
	rows   []row
	more   bool

	blocks []Block
	ctx    Context
	height int

	seq         uint64 // frame stamp for cache eviction
	highlightID uintptr
	sel         Block
	selIndex    int // last known index of sel, used when a streamed block is replaced
}

func NewViewport() *Viewport { return &Viewport{cache: map[Block]*rendered{}, follow: true} }

func (v *Viewport) Following() bool { return v.follow }

// More reports whether content sits below the window while scrolled up.
func (v *Viewport) More() bool { return v.more }

// Bottom resumes following the end of the transcript.
func (v *Viewport) Bottom() { v.follow = true }

// Home jumps to the very start of the transcript without leaving anchored mode.
func (v *Viewport) Home() {
	v.follow = false
	if len(v.blocks) == 0 {
		v.top = anchor{}
		return
	}
	v.setAnchor(0, 0)
}

// Reset forgets cached renders and selection, for when the blocks are replaced
// wholesale (a new session, or rewinding to a different conversation).
func (v *Viewport) Reset() {
	v.cache = map[Block]*rendered{}
	v.follow, v.top, v.rows, v.more = true, anchor{}, nil, false
	v.sel, v.selIndex = nil, 0
}

// Animated reports whether any block redraws by itself, so callers can run a ticker.
func (v *Viewport) Animated(blocks []Block) bool {
	for _, block := range blocks {
		if block.Animated() {
			return true
		}
	}
	return false
}

// CacheSize reports how many block renders are cached. It is mainly for tests.
func (v *Viewport) CacheSize() int { return len(v.cache) }

// Top reports the block and line offset at the top of the anchored window.
func (v *Viewport) Top() (Block, int) { return v.top.block, v.top.line }

func (v *Viewport) gap(i int) int {
	if i <= 0 || v.ctx.Compact {
		return 0
	}
	if !v.blocks[i].Compact() || !v.blocks[i-1].Compact() {
		return 1
	}
	return 0
}

// row pairs a line with its block; separator lines belong to no block.
func (v *Viewport) row(i, gap, line int, text string) row {
	r := row{text: text, index: i, line: line, body: line - gap}
	if line >= gap {
		r.block = v.blocks[i]
	}
	return r
}

func (v *Viewport) lines(i int) []string {
	if i < 0 || i >= len(v.blocks) {
		return nil
	}
	block, gap := v.blocks[i], v.gap(i)
	key := cacheKey{
		width: v.ctx.Width, version: block.Version(), thinking: v.ctx.Thinking, tools: v.ctx.Tools,
		compact: v.ctx.Compact, highlight: v.highlightID, gap: gap, theme: v.ctx.Theme,
	}
	if block.Animated() {
		key.frame = v.ctx.Frame
	}
	if cached, ok := v.cache[block]; ok && cached.key == key {
		cached.used = v.seq
		return cached.lines
	}
	body := block.Render(v.ctx)
	lines := make([]string, gap, gap+len(body))
	lines = append(lines, body...)
	v.cache[block] = &rendered{key: key, lines: lines, used: v.seq}
	return lines
}

func (v *Viewport) setAnchor(i, line int) {
	if i < 0 || i >= len(v.blocks) {
		v.top = anchor{}
		return
	}
	v.top = anchor{block: v.blocks[i], index: i, line: max(line, 0)}
	if i > 0 {
		v.top.before = v.blocks[i-1]
	}
}

// cacheLimit keeps memory bounded independently of history depth.
func (v *Viewport) cacheLimit() int { return max(4*v.height, minCacheEntries) }

func (v *Viewport) prune() {
	limit := v.cacheLimit()
	if len(v.cache) <= limit {
		return
	}
	type stale struct {
		block Block
		used  uint64
	}
	old := make([]stale, 0, len(v.cache))
	for block, cached := range v.cache {
		if cached.used != v.seq {
			old = append(old, stale{block: block, used: cached.used})
		}
	}
	// Evict least recently drawn entries first; entries from this frame are kept.
	sort.Slice(old, func(a, b int) bool { return old[a].used < old[b].used })
	for _, entry := range old {
		if len(v.cache) <= limit {
			break
		}
		delete(v.cache, entry.block)
	}
}

func (v *Viewport) Draw(scr ui.Screen, area ui.Rect, blocks []Block, ctx Context) {
	v.seq++
	v.blocks, v.ctx, v.height = blocks, ctx, area.Dy()
	// Go has no comparable function values; the code pointer still separates
	// different highlighters while staying stable for a method value or closure.
	v.highlightID = 0
	if ctx.Highlight != nil {
		v.highlightID = reflect.ValueOf(ctx.Highlight).Pointer()
	}
	v.resolveSelection()
	v.rows = v.window()
	v.prune()
	for i, r := range v.rows {
		text := r.text
		// Highlight works on the rendered line (ANSI intact) so the block's own
		// styling survives; line is zero-based inside Block.Render's result and
		// separator rows are never passed. Cached lines are immutable.
		if r.block != nil && r.body >= 0 && v.ctx.Highlight != nil {
			text = v.ctx.Highlight(r.block, r.body, text)
		}
		ui.Line(scr, ui.Area(area.Min.X, area.Min.Y+i, area.Dx(), 1), text)
	}
}

func (v *Viewport) window() []row {
	if len(v.blocks) == 0 || v.height <= 0 {
		v.more = false
		return nil
	}
	if v.follow {
		return v.fromBottom()
	}
	return v.fromTop()
}

func (v *Viewport) fromBottom() []row {
	rows := make([]row, 0, v.height)
	firstIndex, firstLine := -1, 0
	for i := len(v.blocks) - 1; i >= 0 && len(rows) < v.height; i-- {
		lines := v.lines(i)
		gap := v.gap(i)
		start := max(len(lines)-(v.height-len(rows)), 0)
		chunk := make([]row, 0, len(lines)-start)
		for j := start; j < len(lines); j++ {
			chunk = append(chunk, v.row(i, gap, j, lines[j]))
		}
		rows = append(chunk, rows...)
		if start < len(lines) {
			firstIndex, firstLine = i, start
		}
	}
	v.more = false
	if firstIndex >= 0 {
		v.setAnchor(firstIndex, firstLine)
	}
	return rows
}

// fromTop fills the window downward from the anchor. When the anchor leaves less
// than a screenful below it, prior lines are prepended instead of jumping into
// following mode: a resize or a commit must not move an anchored reader.
func (v *Viewport) fromTop() []row {
	i, line := v.resolveTop()
	i0, l0 := i, line
	rows := make([]row, 0, v.height)
	filledMidBlock := false
	for len(rows) < v.height && i < len(v.blocks) {
		lines := v.lines(i)
		if line >= len(lines) {
			line = 0
			i++
			continue
		}
		gap := v.gap(i)
		for ; line < len(lines) && len(rows) < v.height; line++ {
			rows = append(rows, v.row(i, gap, line, lines[line]))
		}
		if line < len(lines) {
			filledMidBlock = true
			break
		}
		i++
		line = 0
	}
	if len(rows) == v.height {
		v.more = filledMidBlock || i < len(v.blocks)
	} else {
		v.more = false
		rows = v.fillAbove(i0, l0, rows)
	}
	if len(rows) > 0 {
		v.setAnchor(rows[0].index, rows[0].line)
	}
	return rows
}

// fillAbove prepends up to height-1 lines above the anchor, so a resized window
// stays full without moving the content the anchor named. Measurement is bounded.
func (v *Viewport) fillAbove(i, line int, rows []row) []row {
	need := v.height - len(rows)
	budget := v.measureBudget()
	for need > 0 {
		if i < 0 || i >= len(v.blocks) {
			break
		}
		if line == 0 {
			if i == 0 {
				break
			}
			i--
			line = len(v.lines(i))
			budget--
			if budget < 0 {
				// Cannot measure further without rendering more than the budget.
				break
			}
			continue
		}
		lines := v.lines(i)
		line = min(line, len(lines))
		take := min(need, line)
		if take <= 0 {
			break
		}
		gap := v.gap(i)
		pre := make([]row, 0, take)
		for j := line - take; j < line; j++ {
			pre = append(pre, v.row(i, gap, j, lines[j]))
		}
		rows = append(pre, rows...)
		line -= take
		need -= take
	}
	return rows
}

func (v *Viewport) measureBudget() int { return max(2*v.height+8, minMeasureBudget) }

// resolveTop maps the identity anchor onto the current blocks slice. The fast path
// checks the remembered index; otherwise a scan re-finds the block. A block that
// vanished falls back to the nearest prior block, positioning the window at the
// successor of that landmark, which is where the removed content used to start.
func (v *Viewport) resolveTop() (int, int) {
	if len(v.blocks) == 0 {
		v.top = anchor{}
		return 0, 0
	}
	if v.top.block == nil {
		v.setAnchor(0, 0)
		return 0, 0
	}
	if v.top.index >= 0 && v.top.index < len(v.blocks) && v.blocks[v.top.index] == v.top.block {
		v.top.line = clampLine(v.top.line, len(v.lines(v.top.index)))
		v.rememberBefore()
		return v.top.index, v.top.line
	}
	for i, block := range v.blocks {
		if block == v.top.block {
			v.top.index = i
			v.top.line = clampLine(v.top.line, len(v.lines(i)))
			v.rememberBefore()
			return i, v.top.line
		}
	}
	// The anchored block is gone. Prefer the block that preceded it: show the
	// landmark's successor at the top, or its tail when it was the last block.
	if v.top.before != nil {
		for i, block := range v.blocks {
			if block != v.top.before {
				continue
			}
			if i+1 < len(v.blocks) {
				v.setAnchor(i+1, 0)
				return i + 1, 0
			}
			v.setAnchor(i, len(v.lines(i)))
			return i, v.top.line
		}
	}
	v.setAnchor(min(max(v.top.index, 0), len(v.blocks)-1), 0)
	return v.top.index, 0
}

func clampLine(line, lines int) int { return min(max(line, 0), lines) }

// rememberBefore keeps the fallback landmark pointing at the block just above the
// anchor in the current slice, so it survives insertions and removals elsewhere.
func (v *Viewport) rememberBefore() {
	if v.top.index > 0 && v.top.index <= len(v.blocks) {
		v.top.before = v.blocks[v.top.index-1]
	} else {
		v.top.before = nil
	}
}

// Scroll moves the window by delta lines, negative is up. Reaching the end
// resumes following. Measuring blocks while crossing them is bounded; a jump
// larger than the budget stops at a block boundary instead of rendering history.
func (v *Viewport) Scroll(delta int) {
	if len(v.blocks) == 0 || delta == 0 || v.height <= 0 {
		return
	}
	// Content shorter than the window cannot scroll; paging up there should not
	// silently leave following mode. A follow-mode anchor at the very start means
	// fromBottom already showed everything.
	if v.follow && v.top.block != nil && v.top.index == 0 && v.top.line == 0 {
		return
	}
	v.follow = false
	i, line := v.resolveTop()
	budget := v.measureBudget()
	if delta < 0 {
		i, line = v.scrollUp(i, line, -delta, &budget)
	} else {
		var atEnd bool
		i, line, atEnd = v.scrollDown(i, line, delta, &budget)
		if atEnd || v.bottomWithin(i, line, budget) {
			v.follow = true
			return
		}
	}
	v.setAnchor(i, line)
}

func (v *Viewport) scrollUp(i, line, n int, budget *int) (int, int) {
	for n > 0 {
		if line > 0 {
			step := min(n, line)
			line -= step
			n -= step
			continue
		}
		if i == 0 || *budget <= 0 {
			line = 0
			break
		}
		i--
		*budget = *budget - 1
		line = len(v.lines(i))
	}
	return i, line
}

// bottomWithin reports whether at most one viewport of content remains below the
// position, i.e. the window is (or will be) flush with the end. It only measures
// as many blocks as fit in one window.
func (v *Viewport) bottomWithin(start, line int, budget int) bool {
	total := 0
	for i := start; i < len(v.blocks); i++ {
		budget--
		if budget < 0 {
			return false
		}
		lines := v.lines(i)
		from := 0
		if i == start {
			from = min(max(line, 0), len(lines))
		}
		total += len(lines) - from
		if total > v.height {
			return false
		}
	}
	return true
}

func (v *Viewport) scrollDown(i, line, n int, budget *int) (i2 int, line2 int, atEnd bool) {
	for n > 0 {
		if i >= len(v.blocks) {
			i = len(v.blocks) - 1
			line = len(v.lines(i))
			break
		}
		if *budget <= 0 {
			break
		}
		*budget = *budget - 1
		lines := v.lines(i)
		if line < len(lines) {
			step := min(n, len(lines)-line)
			line += step
			n -= step
			continue
		}
		if i == len(v.blocks)-1 {
			return i, line, true
		}
		i++
		line = 0
	}
	if i == len(v.blocks)-1 && line >= len(v.lines(i)) {
		return i, line, true
	}
	return i, line, false
}

func (v *Viewport) Page(direction int) { v.Scroll(direction * max(v.height-2, 1)) }

// At reports the block drawn on a row of the last frame.
func (v *Viewport) At(y int) Block {
	if y < 0 || y >= len(v.rows) {
		return nil
	}
	return v.rows[y].block
}

// BlockIndex reports the position of block in the last drawn slice, or -1.
func (v *Viewport) BlockIndex(block Block) int {
	if block == nil {
		return -1
	}
	for i, candidate := range v.blocks {
		if candidate == block {
			return i
		}
	}
	return -1
}

// Selected returns the block currently focused for inspection, if any.
func (v *Viewport) Selected() Block { return v.sel }

// SelectedIndex reports the focused block's index, or -1.
func (v *Viewport) SelectedIndex() int { return v.BlockIndex(v.sel) }

// Select focuses a block that is part of the current transcript. Selecting does
// not move the window; MoveSelection does, when the new block is off-screen.
func (v *Viewport) Select(block Block) {
	if block == nil {
		v.ClearSelection()
		return
	}
	index := v.BlockIndex(block)
	if index < 0 {
		return
	}
	v.sel, v.selIndex = block, index
}

// SelectAt focuses the block drawn on row y, returning it (nil on a separator row).
func (v *Viewport) SelectAt(y int) Block {
	if y < 0 || y >= len(v.rows) {
		return nil
	}
	block := v.rows[y].block
	if block != nil {
		v.Select(block)
	}
	return block
}

// ClearSelection drops the focus without moving the window.
func (v *Viewport) ClearSelection() {
	v.sel = nil
}

// MoveSelection moves the focus by delta blocks, clamped to the transcript. When
// no block is focused it starts from the first visible block (or the last one when
// moving up). Moving off-screen scrolls the minimum needed to reveal the block.
func (v *Viewport) MoveSelection(delta int) {
	if len(v.blocks) == 0 {
		return
	}
	index := v.SelectedIndex()
	switch {
	case index >= 0:
		index = min(max(index+delta, 0), len(v.blocks)-1)
	case delta < 0:
		index = len(v.blocks) - 1
	default:
		index = v.firstVisibleIndex()
	}
	v.sel, v.selIndex = v.blocks[index], index
	v.reveal(index)
}

func (v *Viewport) firstVisibleIndex() int {
	for _, r := range v.rows {
		if r.block != nil {
			return r.index
		}
	}
	return min(max(v.top.index, 0), len(v.blocks)-1)
}

// Reveal scrolls the minimum amount needed to show block, if it is in the
// transcript. It returns false for blocks that are not part of the current slice.
func (v *Viewport) Reveal(block Block) bool {
	index := v.BlockIndex(block)
	if index < 0 {
		return false
	}
	if !v.visible(index) {
		v.reveal(index)
	}
	return true
}

// Visible reports whether block occupies a row of the last frame.
func (v *Viewport) Visible(block Block) bool {
	index := v.BlockIndex(block)
	return index >= 0 && v.visible(index)
}

// RevealSelection scrolls the focused block back into view after a resize.
func (v *Viewport) RevealSelection() {
	if index := v.SelectedIndex(); index >= 0 && !v.visible(index) {
		v.reveal(index)
	}
}

func (v *Viewport) visible(index int) bool {
	for _, r := range v.rows {
		if r.block != nil && r.index == index {
			return true
		}
	}
	return false
}

func (v *Viewport) reveal(index int) {
	if v.height > 0 && v.visible(index) {
		return
	}
	v.follow = false
	if index <= v.top.index {
		v.setAnchor(index, 0)
		return
	}
	v.setAnchor(v.anchorEndingAt(index))
}

// anchorEndingAt finds the top position that puts the end of block index at the
// bottom of the window, measuring at most one windowful of blocks. Tall blocks are
// shown from their start instead.
func (v *Viewport) anchorEndingAt(index int) (int, int) {
	lines := v.lines(index)
	if len(lines) >= v.height {
		return index, 0
	}
	need := v.height - len(lines)
	budget := v.measureBudget()
	for j := index - 1; j >= 0; j-- {
		budget--
		if budget < 0 {
			break
		}
		above := v.lines(j)
		if len(above) >= need {
			return j, len(above) - need
		}
		need -= len(above)
	}
	return 0, 0
}

// resolveSelection keeps the focus on the same block across streaming updates,
// resize and block replacement. The fast path is O(1); a vanished block falls back
// to its remembered slot, which is where a streamed block's committed replacement
// lands.
func (v *Viewport) resolveSelection() {
	if v.sel == nil {
		return
	}
	if len(v.blocks) == 0 {
		v.sel, v.selIndex = nil, 0
		return
	}
	if v.selIndex >= 0 && v.selIndex < len(v.blocks) && v.blocks[v.selIndex] == v.sel {
		return
	}
	for i, block := range v.blocks {
		if block == v.sel {
			v.selIndex = i
			return
		}
	}
	v.selIndex = min(max(v.selIndex, 0), len(v.blocks)-1)
	v.sel = v.blocks[v.selIndex]
}
