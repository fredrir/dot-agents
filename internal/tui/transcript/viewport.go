package transcript

import (
	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/ui"
)

const (
	minCacheEntries = 64
	minMeasureBudget = 128
)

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

type rendered struct {
	key        cacheKey
	lines      []string
	prev, next *rendered
}

type CacheStats struct {
	Hits      int
	Misses    int
	Prunes    int
	Evictions int
}

type anchor struct {
	block  Block
	before Block
	index  int
	line   int
}

type row struct {
	text  string
	block Block
	index int
	line  int
	body  int
}

type Viewport struct {
	cache  map[cacheKey]*rendered
	newest *rendered
	oldest *rendered
	stats  CacheStats
	follow bool
	top    anchor
	rows   []row
	rowBuf []row
	more   bool

	blocks []Block
	ctx    Context
	height int

	generation uint64

	sel      Block
	selIndex int
}

func NewViewport() *Viewport {
	return &Viewport{cache: map[cacheKey]*rendered{}, follow: true}
}

func (v *Viewport) Following() bool { return v.follow }

func (v *Viewport) More() bool { return v.more }

func (v *Viewport) Bottom() { v.follow = true }

func (v *Viewport) Home() {
	v.follow = false
	if len(v.blocks) == 0 {
		v.top = anchor{}
		return
	}
	v.setAnchor(0, 0)
}

func (v *Viewport) Reset() {
	v.cache, v.newest, v.oldest, v.stats = map[cacheKey]*rendered{}, nil, nil, CacheStats{}
	v.follow, v.top, v.rows, v.more = true, anchor{}, nil, false
	v.sel, v.selIndex = nil, 0
	v.generation++
}

func (v *Viewport) Generation() uint64 { return v.generation }

func (v *Viewport) Animated(blocks []Block) bool {
	for _, block := range blocks {
		if block.Animated() {
			return true
		}
	}
	return false
}

func (v *Viewport) CacheSize() int { return len(v.cache) }

func (v *Viewport) CacheLimit() int { return v.cacheLimit() }

func (v *Viewport) Stats() CacheStats { return v.stats }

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
	lines := make([]string, gap, gap+len(body))
	lines = append(lines, body...)
	entry := &rendered{key: key, lines: lines}
	v.cache[key] = entry
	v.pushNewest(entry)
	v.prune()
	return lines
}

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

func (v *Viewport) cacheLimit() int { return max(4*v.height, minCacheEntries) }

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
	need := v.height - n
	copy(buf[need:], buf[:n])
	pos := v.fillAbove(i0, l0, buf, need)
	if pos < v.height {
		v.setAnchor(buf[pos].index, buf[pos].line)
	}
	return buf[pos:v.height]
}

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

func (v *Viewport) rememberBefore() {
	if v.top.index > 0 && v.top.index <= len(v.blocks) {
		v.top.before = v.blocks[v.top.index-1]
	} else {
		v.top.before = nil
	}
}

func (v *Viewport) Scroll(delta int) {
	if len(v.blocks) == 0 || delta == 0 || v.height <= 0 {
		return
	}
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

func (v *Viewport) At(y int) Block {
	if y < 0 || y >= len(v.rows) {
		return nil
	}
	return v.rows[y].block
}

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

func (v *Viewport) Selected() Block { return v.sel }

func (v *Viewport) SelectedIndex() int { return v.BlockIndex(v.sel) }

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

func (v *Viewport) ClearSelection() {
	v.sel = nil
}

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

func (v *Viewport) Visible(block Block) bool {
	index := v.BlockIndex(block)
	return index >= 0 && v.visible(index)
}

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
