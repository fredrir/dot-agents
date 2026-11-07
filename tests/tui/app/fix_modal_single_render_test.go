package app_test

// Regression tests for the one-render-per-frame modal layout contract:
// layoutModal must call Render exactly once for Center, Bottom and Full, keep
// the overflow cue correct, preserve cursor geometry and survive short
// terminals. The onboarding case pins the real wizard's priority tail at the
// 68x17 content box a 80x24 terminal gives a centered dialog.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/onboarding"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
)

// fixSingleModal counts Render calls and can either fill Env.Height like a
// windowed dialog or return a fixed number of rows like an unwindowed one.
type fixSingleModal struct {
	kind     overlay.Kind
	rows     int // when > 0, ignore Env.Height and always return this many rows
	cursor   overlay.Cursor
	cursorOK bool
	renders  int
	envs     []overlay.Env
}

func (m *fixSingleModal) Kind() overlay.Kind { return m.kind }
func (m *fixSingleModal) Title() string      { return "render once" }
func (m *fixSingleModal) Handle(tea.Msg) (overlay.Event, tea.Cmd, bool) {
	return overlay.Event{}, nil, false
}
func (m *fixSingleModal) Footer(overlay.Env) string { return "esc close" }
func (m *fixSingleModal) Cursor(overlay.Env) (overlay.Cursor, bool) {
	return m.cursor, m.cursorOK
}

func (m *fixSingleModal) Render(env overlay.Env) []string {
	m.renders++
	m.envs = append(m.envs, env)
	height := max(env.Height, 0)
	if m.rows > 0 {
		height = m.rows
	}
	lines := make([]string, 0, height)
	for i := range height {
		lines = append(lines, fmt.Sprintf("line %02d", i))
	}
	return lines
}

// fixCountedModal counts Render calls around a real modal.
type fixCountedModal struct {
	inner   overlay.Modal
	renders int
}

func (m *fixCountedModal) Kind() overlay.Kind { return m.inner.Kind() }
func (m *fixCountedModal) Title() string      { return m.inner.Title() }
func (m *fixCountedModal) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	return m.inner.Handle(msg)
}
func (m *fixCountedModal) Footer(env overlay.Env) string { return m.inner.Footer(env) }
func (m *fixCountedModal) Cursor(env overlay.Env) (overlay.Cursor, bool) {
	return m.inner.Cursor(env)
}

func (m *fixCountedModal) Render(env overlay.Env) []string {
	m.renders++
	return m.inner.Render(env)
}

// fixSingleScrollModal advertises Scroll so the cue offers pgup/pgdn.
type fixSingleScrollModal struct {
	lines   []string
	scrolls []int
}

func (m *fixSingleScrollModal) Kind() overlay.Kind { return overlay.Center }
func (m *fixSingleScrollModal) Title() string      { return "render once" }
func (m *fixSingleScrollModal) Handle(tea.Msg) (overlay.Event, tea.Cmd, bool) {
	return overlay.Event{}, nil, false
}
func (m *fixSingleScrollModal) Render(overlay.Env) []string { return m.lines }
func (m *fixSingleScrollModal) Footer(overlay.Env) string   { return "esc close" }
func (m *fixSingleScrollModal) Cursor(overlay.Env) (overlay.Cursor, bool) {
	return overlay.Cursor{}, false
}
func (m *fixSingleScrollModal) Scroll(delta int) { m.scrolls = append(m.scrolls, delta) }

func fixSingleLines(count int) []string {
	lines := make([]string, 0, count)
	for i := range count {
		lines = append(lines, fmt.Sprintf("line %02d", i))
	}
	return lines
}

func fixSingleKindName(kind overlay.Kind) string {
	switch kind {
	case overlay.Center:
		return "center"
	case overlay.Bottom:
		return "bottom"
	case overlay.Full:
		return "full"
	}
	return "unknown"
}

