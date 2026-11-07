package app_test

// B1 tests for transcript search. Helpers use the b1 prefix because several
// agents add test files to this package concurrently.

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func b1NewModel(t *testing.T, deps app.Deps) *app.Model {
	t.Helper()
	if deps.Cwd == "" {
		deps.Cwd = t.TempDir()
	}
	if deps.Catalog == nil {
		deps.Catalog = models.New(config.File{}, nil)
	}
	if deps.Layout.Home == "" {
		deps.Layout = paths.Layout{Home: t.TempDir()}
	}
	model := app.New(t.Context(), deps)
	t.Cleanup(func() { model.Shutdown(t.Context()) })
	return model
}

func b1Size(t *testing.T, model *app.Model, width, height int) {
	t.Helper()
	_, _ = model.Update(tea.WindowSizeMsg{Width: width, Height: height})
}

func b1View(model *app.Model) string { return xansi.Strip(model.View().Content) }

func b1Drain(model *app.Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, inner := range batch {
			b1Drain(model, inner)
		}
		return
	}
	_, _ = model.Update(msg)
}

func b1Type(t *testing.T, model *app.Model, text string) {
	t.Helper()
	for _, r := range text {
		code := r
		if r == ' ' {
			code = tea.KeySpace
		}
		_, _ = model.Update(tea.KeyPressMsg{Code: code, Text: string(r)})
	}
}

func b1Press(model *app.Model, msg tea.KeyPressMsg) tea.Cmd {
	_, cmd := model.Update(msg)
	return cmd
}

func b1Ctrl(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code, Mod: tea.ModCtrl} }

func b1SearchModel(t *testing.T) (*app.Model, *transcript.Prose) {
	t.Helper()
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 120, 30)
	prose := &transcript.Prose{Text: "alpha beta alpha"}
	model.AppendBlock(prose)
	model.AppendBlock(&transcript.User{Text: "gamma alpha"})
	model.AppendBlock(&transcript.Prose{Text: "nothing here"})
	model.View()
	return model, prose
}

func TestB1SearchAsYouTypeCountsAndHighlights(t *testing.T) {
	model, prose := b1SearchModel(t)

	cmd := b1Press(model, b1Ctrl('f'))
	require.Nil(t, cmd)
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "search", model.Snapshot().ModalTitle)
	require.Contains(t, b1View(model), "type to search the transcript")

	b1Type(t, model, "alpha")
	view := b1View(model)
	require.Contains(t, view, "1/3")
	require.Contains(t, view, "enter keep")
	require.Contains(t, view, "esc clear")

	highlight := model.Snapshot().Context.Highlight
	require.NotNil(t, highlight, "an active query installs the viewport highlight hook")

	ctx := model.Snapshot().Context
	rendered := prose.Render(ctx)
	require.NotEmpty(t, rendered)
	styled := highlight(prose, 0, rendered[0])
	require.NotEqual(t, rendered[0], styled, "matches are styled")
	require.Equal(t, xansi.Strip(rendered[0]), xansi.Strip(styled), "styling never changes visible text")
	beforeMatch, _, found := strings.Cut(styled, "alpha")
	require.True(t, found, "the match is visible in the styled text")
	require.Contains(t, beforeMatch, "\x1b[", "a match carries ANSI style codes")
}

func TestB1SearchEnterKeepsMatchesAndEscClears(t *testing.T) {
	model, _ := b1SearchModel(t)
	b1Press(model, b1Ctrl('f'))
	b1Type(t, model, "alpha")

	b1Press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 0, model.ModalDepth())
	require.NotNil(t, model.Snapshot().Context.Highlight, "enter keeps the highlight")

	// n steps to the next match; reopening the bar shows the new position.
	b1Press(model, tea.KeyPressMsg{Code: 'n', Text: "n"})
	b1Press(model, b1Ctrl('f'))
	require.Contains(t, b1View(model), "2/3")

	// N steps back; close the bar first, since printable keys type into it.
	b1Press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	b1Press(model, tea.KeyPressMsg{Code: 'N', Text: "N"})
	b1Press(model, b1Ctrl('f'))
	require.Contains(t, b1View(model), "1/3")

	// esc closes and clears the query and highlight.
	b1Press(model, tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, 0, model.ModalDepth())
	require.Nil(t, model.Snapshot().Context.Highlight)

	// With no search active n types into the empty composer.
	b1Type(t, model, "n")
	require.Equal(t, "n", model.Composer())
}

func TestB1SearchNoMatchesToastsOnNext(t *testing.T) {
	model, _ := b1SearchModel(t)
	b1Press(model, b1Ctrl('f'))
	b1Type(t, model, "zzz")
	require.Contains(t, b1View(model), "no matches")

	b1Press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	require.NotNil(t, model.Snapshot().Context.Highlight)

	cmd := b1Press(model, tea.KeyPressMsg{Code: 'n', Text: "n"})
	require.NotNil(t, cmd)
	b1Drain(model, cmd)
	require.Contains(t, b1View(model), "no matches for zzz")
}

