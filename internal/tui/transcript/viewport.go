package transcript

import (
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
// change Render's output belongs in the key. Highlight is deliberately absent:
// it is applied per draw to the cached raw lines, so toggling or changing search
// never re-renders a block. Width is part of the key, so renders for a previous
// terminal width stay available instead of being overwritten; the entry limit
// below bounds the extra memory.
type cacheKey struct {
	block    Block
	width    int
	version  uint64
	thinking bool
	tools    bool
	compact  bool
	gap      int
	frame    int
	theme    *theme.Theme
}

// rendered is one immutable cached render and a node of the LRU list. Entries are
// linked most- to least-recently drawn; eviction only unlinks the tail.
type rendered struct {
	key        cacheKey
	lines      []string
	prev, next *rendered
}

// CacheStats reports render cache activity. It is mainly for tests and profiling.
type CacheStats struct {
	Hits      int // draws served from a cached render
	Misses    int // renders computed after a cache miss
	Prunes    int // prune passes that evicted at least one entry
	Evictions int // cached renders dropped to keep memory bounded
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
	cache  map[cacheKey]*rendered
	newest *rendered // LRU head, most recently drawn
	oldest *rendered // LRU tail, next to evict
	stats  CacheStats
	follow bool
	top    anchor
	rows   []row // window of the last frame, backed by rowBuf
	rowBuf []row // reused window storage
	more   bool

	blocks []Block
	ctx    Context
	height int

	// generation counts Reset calls. Caches outside the viewport that mirror its
	// transcript (transcript search) use it to notice a wholesale replacement.
	generation uint64

	sel      Block
	selIndex int // last known index of sel, used when a streamed block is replaced
}

func NewViewport() *Viewport {
	return &Viewport{cache: map[cacheKey]*rendered{}, follow: true}
}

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
	v.cache, v.newest, v.oldest, v.stats = map[cacheKey]*rendered{}, nil, nil, CacheStats{}
	v.follow, v.top, v.rows, v.more = true, anchor{}, nil, false
	v.sel, v.selIndex = nil, 0
	v.generation++
}

// Generation reports how many times Reset has dropped the viewport state. Caches
// outside the viewport that mirror the transcript use it to drop entries for
// blocks that left the feed (a new session or a rewind).
func (v *Viewport) Generation() uint64 { return v.generation }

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

// CacheLimit reports the maximum number of cached renders for the current height.
func (v *Viewport) CacheLimit() int { return v.cacheLimit() }

// Stats reports cumulative cache activity since construction or the last Reset.
func (v *Viewport) Stats() CacheStats { return v.stats }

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
		block: block, width: v.ctx.Width, version: block.Version(), thinking: v.ctx.Thinking,
		tools: v.ctx.Tools, compact: v.ctx.Compact, gap: gap, theme: v.ctx.Theme,
	}
	if block.Animated() {
		key.frame = v.ctx.Frame
	}
	if cached, ok := v.cache[key]; ok {
		v.stats.Hits++
		v.touch(cached)
		return cached.lines
	}
	v.stats.Misses++
	body := block.Render(v.ctx)
	// Copy, so a block that mutates or reuses its render buffer can never change
	// lines that are already cached.
	lines := make([]string, gap, gap+len(body))
	lines = append(lines, body...)
	entry := &rendered{key: key, lines: lines}
	v.cache[key] = entry
	v.pushNewest(entry)
	v.prune()
	return lines
}

// touch marks an entry as the most recently drawn one.
func (v *Viewport) touch(entry *rendered) {
	if v.newest == entry {
		return
	}
	v.unlink(entry)
	v.pushNewest(entry)
}

func (v *Viewport) unlink(entry *rendered) {
	if entry.prev != nil {
		entry.prev.next = entry.next
	} else {
		v.newest = entry.next
	}
	if entry.next != nil {
		entry.next.prev = entry.prev
	} else {
		v.oldest = entry.prev
	}
	entry.prev, entry.next = nil, nil
}

func (v *Viewport) pushNewest(entry *rendered) {
	entry.prev, entry.next = nil, v.newest
	if v.newest != nil {
		v.newest.prev = entry
	}
	v.newest = entry
	if v.oldest == nil {
		v.oldest = entry
	}
}

