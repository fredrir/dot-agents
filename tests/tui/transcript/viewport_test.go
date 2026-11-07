package transcript_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/theme"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
	"github.com/fredrir/dot-agents/internal/tui/ui"
)

// vpContext builds a stable rendering context. Tests that count renders must reuse
// the same value (theme pointer included) or every draw invalidates the cache.
func vpContext(width int) transcript.Context {
	t := theme.New(true)
	return transcript.Context{
		Width: width, Theme: t, Markdown: markdown.New(t), Now: time.Unix(1_700_000_000, 0),
	}
}

func vpUsers(n int) []transcript.Block {
	blocks := make([]transcript.Block, n)
	for i := range blocks {
		blocks[i] = &transcript.User{Text: fmt.Sprintf("message %d", i)}
	}
	return blocks
}

// vpFake is a block with no rendering logic, so tests can count Render calls and
// mutate output the way streaming or tool completion would.
type vpFake struct {
	lines    []string
	version  uint64
	animated bool
	compact  bool
	renders  int
}

func (b *vpFake) Render(transcript.Context) []string { b.renders++; return b.lines }
func (b *vpFake) Version() uint64                    { return b.version }
func (b *vpFake) Animated() bool                     { return b.animated }
func (b *vpFake) Compact() bool                      { return b.compact }

// vpCompact makes n single-line blocks labelled b0..b{n-1} with no gap rows.
func vpCompact(n int) []transcript.Block {
	blocks := make([]transcript.Block, n)
	for i := range blocks {
		blocks[i] = &vpFake{lines: []string{fmt.Sprintf("b%d", i)}, compact: true}
	}
	return blocks
}

func vpRenders(blocks []transcript.Block) int {
	total := 0
	for _, block := range blocks {
		if fake, ok := block.(*vpFake); ok {
			total += fake.renders
		}
	}
	return total
}

func vpRender(v *transcript.Viewport, blocks []transcript.Block, width, height int, ctx transcript.Context) string {
	canvas := lipgloss.NewCanvas(width, height)
	v.Draw(canvas, ui.Area(0, 0, width, height), blocks, ctx)
	return canvas.Render()
}