func TestB1SearchSupportsPasteAndResize(t *testing.T) {
	model, _ := b1SearchModel(t)
	b1Press(model, b1Ctrl('f'))
	_, _ = model.Update(tea.PasteMsg{Content: "alpha"})
	require.Contains(t, b1View(model), "1/3")

	b1Press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	b1Size(t, model, 60, 30)
	b1Press(model, b1Ctrl('f'))
	require.Contains(t, b1View(model), "1/3", "matches are recomputed at the new width")

	// Search still works on the child feed width path without panicking.
	b1Press(model, tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Nil(t, model.Snapshot().Context.Highlight)
}

func TestB1SearchCommandOpensBar(t *testing.T) {
	model, _ := b1SearchModel(t)
	model.SetComposer("/search")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "search", model.Snapshot().ModalTitle)
	require.Empty(t, model.Composer(), "running a command clears the composer")
}

// b1CountBlock is a deterministic block that records how often search renders
// it. Version bumps let a test simulate streaming commits without a feed.
type b1CountBlock struct {
	renders atomic.Int64
	version atomic.Uint64
	text    string
	compact bool
}

func (b *b1CountBlock) Render(ctx transcript.Context) []string {
	b.renders.Add(1)
	return []string{b.text}
}
func (b *b1CountBlock) Version() uint64 { return b.version.Load() }
func (b *b1CountBlock) Animated() bool  { return false }
func (b *b1CountBlock) Compact() bool   { return b.compact }
func (b *b1CountBlock) bump()           { b.version.Add(1) }

func b1RenderCount(blocks ...*b1CountBlock) int64 {
	var total int64
	for _, block := range blocks {
		total += block.renders.Load()
	}
	return total
}

func b1ResetRenders(blocks ...*b1CountBlock) {
	for _, block := range blocks {
		block.renders.Store(0)
	}
}

func b1CountModel(t *testing.T, n int) (*app.Model, []*b1CountBlock) {
	t.Helper()
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 120, 30)
	blocks := make([]*b1CountBlock, n)
	for i := range blocks {
		blocks[i] = &b1CountBlock{text: fmt.Sprintf("alpha row %d", i)}
		model.AppendBlock(blocks[i])
	}
	return model, blocks
}

func TestB1SearchCachesRenderedBlocks(t *testing.T) {
	model, blocks := b1CountModel(t, 10)

	// Opening an empty bar must not render history; the first query does it once.
	b1Press(model, b1Ctrl('f'))
	require.Zero(t, b1RenderCount(blocks...), "an empty query has nothing to index")
	b1Type(t, model, "alpha")
	require.EqualValues(t, 10, b1RenderCount(blocks...), "the first query renders every block once")

	// Query edits only search the flattened lines.
	b1Type(t, model, " row")
	require.EqualValues(t, 10, b1RenderCount(blocks...), "query edits reuse cached lines")
	require.Contains(t, b1View(model), "1/10")

	// Populate the viewport so n/N does not have to measure blocks.
	model.View()
	b1ResetRenders(blocks...)

	b1Press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	b1Press(model, tea.KeyPressMsg{Code: 'n', Text: "n"})
	require.Zero(t, b1RenderCount(blocks...), "n/N never re-renders blocks")
}

func TestB1SearchVersionBumpReRendersOnlyChangedBlock(t *testing.T) {
	model, blocks := b1CountModel(t, 3)
	b1Press(model, b1Ctrl('f'))
	b1Type(t, model, "alpha")
	require.EqualValues(t, 3, b1RenderCount(blocks...))

	blocks[1].text = "alpha row one alpha row one again"
	blocks[1].bump()
	b1Type(t, model, " row")
	require.EqualValues(t, 4, b1RenderCount(blocks...), "only the changed block renders")
	require.Contains(t, b1View(model), "1/4", "new matches from the committed text are indexed")
}

func TestB1SearchResizeReRendersEveryBlockOnce(t *testing.T) {
	model, blocks := b1CountModel(t, 10)
	b1Press(model, b1Ctrl('f'))
	b1Type(t, model, "alpha")
	b1Press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	b1ResetRenders(blocks...)

	// Reopening at the new width validates every cached render and rewraps all.
	b1Size(t, model, 60, 30)
	b1Press(model, b1Ctrl('f'))
	require.EqualValues(t, 10, b1RenderCount(blocks...), "resize re-renders each block once")
	require.Contains(t, b1View(model), "1/10")

	// A second open at the same width is a cache hit.
	b1ResetRenders(blocks...)
	b1Press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	b1Press(model, b1Ctrl('f'))
	require.Zero(t, b1RenderCount(blocks...), "reopening at the same width reuses every render")
}

func TestB1SearchPrunesRemovedBlocks(t *testing.T) {
	model, blocks := b1CountModel(t, 2)
	b1Press(model, b1Ctrl('f'))
	b1Type(t, model, "alpha")
	require.EqualValues(t, 2, b1RenderCount(blocks...))
	b1ResetRenders(blocks...)

	// Drop block 1 and index block 0 again: the removed entry is pruned.
	model.Feed().Reset(nil)
	model.AppendBlock(blocks[0])
	b1Type(t, model, " row")
	require.Zero(t, b1RenderCount(blocks...), "the surviving block stays cached")

	// Re-adding the removed block renders it again instead of serving a stale entry.
	model.Feed().Reset(nil)
	model.AppendBlock(blocks[0])
	model.AppendBlock(blocks[1])
	b1Type(t, model, " 1")
	require.Zero(t, blocks[0].renders.Load(), "the surviving block is still cached")
	require.EqualValues(t, 1, blocks[1].renders.Load(), "a pruned block is rendered again")
}