func TestFixModalRendersOncePerFrame(t *testing.T) {
	for _, kind := range []overlay.Kind{overlay.Center, overlay.Bottom, overlay.Full} {
		t.Run(fixSingleKindName(kind), func(t *testing.T) {
			model := b1NewModel(t, app.Deps{})
			b1Size(t, model, 100, 30)
			modal := &fixSingleModal{kind: kind}
			model.PushModal(modal)

			model.View()
			require.Equal(t, 1, modal.renders, "one frame must render the dialog once")
			require.False(t, model.Snapshot().ModalBox.Empty(), "dialog has no box")

			model.View()
			require.Equal(t, 2, modal.renders, "the second frame must render the dialog once more")
			require.Equal(t, model.Snapshot().ModalContent.Dy(), modal.envs[len(modal.envs)-1].Height,
				"the dialog is told the content height the box ended up with")
		})
	}
}

func TestFixModalRendersOnceWhenContentOverflows(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 30)
	modal := &fixSingleModal{kind: overlay.Center, rows: 100}
	model.PushModal(modal)
	model.View()
	require.Equal(t, 1, modal.renders)

	snapshot := model.Snapshot()
	require.False(t, snapshot.ModalContent.Empty())
	view := strings.Split(plainView(model), "\n")
	last := view[snapshot.ModalContent.Min.Y+snapshot.ModalContent.Dy()-1]
	visible := snapshot.ModalContent.Dy() - 1
	require.Contains(t, last, fmt.Sprintf("… %d more, resize", 100-visible))
	require.Contains(t, plainView(model), "line 00")
	require.Contains(t, view[snapshot.ModalContent.Min.Y+visible-1], fmt.Sprintf("line %02d", visible-1),
		"the row above the cue must be the last visible content row")
}

func TestFixModalOverflowCueForScrollableDialog(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 30)
	modal := &fixSingleScrollModal{lines: fixSingleLines(100)}
	model.PushModal(modal)
	model.View()
	snapshot := model.Snapshot()
	view := strings.Split(plainView(model), "\n")
	last := view[snapshot.ModalContent.Min.Y+snapshot.ModalContent.Dy()-1]
	require.Contains(t, last, fmt.Sprintf("… %d more, pgup/pgdn", 100-(snapshot.ModalContent.Dy()-1)))
	require.Contains(t, plainView(model), "line 00")
}

func TestFixModalCursorGeometryIsInsideTheContent(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 30)
	modal := &fixSingleModal{
		kind: overlay.Center, rows: 6,
		cursor: overlay.Cursor{X: 2, Y: 3, Shape: tea.CursorBar}, cursorOK: true,
	}
	model.PushModal(modal)
	view := model.View()
	require.Equal(t, 1, modal.renders)
	snapshot := model.Snapshot()
	require.NotNil(t, view.Cursor)
	require.Equal(t, snapshot.ModalContent.Min.X+2, view.Cursor.X)
	require.Equal(t, snapshot.ModalContent.Min.Y+3, view.Cursor.Y)
}

func TestFixModalShortTerminalsRenderOnce(t *testing.T) {
	sizes := [][2]int{{100, 24}, {80, 24}, {40, 10}, {24, 8}, {10, 5}, {6, 3}, {3, 2}}
	for _, size := range sizes {
		for _, kind := range []overlay.Kind{overlay.Center, overlay.Bottom, overlay.Full} {
			t.Run(fmt.Sprintf("%s-%dx%d", fixSingleKindName(kind), size[0], size[1]), func(t *testing.T) {
				model := b1NewModel(t, app.Deps{})
				b1Size(t, model, size[0], size[1])
				modal := &fixSingleModal{kind: kind, rows: 50}
				model.PushModal(modal)
				require.NotPanics(t, func() { model.View() })
				require.Equal(t, 1, modal.renders)

				box := model.Snapshot().ModalBox
				if box.Empty() {
					return
				}
				require.GreaterOrEqual(t, box.Min.X, 0)
				require.GreaterOrEqual(t, box.Min.Y, 0)
				require.LessOrEqual(t, box.Max.X, size[0])
				require.LessOrEqual(t, box.Max.Y, size[1])
			})
		}
	}
}

