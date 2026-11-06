package transcript

import (
	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/ui"
)

type cacheKey struct {
	width    int
	version  uint64
	thinking bool
	tools    bool
	gap      int
	frame    int
	theme    *theme.Theme
}

type rendered struct {
	key   cacheKey
	lines []string
}

type anchor struct {
	index int
	line  int
}

type row struct {
	text  string
	block Block
}

// Viewport draws only the visible window of blocks. Its position is an anchor into the
// blocks, so blocks above or below the window are never rendered just to scroll.
type Viewport struct {
	cache  map[Block]*rendered
	follow bool
	top    anchor
	rows   []row
	more   bool

	blocks []Block
	ctx    Context
	height int
}

func NewViewport() *Viewport { return &Viewport{cache: map[Block]*rendered{}, follow: true} }

func (v *Viewport) Following() bool { return v.follow }

// More reports whether content sits below the window while scrolled up.
func (v *Viewport) More() bool { return v.more }

func (v *Viewport) Bottom() { v.follow = true }

// Reset forgets cached renders, for when the blocks are replaced wholesale.
func (v *Viewport) Reset() {
	v.cache = map[Block]*rendered{}
	v.follow, v.top = true, anchor{}
}

func (v *Viewport) Animated(blocks []Block) bool {
	for _, block := range blocks {
		if block.Animated() {
			return true
		}
	}
	return false
}

func (v *Viewport) gap(i int) int {
	if i > 0 && (!v.blocks[i].Compact() || !v.blocks[i-1].Compact()) {
		return 1
	}
	return 0
}

// row pairs a line with its block; separator lines belong to no block.
func (v *Viewport) row(i, line int, text string) row {
	if line < v.gap(i) {
		return row{text: text}
	}
	return row{text: text, block: v.blocks[i]}
}

func (v *Viewport) lines(i int) []string {
	block, gap := v.blocks[i], v.gap(i)
	key := cacheKey{
		width: v.ctx.Width, version: block.Version(), thinking: v.ctx.Thinking, tools: v.ctx.Tools,
		gap: gap, theme: v.ctx.Theme,
	}
	if block.Animated() {
		key.frame = v.ctx.Frame
	}
	if cached, ok := v.cache[block]; ok && cached.key == key {
		return cached.lines
	}
	body := block.Render(v.ctx)
	lines := make([]string, gap, gap+len(body))
	lines = append(lines, body...)
	v.cache[block] = &rendered{key: key, lines: lines}
	return lines
}

func (v *Viewport) Draw(scr ui.Screen, area ui.Rect, blocks []Block, ctx Context) {
	v.blocks, v.ctx, v.height = blocks, ctx, area.Dy()
	v.prune()
	v.rows = v.window()
	for i, r := range v.rows {
		ui.Line(scr, ui.Area(area.Min.X, area.Min.Y+i, area.Dx(), 1), r.text)
	}
}

func (v *Viewport) prune() {
	if len(v.cache) <= 2*len(v.blocks)+16 {
		return
	}
	live := make(map[Block]bool, len(v.blocks))
	for _, block := range v.blocks {
		live[block] = true
	}
	for block := range v.cache {
		if !live[block] {
			delete(v.cache, block)
		}
	}
}

func (v *Viewport) window() []row {
	if len(v.blocks) == 0 || v.height <= 0 {
		v.more = false
		return nil
	}
	if !v.follow {
		if rows, ok := v.fromTop(); ok {
			return rows
		}
		v.follow = true
	}
	v.more = false
	return v.fromBottom()
}

func (v *Viewport) fromBottom() []row {
	var rows []row
	for i := len(v.blocks) - 1; i >= 0 && len(rows) < v.height; i-- {
		lines := v.lines(i)
		start := max(len(lines)-(v.height-len(rows)), 0)
		chunk := make([]row, 0, len(lines)-start)
		for j := start; j < len(lines); j++ {
			chunk = append(chunk, v.row(i, j, lines[j]))
		}
		rows = append(chunk, rows...)
		v.top = anchor{index: i, line: start}
	}
	return rows
}

// fromTop fills the window from the anchor; it fails once the anchor reaches the bottom.
func (v *Viewport) fromTop() ([]row, bool) {
	v.top.index = min(v.top.index, len(v.blocks)-1)
	var rows []row
	for i := v.top.index; i < len(v.blocks) && len(rows) < v.height; i++ {
		lines := v.lines(i)
		start := 0
		if i == v.top.index {
			start = min(v.top.line, max(len(lines)-1, 0))
		}
		for j := start; j < len(lines); j++ {
			if len(rows) == v.height {
				v.more = true
				return rows, true
			}
			rows = append(rows, v.row(i, j, lines[j]))
		}
		if i < len(v.blocks)-1 && len(rows) == v.height {
			v.more = true
			return rows, true
		}
	}
	return nil, false
}

// Scroll moves the window by delta lines, negative is up.
func (v *Viewport) Scroll(delta int) {
	if len(v.blocks) == 0 || delta == 0 {
		return
	}
	v.follow = false
	top := v.top
	top.line += delta
	for top.line < 0 {
		if top.index == 0 {
			top.line = 0
			break
		}
		top.index--
		top.line += len(v.lines(top.index))
	}
	for top.index < len(v.blocks)-1 && top.line >= len(v.lines(top.index)) {
		top.line -= len(v.lines(top.index))
		top.index++
	}
	v.top = top
}

func (v *Viewport) Page(direction int) { v.Scroll(direction * max(v.height-2, 1)) }

// At reports the block drawn on a row of the last frame.
func (v *Viewport) At(y int) Block {
	if y < 0 || y >= len(v.rows) {
		return nil
	}
	return v.rows[y].block
}