func TestB1SearchCompactToggleReRendersOnce(t *testing.T) {
	display := prefs.Defaults()
	display.Theme = prefs.ThemeDark
	display.ReducedMotion = true
	model := b1NewModel(t, app.Deps{Prefs: &display})
	b1Size(t, model, 120, 30)
	blocks := make([]*b1CountBlock, 10)
	for i := range blocks {
		blocks[i] = &b1CountBlock{text: fmt.Sprintf("alpha row %d", i)}
		model.AppendBlock(blocks[i])
	}
	b1Press(model, b1Ctrl('f'))
	b1Type(t, model, "alpha")
	b1Press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	b1ResetRenders(blocks...)

	display.Compact = true
	_ = model.SetDisplay(display)
	b1Press(model, b1Ctrl('f'))
	require.EqualValues(t, 10, b1RenderCount(blocks...), "compact changes wrapping and re-renders once")
}

func TestB1SearchToolFinishUpdatesMatches(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 120, 30)
	open := true
	tool := &transcript.Tool{Name: "bash", Label: "probe", Running: true, Open: &open}
	model.AppendBlock(tool)

	b1Press(model, b1Ctrl('f'))
	b1Type(t, model, "needle")
	require.Contains(t, b1View(model), "no matches")
	b1Press(model, tea.KeyPressMsg{Code: tea.KeyEnter})

	tool.Finish("needle output", "", false)
	b1Press(model, tea.KeyPressMsg{Code: 'n', Text: "n"})
	b1Press(model, b1Ctrl('f'))
	require.Contains(t, b1View(model), "1/1", "a finished tool's output enters the search index")
}

func TestB1SearchParallelRenderMatchesViewportLines(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 120, 30)
	prose := make([]*transcript.Prose, 12)
	for i := range prose {
		prose[i] = &transcript.Prose{Text: fmt.Sprintf("## Row %d\n\nalpha beta", i)}
		model.AppendBlock(prose[i])
	}
	b1Press(model, b1Ctrl('f'))
	b1Type(t, model, "alpha")
	require.Contains(t, b1View(model), "1/12")

	highlight := model.Snapshot().Context.Highlight
	require.NotNil(t, highlight)
	rendered := prose[0].Render(model.Snapshot().Context)
	found := false
	for line, text := range rendered {
		if !strings.Contains(xansi.Strip(text), "alpha") {
			continue
		}
		found = true
		styled := highlight(prose[0], line, text)
		require.NotEqual(t, text, styled, "parallel renders keep offsets aligned with viewport lines")
		require.Equal(t, xansi.Strip(text), xansi.Strip(styled))
	}
	require.True(t, found, "the first prose block contains the query")
}

func TestB1SearchHighlightNoMatchDoesNotAllocate(t *testing.T) {
	model, blocks := b1CountModel(t, 4)
	b1Press(model, b1Ctrl('f'))
	b1Type(t, model, "zzz")
	highlight := model.Snapshot().Context.Highlight
	require.NotNil(t, highlight)

	allocs := testing.AllocsPerRun(100, func() {
		_ = highlight(blocks[0], 0, "plain line without the query")
	})
	require.Zero(t, allocs, "highlighting a line without matches allocates nothing")
}

func TestB1SearchUnicodeCaseFolding(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 120, 30)
	model.AppendBlock(&transcript.User{Text: "Alpha café αλφα"})

	b1Press(model, b1Ctrl('f'))
	b1Type(t, model, "CAFÉ")
	require.Contains(t, b1View(model), "1/1", "non-ASCII lines use Unicode case folding")

	b1Press(model, tea.KeyPressMsg{Code: tea.KeyEscape})
	b1Press(model, b1Ctrl('f'))
	b1Type(t, model, "αλφα")
	require.Contains(t, b1View(model), "1/1", "non-ASCII queries match")

	// A literal search treats regexp metacharacters as text.
	b1Press(model, tea.KeyPressMsg{Code: tea.KeyEscape})
	b1Press(model, b1Ctrl('f'))
	b1Type(t, model, "Alph.")
	require.Contains(t, b1View(model), "no matches")
}

func TestB1SearchViewportResetDropsCache(t *testing.T) {
	model, blocks := b1CountModel(t, 10)
	b1Press(model, b1Ctrl('f'))
	b1Type(t, model, "alpha")
	b1Press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	b1ResetRenders(blocks...)

	// A new session, bind or rewind resets the viewport and replaces the feed.
	model.Viewport().Reset()
	b1Press(model, b1Ctrl('f'))
	require.EqualValues(t, 10, b1RenderCount(blocks...), "a viewport reset forces a fresh search cache")
}