// fixOnbCook drains command results, including the synchronous probe.
func fixOnbCook(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var messages []tea.Msg
		for _, child := range batch {
			messages = append(messages, fixOnbCook(child)...)
		}
		return messages
	}
	if msg == nil {
		return nil
	}
	return []tea.Msg{msg}
}

func fixOnbSend(t *testing.T, wizard *onboarding.Model, msg tea.Msg) {
	t.Helper()
	_, cmd, _ := wizard.Handle(msg)
	for _, result := range fixOnbCook(cmd) {
		_, next, _ := wizard.Handle(result)
		for _, nested := range fixOnbCook(next) {
			_, _, _ = wizard.Handle(nested)
		}
	}
}

func fixOnbType(t *testing.T, wizard *onboarding.Model, text string) {
	t.Helper()
	runes := []rune(text)
	require.NotEmpty(t, runes)
	fixOnbSend(t, wizard, tea.KeyPressMsg{Code: runes[0], Text: text})
}

// fixOnbReview drives the real wizard to the review page with a failed
// validation and a blocked save, matching the 68x17 overflow scenario.
func fixOnbReview(t *testing.T) *onboarding.Model {
	t.Helper()
	wizard := onboarding.New(onboarding.Options{
		Path: filepath.Join(t.TempDir(), "settings.json"),
		Probe: func(context.Context, config.Provider, string) ([]string, error) {
			return nil, errors.New("connection refused")
		},
	})
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	fixOnbSend(t, wizard, enter) // intro -> provider
	fixOnbType(t, wizard, "acme")
	fixOnbSend(t, wizard, enter) // -> base URL
	fixOnbType(t, wizard, "https://example.test/v1")
	fixOnbSend(t, wizard, enter) // -> API type
	fixOnbSend(t, wizard, tea.KeyPressMsg{Code: tea.KeyDown})
	fixOnbSend(t, wizard, enter) // -> API key
	fixOnbType(t, wizard, "sk-test")
	fixOnbSend(t, wizard, enter) // -> models
	fixOnbType(t, wizard, "model-a")
	fixOnbSend(t, wizard, enter) // -> validate, starts the probe
	fixOnbSend(t, wizard, enter) // failed validation -> review
	fixOnbSend(t, wizard, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	return wizard
}

func TestFixModalOnboardingReviewKeepsErrorAt80x24(t *testing.T) {
	wizard := fixOnbReview(t)
	modal := &fixCountedModal{inner: wizard}
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 80, 24)
	model.PushModal(modal)
	model.View()
	require.Equal(t, 1, modal.renders, "the wizard must render once per frame")

	snapshot := model.Snapshot()
	require.Equal(t, 17, snapshot.ModalContent.Dy(), "80x24 must give the center dialog a 17 row box")
	require.Equal(t, 68, snapshot.ModalContent.Dx(), "80x24 must give the center dialog 68 content columns")
	view := plainView(model)
	require.Contains(t, view, "Validation: failed")
	require.Contains(t, view, "save without validating")
	require.Contains(t, view, "validation failed; retry it")
	require.Contains(t, view, "… ", "trimmed review rows keep an affordance")
}

func TestFixModalPaletteKeepsSelectionVisible(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 30)
	_, _ = model.Update(tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
	require.Equal(t, 1, model.ModalDepth())
	for range 10 {
		_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	model.View()
	snapshot := model.Snapshot()
	require.False(t, snapshot.ModalContent.Empty())
	content := strings.Split(plainView(model), "\n")[snapshot.ModalContent.Min.Y : snapshot.ModalContent.Min.Y+snapshot.ModalContent.Dy()]
	selectedRow := -1
	for i, line := range content {
		if strings.Contains(line, "› ") {
			selectedRow = i
			break
		}
	}
	require.GreaterOrEqual(t, selectedRow, 0, "the palette selection must stay inside the box")
	require.NotContains(t, content[selectedRow], "more", "the selected row was clipped into the overflow cue")
}