func vpSplit(rendered string, height int) []string {
	lines := strings.Split(ansi.Strip(rendered), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	return lines[:height]
}

func vpDraw(v *transcript.Viewport, blocks []transcript.Block, width, height int, ctx transcript.Context) []string {
	return vpSplit(vpRender(v, blocks, width, height, ctx), height)
}

// vpDrawLegacy keeps the original helper shape used by the pre-existing tests.
func vpDrawLegacy(v *transcript.Viewport, blocks []transcript.Block, height int) []string {
	return vpDraw(v, blocks, 40, height, vpContext(40))
}

func TestFollowShowsTheNewestBlocks(t *testing.T) {
	v := transcript.NewViewport()
	lines := vpDrawLegacy(v, vpUsers(20), 5)
	require.Equal(t, "▍ message 19", strings.TrimSpace(lines[4]))
	require.False(t, v.More())
}

func TestFollowSticksToTheBottomWhileContentStreams(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(10)
	vpDraw(v, blocks, 40, 4, ctx)
	for i := 10; i < 14; i++ {
		blocks = append(blocks, &vpFake{lines: []string{fmt.Sprintf("b%d", i)}, compact: true})
		lines := vpDraw(v, blocks, 40, 4, ctx)
		require.Equal(t, fmt.Sprintf("b%d", i), strings.TrimSpace(lines[3]))
	}
	require.True(t, v.Following())
}

func TestShortContentStartsAtTheTop(t *testing.T) {
	lines := vpDrawLegacy(transcript.NewViewport(), vpUsers(2), 10)
	require.Equal(t, "▍ message 0", strings.TrimSpace(lines[0]))
}

func TestPagingShortContentKeepsFollowing(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(3)
	vpDraw(v, blocks, 40, 10, ctx)
	v.Scroll(-1)
	v.Page(1)
	lines := vpDraw(v, blocks, 40, 10, ctx)
	require.True(t, v.Following(), "nothing can scroll, so following stays on")
	require.Equal(t, "b0", strings.TrimSpace(lines[0]))
	require.False(t, v.More())
}

func TestPageUpMovesAWindowAndPageDownReturnsToFollow(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpUsers(20)
	before := vpDraw(v, blocks, 40, 10, ctx)
	v.Page(-1)
	after := vpDraw(v, blocks, 40, 10, ctx)
	require.True(t, v.More())
	require.False(t, v.Following())
	require.Equal(t, before[0], after[8], "paging up by height-2 keeps two lines of overlap")
	v.Page(1)
	v.Page(1)
	vpDraw(v, blocks, 40, 10, ctx)
	require.True(t, v.Following())
}

func TestScrollStopsAtTheTop(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpUsers(20)
	vpDraw(v, blocks, 40, 6, ctx)
	v.Scroll(-1000)
	lines := vpDraw(v, blocks, 40, 6, ctx)
	require.Equal(t, "▍ message 0", strings.TrimSpace(lines[0]))
	require.False(t, v.Following())
}

func TestAtMapsRowsToBlocks(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpUsers(3)
	vpDraw(v, blocks, 40, 10, ctx)
	require.Same(t, blocks[0], v.At(0))
	require.Nil(t, v.At(1), "separator rows belong to no block")
	require.Same(t, blocks[1], v.At(2))
}

func TestBlocksInsertedAboveKeepTheAnchoredWindow(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(60)
	vpDraw(v, blocks, 40, 10, ctx)
	v.Page(-1)
	before := vpDraw(v, blocks, 40, 10, ctx)
	top, line := v.Top()
	require.Same(t, blocks[42], top)
	require.Equal(t, 0, line)
	require.False(t, v.Following())

	grown := append(append([]transcript.Block{}, vpCompact(5)...), blocks...)
	after := vpDraw(v, grown, 40, 10, ctx)
	require.Equal(t, before, after, "inserting history above must not move the window")
	top, _ = v.Top()
	require.Same(t, blocks[42], top)
	require.Equal(t, 47, v.BlockIndex(blocks[42]))
	require.False(t, v.Following())
}

func TestAppendBelowKeepsTheAnchoredWindow(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(60)
	vpDraw(v, blocks, 40, 10, ctx)
	v.Page(-1)
	before := vpDraw(v, blocks, 40, 10, ctx)

	grown := append(append([]transcript.Block{}, blocks...), vpCompact(10)...)
	after := vpDraw(v, grown, 40, 10, ctx)
	require.Equal(t, before, after)
	require.False(t, v.Following())
	require.True(t, v.More())
}

func TestStreamingUpdateOfTheAnchorKeepsItsIdentity(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(60)
	vpDraw(v, blocks, 40, 10, ctx)
	v.Page(-1)
	before := vpDraw(v, blocks, 40, 10, ctx)

	streaming := blocks[42].(*vpFake)
	streaming.lines = append(streaming.lines, "b42 grew")
	streaming.version++
	after := vpDraw(v, blocks, 40, 10, ctx)
	require.Equal(t, before[0], after[0], "the anchored block's first line stays at the top")
	require.Equal(t, "b42 grew", after[1])
	top, line := v.Top()
	require.Same(t, streaming, top)
	require.Equal(t, 0, line)
	require.False(t, v.Following())
}

func TestCommitReplacingABlockKeepsTheWindow(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(60)
	vpDraw(v, blocks, 40, 10, ctx)
	v.Page(-1)
	before := vpDraw(v, blocks, 40, 10, ctx)

	// A streamed live block is replaced by a committed block in the same slot
	// (Feed.dropLive + Commit), so the identity changes but the content does not.
	committed := &vpFake{lines: []string{"b42"}, compact: true}
	replaced := append([]transcript.Block{}, blocks...)
	replaced[42] = committed
	after := vpDraw(v, replaced, 40, 10, ctx)
	require.Equal(t, before, after, "a message commit must not move a scrolled window")
	top, line := v.Top()
	require.Same(t, committed, top)
	require.Equal(t, 0, line)
	require.False(t, v.Following())
}

func TestAnchorFallbackWhenBlockDisappears(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(60)
	vpDraw(v, blocks, 40, 10, ctx)
	v.Page(-1)
	vpDraw(v, blocks, 40, 10, ctx)

	removed := append([]transcript.Block{}, blocks[:42]...)
	removed = append(removed, blocks[43:]...)
	lines := vpDraw(v, removed, 40, 10, ctx)
	require.Equal(t, "b43", strings.TrimSpace(lines[0]), "falls back to the successor of the nearest prior block")
	top, _ := v.Top()
	require.Same(t, blocks[43], top)
	require.False(t, v.Following())
}

func TestAnchorFallbackWhenEverythingBelowDisappears(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(60)
	vpDraw(v, blocks, 40, 10, ctx)
	v.Page(-1)
	vpDraw(v, blocks, 40, 10, ctx)
	require.Same(t, blocks[42], mustTop(t, v))
	require.False(t, v.Following())

	// The anchor and every block after it vanish (e.g. an interrupted turn being
	// dropped). The prior block's tail fills the window without following.
	removed := append([]transcript.Block{}, blocks[:42]...)
	lines := vpDraw(v, removed, 40, 10, ctx)
	require.Equal(t, "b32", strings.TrimSpace(lines[0]))
	require.Equal(t, "b41", strings.TrimSpace(lines[9]))
	require.False(t, v.Following())
}

func mustTop(t *testing.T, v *transcript.Viewport) transcript.Block {
	t.Helper()
	block, _ := v.Top()
	return block
}

func TestResizeKeepsTheAnchorAndDoesNotJumpToBottom(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(60)
	vpDraw(v, blocks, 40, 10, ctx)
	v.Page(-1)
	vpDraw(v, blocks, 40, 10, ctx)

	for _, size := range [][2]int{{40, 14}, {30, 6}, {52, 10}} {
		vpDraw(v, blocks, size[0], size[1], ctx)
		require.False(t, v.Following(), "resize must not resume following")
		require.Same(t, blocks[42], mustTop(t, v))
	}

	// A window taller than the remaining history fills upward instead of jumping.
	lines := vpDraw(v, blocks, 40, 100, ctx)
	require.False(t, v.Following())
	require.Same(t, blocks[0], mustTop(t, v))
	require.Equal(t, "b0", strings.TrimSpace(lines[0]))
}

func TestWidthChangeKeepsTheAnchorWithRewrappedContent(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := make([]transcript.Block, 30)
	for i := range blocks {
		blocks[i] = &transcript.User{Text: strings.Repeat(fmt.Sprintf("m%d ", i), 8)}
	}
	vpDraw(v, blocks, 40, 12, ctx)
	v.Page(-1)
	vpDraw(v, blocks, 40, 12, ctx)
	top := mustTop(t, v)
	require.NotNil(t, top)

	narrow := ctx
	narrow.Width = 20
	vpDraw(v, blocks, 20, 12, narrow)
	require.False(t, v.Following())
	require.Same(t, top, mustTop(t, v), "re-wrapping must not move the anchored block")
}

func TestThemeToggleKeepsTheAnchor(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(60)
	vpDraw(v, blocks, 40, 10, ctx)
	v.Page(-1)
	before := vpDraw(v, blocks, 40, 10, ctx)

	dark := theme.New(false)
	themed := transcript.Context{
		Width: 40, Theme: dark, Markdown: markdown.New(dark), Now: ctx.Now,
	}
	after := vpDraw(v, blocks, 40, 10, themed)
	require.Equal(t, before, after)
	require.False(t, v.Following())
	require.Same(t, blocks[42], mustTop(t, v))
}

func TestCompactToggleKeepsTheAnchorBlockAndDoesNotFollow(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := make([]transcript.Block, 40)
	for i := range blocks {
		blocks[i] = &vpFake{lines: []string{fmt.Sprintf("b%d", i)}}
	}
	vpDraw(v, blocks, 40, 10, ctx)
	v.Page(-1)
	vpDraw(v, blocks, 40, 10, ctx)
	top := mustTop(t, v)

	compact := ctx
	compact.Compact = true
	vpDraw(v, blocks, 40, 10, compact)
	require.False(t, v.Following(), "a display toggle must keep anchored mode")
	require.True(t, v.Visible(top), "the anchored block stays visible after compact mode changes")

	// Switching back keeps anchored mode too.
	last := vpRender(v, blocks, 40, 10, ctx)
	require.NotEmpty(t, last)
	require.False(t, v.Following())
}

func TestExpandedOverrideSurvivesStreamingResizeAndGlobalToggle(t *testing.T) {
	ctx := vpContext(40)
	open := true
	thinking := &transcript.Thinking{Text: "because", Open: &open}
	blocks := []transcript.Block{thinking}
	v := transcript.NewViewport()
	vpDraw(v, blocks, 40, 6, ctx)
	require.Same(t, thinking, v.At(0))
	require.Same(t, thinking, v.At(1), "expanded override is honoured")

	thinking.Append(" and more")
	vpDraw(v, blocks, 40, 6, ctx)

	resized := ctx
	resized.Width, resized.Thinking = 20, false
	vpDraw(v, blocks, 20, 6, resized)
	require.Same(t, thinking, v.At(1), "override survives width and global toggle changes")
	require.NotNil(t, thinking.Open)
	require.True(t, *thinking.Open)

	// The reverse override (collapsed while the global default is expanded) also sticks.
	collapsed := false
	closed := &transcript.Thinking{Text: "hidden", Open: &collapsed}
	blocks = []transcript.Block{closed}
	v = transcript.NewViewport()
	vpDraw(v, blocks, 40, 6, ctx)
	require.Same(t, closed, v.At(0))
	require.Nil(t, v.At(1), "collapsed override is honoured over a global expansion")
}

func TestToolCompletionKeepsTheScrolledWindow(t *testing.T) {
	ctx := vpContext(40)
	tool := &vpFake{lines: []string{"⠋ tool", "output"}, animated: true, compact: true}
	for i := 0; i < 300; i++ {
		tool.lines = append(tool.lines, fmt.Sprintf("line %d", i))
	}
	blocks := append(vpCompact(20), tool)
	v := transcript.NewViewport()
	vpDraw(v, blocks, 40, 10, ctx)
	v.Page(-1)
	before := vpDraw(v, blocks, 40, 10, ctx)
	_, beforeLine := v.Top()
	require.Same(t, tool, mustTop(t, v))
	require.False(t, v.Following())

	// Finish: header changes, spinner stops, block version bumps.
	tool.lines[0] = "✓ tool"
	tool.animated = false
	tool.version++
	after := vpDraw(v, blocks, 40, 10, ctx)
	require.Equal(t, before, after, "the visible body lines stay put")
	top, line := v.Top()
	require.Same(t, tool, top)
	require.Equal(t, beforeLine, line)
	require.False(t, v.Following())
}

func TestMoreIndicatorTracksContentBelow(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(60)
	vpDraw(v, blocks, 40, 10, ctx)
	require.False(t, v.More())

	v.Scroll(-1)
	lines := vpDraw(v, blocks, 40, 10, ctx)
	require.True(t, v.More())
	require.False(t, v.Following())
	require.Equal(t, "b49", strings.TrimSpace(lines[0]))

	v.Bottom()
	vpDraw(v, blocks, 40, 10, ctx)
	require.False(t, v.More())

	v.Scroll(-1000)
	vpDraw(v, blocks, 40, 10, ctx)
	require.False(t, v.Following())
	require.True(t, v.More())

	v.Scroll(1000)
	vpDraw(v, blocks, 40, 10, ctx)
	require.True(t, v.Following(), "scrolling to the end resumes following")
	require.False(t, v.More())
}

func TestHomeAndBottom(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(40)
	vpDraw(v, blocks, 40, 10, ctx)
	v.Home()
	require.False(t, v.Following())
	lines := vpDraw(v, blocks, 40, 10, ctx)
	require.Equal(t, "b0", strings.TrimSpace(lines[0]))
	require.True(t, v.More())

	v.Bottom()
	vpDraw(v, blocks, 40, 10, ctx)
	require.True(t, v.Following())
	require.False(t, v.More())
}

func TestSelectionNavigationClampsAndReveals(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(60)
	vpDraw(v, blocks, 40, 10, ctx)
	require.Same(t, blocks[50], mustTop(t, v))

	require.Nil(t, v.Selected())
	require.Equal(t, -1, v.SelectedIndex())

	v.MoveSelection(-1)
	require.Same(t, blocks[59], v.Selected())
	require.Equal(t, 59, v.SelectedIndex())
	require.Same(t, blocks[50], mustTop(t, v), "selecting inside the window does not scroll")

	v.MoveSelection(-5)
	require.Equal(t, 54, v.SelectedIndex())
	vpDraw(v, blocks, 40, 10, ctx)
	require.Same(t, blocks[50], mustTop(t, v))
	require.True(t, v.Following())

	v.MoveSelection(-100)
	require.Equal(t, 0, v.SelectedIndex())
	require.Same(t, blocks[0], v.Selected())
	lines := vpDraw(v, blocks, 40, 10, ctx)
	require.Equal(t, "b0", strings.TrimSpace(lines[0]))
	require.False(t, v.Following())

	v.MoveSelection(1000)
	require.Equal(t, 59, v.SelectedIndex())
	lines = vpDraw(v, blocks, 40, 10, ctx)
	require.Equal(t, "b59", strings.TrimSpace(lines[9]), "moving down reveals the selected block")
	require.False(t, v.Following(), "selection scrolling does not resume following")

	v.MoveSelection(1000)
	require.Equal(t, 59, v.SelectedIndex(), "selection clamps at the end")
	v.MoveSelection(-1000)
	require.Equal(t, 0, v.SelectedIndex(), "selection clamps at the start")

	v.ClearSelection()
	require.Nil(t, v.Selected())
	require.Equal(t, -1, v.SelectedIndex())
}

func TestSelectDoesNotScrollButMovingOffscreenDoes(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(60)
	vpDraw(v, blocks, 40, 10, ctx)
	require.True(t, v.Following())

	v.Select(blocks[0])
	require.Same(t, blocks[0], v.Selected())
	vpDraw(v, blocks, 40, 10, ctx)
	require.True(t, v.Following())
	require.Same(t, blocks[50], mustTop(t, v), "Select alone leaves the window alone")

	v.MoveSelection(-1) // clamped at 0, but now revealed because it is off-screen
	require.Equal(t, 0, v.SelectedIndex())
	vpDraw(v, blocks, 40, 10, ctx)
	require.False(t, v.Following())
	require.Same(t, blocks[0], mustTop(t, v))
}

func TestSelectAtMapsRowsAndIgnoresSeparators(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := make([]transcript.Block, 20)
	for i := range blocks {
		blocks[i] = &vpFake{lines: []string{fmt.Sprintf("b%d", i)}}
	}
	vpDraw(v, blocks, 40, 10, ctx)
	v.Select(blocks[15])
	require.Nil(t, v.SelectAt(0), "separator rows select nothing")
	require.Same(t, blocks[15], v.Selected(), "a separator click keeps the existing selection")
	require.Same(t, blocks[16], v.SelectAt(3))
	require.Same(t, blocks[16], v.Selected())
}

func TestSelectionSurvivesStreamingResizeAndReplacement(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(40)
	vpDraw(v, blocks, 40, 10, ctx)
	selected := blocks[10]
	v.Select(selected)
	require.Equal(t, 10, v.SelectedIndex())
	vpDraw(v, blocks, 40, 10, ctx)

	streamed := selected.(*vpFake)
	streamed.lines = append(streamed.lines, "more")
	streamed.version++
	vpDraw(v, blocks, 40, 10, ctx)
	require.Same(t, selected, v.Selected())
	require.Equal(t, 10, v.SelectedIndex())

	grown := append(append([]transcript.Block{}, blocks...), vpCompact(5)...)
	vpDraw(v, grown, 40, 14, ctx)
	require.Same(t, selected, v.Selected())
	require.Equal(t, 10, v.SelectedIndex())

	// Live -> committed replaces the block; selection falls back to the same slot.
	replacement := &vpFake{lines: []string{"b10"}, compact: true}
	replaced := append([]transcript.Block{}, blocks...)
	replaced[10] = replacement
	vpDraw(v, replaced, 40, 10, ctx)
	require.Same(t, replacement, v.Selected())
	require.Equal(t, 10, v.SelectedIndex())
}

func TestRevealSelectionAfterResize(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(60)
	vpDraw(v, blocks, 40, 10, ctx)
	require.True(t, v.Following())

	// Selection may sit off-screen until explicitly revealed (e.g. after a resize).
	v.Select(blocks[0])
	require.Equal(t, 0, v.SelectedIndex())
	require.Same(t, blocks[50], mustTop(t, v))

	v.RevealSelection()
	lines := vpDraw(v, blocks, 40, 10, ctx)
	require.Equal(t, "b0", strings.TrimSpace(lines[0]))
	require.False(t, v.Following())

	v.Select(blocks[59])
	v.RevealSelection()
	lines = vpDraw(v, blocks, 40, 10, ctx)
	require.Equal(t, "b59", strings.TrimSpace(lines[9]))
	require.False(t, v.Following())
}

func TestHighlightIsAppliedPerDrawWithoutMutatingTheCache(t *testing.T) {
	ctx := vpContext(40)
	blocks := []transcript.Block{
		&vpFake{lines: []string{"\x1b[31mone match\x1b[0m", "two"}, compact: true},
		&vpFake{lines: []string{"three match", "four"}, compact: true},
	}
	v := transcript.NewViewport()
	plainRaw := vpRender(v, blocks, 40, 4, ctx)
	plain := vpSplit(plainRaw, 4)

	type call struct {
		block transcript.Block
		line  int
		text  string
	}
	var calls []call
	highlighted := ctx
	highlighted.Highlight = func(block transcript.Block, line int, text string) string {
		calls = append(calls, call{block: block, line: line, text: text})
		return strings.ReplaceAll(text, "match", "\x1b[7mmatch\x1b[0m")
	}
	raw := vpRender(v, blocks, 40, 4, highlighted)
	require.Contains(t, raw, "\x1b[7m", "the highlight style reaches the screen")
	require.Equal(t, plain, vpSplit(raw, 4), "highlighting does not change visible text")

	require.Len(t, calls, 4, "every visible body row is highlighted, separators are not")
	require.Equal(t, []int{0, 1, 0, 1}, []int{calls[0].line, calls[1].line, calls[2].line, calls[3].line})
	require.Same(t, blocks[0], calls[0].block)
	require.Same(t, blocks[1], calls[2].block)
	require.Contains(t, calls[0].text, "\x1b[31m")

	plainLines, rawLines := strings.Split(plainRaw, "\n"), strings.Split(raw, "\n")
	for i := range plainLines {
		require.Equal(t, ansi.StringWidth(plainLines[i]), ansi.StringWidth(rawLines[i]), "highlighting preserves width")
	}

	// Turning highlighting off draws the untouched cached lines again.
	again := vpSplit(vpRender(v, blocks, 40, 4, ctx), 4)
	require.Equal(t, plain, again)
	require.NotContains(t, vpRender(v, blocks, 40, 4, ctx), "\x1b[7m")
}

func TestHighlightSkipsGapRowsAndReportsBlockLineIndexes(t *testing.T) {
	ctx := vpContext(40)
	blocks := []transcript.Block{
		&vpFake{lines: []string{"first"}},
		&vpFake{lines: []string{"second"}},
	}
	var calls []struct {
		block transcript.Block
		line  int
	}
	ctx.Highlight = func(block transcript.Block, line int, text string) string {
		calls = append(calls, struct {
			block transcript.Block
			line  int
		}{block, line})
		return text
	}
	v := transcript.NewViewport()
	vpDraw(v, blocks, 40, 4, ctx)
	require.Len(t, calls, 2, "gap rows belong to no block and are not highlighted")
	require.Same(t, blocks[0], calls[0].block)
	require.Equal(t, 0, calls[0].line)
	require.Same(t, blocks[1], calls[1].block)
	require.Equal(t, 0, calls[1].line)
}

func TestOnlyVisibleBlocksRender(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(500)
	vpDraw(v, blocks, 40, 10, ctx)
	require.LessOrEqual(t, vpRenders(blocks), 12, "a screenful renders only blocks near the bottom")
	require.Zero(t, blocks[0].(*vpFake).renders, "off-screen history is never rendered")

	total := vpRenders(blocks)
	vpDraw(v, blocks, 40, 10, ctx)
	require.Equal(t, total, vpRenders(blocks), "unchanged blocks come from the cache")

	v.Scroll(-3)
	vpDraw(v, blocks, 40, 10, ctx)
	require.LessOrEqual(t, vpRenders(blocks)-total, 13, "scrolling renders only the newly exposed blocks")
}

func TestHugeExpandedBlockOnlyRendersOnce(t *testing.T) {
	ctx := vpContext(40)
	lines := make([]string, 10_000)
	for i := range lines {
		lines[i] = fmt.Sprintf("output %d", i)
	}
	huge := &vpFake{lines: lines, compact: true}
	v := transcript.NewViewport()
	vpDraw(v, []transcript.Block{huge}, 40, 30, ctx)
	require.Equal(t, 1, huge.renders)

	for i := 0; i < 20; i++ {
		v.Scroll(-37)
		vpDraw(v, []transcript.Block{huge}, 40, 30, ctx)
	}
	require.Equal(t, 1, huge.renders, "scrolling inside a cached block renders nothing")

	v.Scroll(-10_000)
	linesDrawn := vpDraw(v, []transcript.Block{huge}, 40, 30, ctx)
	require.Equal(t, "output 0", strings.TrimSpace(linesDrawn[0]))
	require.Equal(t, 1, huge.renders)
}

func TestHugeOutputAmongDeepHistoryStaysCheap(t *testing.T) {
	ctx := vpContext(40)
	huge := &vpFake{compact: true}
	for i := 0; i < 10_000; i++ {
		huge.lines = append(huge.lines, fmt.Sprintf("line %d", i))
	}
	blocks := append(vpCompact(500), huge)
	v := transcript.NewViewport()
	lines := vpDraw(v, blocks, 40, 20, ctx)
	require.Equal(t, 1, huge.renders, "the huge tail renders once, not per frame")
	require.LessOrEqual(t, vpRenders(blocks), 22, "history above the window is not rendered")
	require.Zero(t, blocks[0].(*vpFake).renders)
	require.Equal(t, "line 9999", strings.TrimSpace(lines[19]))

	for i := 0; i < 10; i++ {
		v.Scroll(-97)
		vpDraw(v, blocks, 40, 20, ctx)
	}
	require.Equal(t, 1, huge.renders, "scrolling keeps using the cached huge block")
}

func TestDeepHistoryStaysBoundedPerFrame(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(2_000)
	const height = 20

	vpDraw(v, blocks, 40, height, ctx)
	total := vpRenders(blocks)
	require.LessOrEqual(t, total, height+2, "first frame renders one screenful")

	for i := 0; i < 5; i++ {
		before := vpRenders(blocks)
		v.Page(-1)
		vpDraw(v, blocks, 40, height, ctx)
		require.LessOrEqual(t, vpRenders(blocks)-before, height+4, "a page renders at most about a screenful")
		require.False(t, v.Following())
		require.True(t, v.More())
	}
	require.LessOrEqual(t, vpRenders(blocks), 6*(height+4), "deep history is never rendered eagerly")
}

func TestCacheIsBounded(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	blocks := vpCompact(300)
	vpDraw(v, blocks, 40, 5, ctx)
	for i := 0; i < 200; i++ {
		v.Scroll(-1)
		vpDraw(v, blocks, 40, 5, ctx)
		require.LessOrEqual(t, v.CacheSize(), 64, "cache evicts least recently drawn blocks")
	}
}

func TestCacheKeyInvalidatesOnVersionCompactThemeAndAnimationOnly(t *testing.T) {
	ctx := vpContext(40)
	v := transcript.NewViewport()
	block := &vpFake{lines: []string{"b"}}
	blocks := []transcript.Block{block}

	vpDraw(v, blocks, 40, 4, ctx)
	require.Equal(t, 1, block.renders)

	// A non-animated block ignores the frame counter.
	frame := ctx
	frame.Frame = 3
	vpDraw(v, blocks, 40, 4, frame)
	require.Equal(t, 1, block.renders)

	block.version++
	vpDraw(v, blocks, 40, 4, ctx)
	require.Equal(t, 2, block.renders, "version changes invalidate the cache")

	compact := ctx
	compact.Compact = true
	vpDraw(v, blocks, 40, 4, compact)
	require.Equal(t, 3, block.renders, "compact mode changes invalidate the cache")

	other := vpContext(40)
	vpDraw(v, blocks, 40, 4, other)
	require.Equal(t, 4, block.renders, "theme changes invalidate the cache")

	animated := &vpFake{lines: []string{"spin"}, animated: true}
	vpDraw(v, []transcript.Block{animated}, 40, 4, ctx)
	require.Equal(t, 1, animated.renders)
	frameCtx := ctx
	frameCtx.Frame = 2
	vpDraw(v, []transcript.Block{animated}, 40, 4, frameCtx)
	require.Equal(t, 2, animated.renders, "animated blocks re-render each frame")
}

func TestDrawWithNoBlocks(t *testing.T) {
	v := transcript.NewViewport()
	lines := vpDraw(v, nil, 40, 5, vpContext(40))
	require.Equal(t, []string{"", "", "", "", ""}, lines)
	require.False(t, v.More())
	require.Nil(t, v.At(0))
	require.Nil(t, v.Selected())
}
