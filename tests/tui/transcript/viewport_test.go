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

func context(width int) transcript.Context {
	t := theme.New(true)
	return transcript.Context{Width: width, Theme: t, Markdown: markdown.New(t), Now: time.Now()}
}

func users(n int) []transcript.Block {
	blocks := make([]transcript.Block, n)
	for i := range blocks {
		blocks[i] = &transcript.User{Text: fmt.Sprintf("message %d", i)}
	}
	return blocks
}

func draw(v *transcript.Viewport, blocks []transcript.Block, height int) []string {
	canvas := lipgloss.NewCanvas(40, height)
	v.Draw(canvas, ui.Area(0, 0, 40, height), blocks, context(40))
	lines := strings.Split(ansi.Strip(canvas.Render()), "\n")
	for len(lines) < height {
		lines = append(lines, "")
	}
	return lines
}

func TestFollowShowsTheNewestBlocks(t *testing.T) {
	v := transcript.NewViewport()
	lines := draw(v, users(20), 5)
	require.Equal(t, "▍ message 19", strings.TrimSpace(lines[4]))
	require.False(t, v.More())
}

func TestShortContentStartsAtTheTop(t *testing.T) {
	lines := draw(transcript.NewViewport(), users(2), 10)
	require.Equal(t, "▍ message 0", strings.TrimSpace(lines[0]))
}

func TestPageUpMovesAWindowAndPageDownReturnsToFollow(t *testing.T) {
	v := transcript.NewViewport()
	blocks := users(20)
	before := draw(v, blocks, 10)
	v.Page(-1)
	after := draw(v, blocks, 10)
	require.True(t, v.More())
	require.False(t, v.Following())
	require.Equal(t, before[0], after[8], "paging up by height-2 keeps two lines of overlap")
	v.Page(1)
	v.Page(1)
	draw(v, blocks, 10)
	require.True(t, v.Following())
}

func TestScrollStopsAtTheTop(t *testing.T) {
	v := transcript.NewViewport()
	blocks := users(20)
	draw(v, blocks, 6)
	v.Scroll(-1000)
	lines := draw(v, blocks, 6)
	require.Equal(t, "▍ message 0", strings.TrimSpace(lines[0]))
}

func TestAtMapsRowsToBlocks(t *testing.T) {
	v := transcript.NewViewport()
	blocks := users(3)
	draw(v, blocks, 10)
	require.Same(t, blocks[0], v.At(0))
	require.Nil(t, v.At(1), "separator rows belong to no block")
	require.Same(t, blocks[1], v.At(2))
}