// evictOldest drops the least recently drawn render in O(1).
func (v *Viewport) evictOldest() bool {
	entry := v.oldest
	if entry == nil {
		return false
	}
	v.unlink(entry)
	delete(v.cache, entry.key)
	v.stats.Evictions++
	return true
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

// prune evicts least recently drawn renders until the cache fits its limit. It
// never scans or sorts the cache: deleting the tail is O(1), so each insertion
// pays for at most a constant number of evictions. A shrinking window may evict
// a batch once, because the entry limit is tied to the height.
func (v *Viewport) prune() {
	limit := v.cacheLimit()
	if len(v.cache) <= limit {
		return
	}
	v.stats.Prunes++
	for len(v.cache) > limit {
		if !v.evictOldest() {
			return
		}
	}
}

// scratch returns the reusable row window storage, growing it only when the
// window gets taller. Draw replaces v.rows every frame, so sharing the backing
// array between frames is safe and avoids a window-sized allocation per frame.
func (v *Viewport) scratch() []row {
	if cap(v.rowBuf) < v.height {
		v.rowBuf = make([]row, v.height)
	}
	return v.rowBuf[:v.height]
}

func (v *Viewport) Draw(scr ui.Screen, area ui.Rect, blocks []Block, ctx Context) {
	v.blocks, v.ctx, v.height = blocks, ctx, area.Dy()
	v.resolveSelection()
	v.rows = v.window()
	v.prune()
	highlight := v.ctx.Highlight
	for i, r := range v.rows {
		text := r.text
		// Highlight works on the rendered line (ANSI intact) so the block's own
		// styling survives; line is zero-based inside Block.Render's result and
		// separator rows are never passed. Cached lines are immutable.
		if highlight != nil && r.block != nil && r.body >= 0 {
			text = highlight(r.block, r.body, text)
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

// fromBottom fills the window from its end. Rows are written bottom-up into the
// shared scratch storage and reversed once, so no block-sized chunk or prepend
// allocation is needed per frame.
func (v *Viewport) fromBottom() []row {
	buf := v.scratch()
	n := 0
	for i := len(v.blocks) - 1; i >= 0 && n < v.height; i-- {
		lines := v.lines(i)
		gap := v.gap(i)
		start := max(len(lines)-(v.height-n), 0)
		for j := len(lines) - 1; j >= start; j-- {
			buf[n] = v.row(i, gap, j, lines[j])
			n++
		}
	}
	for a, b := 0, n-1; a < b; a, b = a+1, b-1 {
		buf[a], buf[b] = buf[b], buf[a]
	}
	v.more = false
	if n > 0 {
		v.setAnchor(buf[0].index, buf[0].line)
	}
	return buf[:n]
}

// fromTop fills the window downward from the anchor. When the anchor leaves less
// than a screenful below it, prior lines are prepended instead of jumping into
// following mode: a resize or a commit must not move an anchored reader.
func (v *Viewport) fromTop() []row {
	i, line := v.resolveTop()
	i0, l0 := i, line
	buf := v.scratch()
	n := 0
	filledMidBlock := false
	for n < v.height && i < len(v.blocks) {
		lines := v.lines(i)
		if line >= len(lines) {
			line = 0
			i++
			continue
		}
		gap := v.gap(i)
		for ; line < len(lines) && n < v.height; line++ {
			buf[n] = v.row(i, gap, line, lines[line])
			n++
		}
		if line < len(lines) {
			filledMidBlock = true
			break
		}
		i++
		line = 0
	}
	if n == v.height {
		v.more = filledMidBlock || i < len(v.blocks)
		if n > 0 {
			v.setAnchor(buf[0].index, buf[0].line)
		}
		return buf[:n]
	}
	v.more = false
	// Move the rows below the anchor to the end of the window, then fill the
	// space above them backwards. Both steps reuse the same scratch storage.
	need := v.height - n
	copy(buf[need:], buf[:n])
	pos := v.fillAbove(i0, l0, buf, need)
	if pos < v.height {
		v.setAnchor(buf[pos].index, buf[pos].line)
	}
	return buf[pos:v.height]
}

// fillAbove prepends up to start lines above the anchor, writing backwards into
// buf so no temporary row slice is needed. It returns the offset where the
// window starts. Measurement is bounded.
func (v *Viewport) fillAbove(i, line int, buf []row, start int) int {
	need := start
	budget := v.measureBudget()
	pos := start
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
		for j := line - 1; j >= line-take; j-- {
			pos--
			buf[pos] = v.row(i, gap, j, lines[j])
		}
		line -= take
		need -= take
	}
	return pos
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
		(*budget)--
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
		(*budget)--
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
