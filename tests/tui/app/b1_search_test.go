package app_test

// B1 tests for transcript search. Helpers use the b1 prefix because several
// agents add test files to this package concurrently.

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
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

func b1SearchModel(t *testing.T) (*app.Model, *transcript.Prose, *transcript.User) {
	t.Helper()
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 120, 30)
	prose := &transcript.Prose{Text: "alpha beta alpha"}
	user := &transcript.User{Text: "gamma alpha"}
	model.AppendBlock(prose)
	model.AppendBlock(user)
	model.AppendBlock(&transcript.Prose{Text: "nothing here"})
	model.View()
	return model, prose, user
}

func TestB1SearchAsYouTypeCountsAndHighlights(t *testing.T) {
	model, prose, _ := b1SearchModel(t)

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
	beforeMatch := styled[:strings.Index(styled, "alpha")]
	require.Contains(t, beforeMatch, "\x1b[", "a match carries ANSI style codes")
}

func TestB1SearchEnterKeepsMatchesAndEscClears(t *testing.T) {
	model, _, _ := b1SearchModel(t)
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
	model, _, _ := b1SearchModel(t)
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
	model, _, _ := b1SearchModel(t)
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
	model, _, _ := b1SearchModel(t)
	model.SetComposer("/search")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "search", model.Snapshot().ModalTitle)
	require.Empty(t, model.Composer(), "running a command clears the composer")
}
