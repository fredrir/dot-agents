package app_test

// Regression tests for the generic modal overflow cue and Scroll forwarding.

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
)

type fixScrollModal struct {
	lines   []string
	scrolls []int
}

func (m *fixScrollModal) Kind() overlay.Kind { return overlay.Center }
func (m *fixScrollModal) Title() string      { return "overflow" }
func (m *fixScrollModal) Handle(tea.Msg) (overlay.Event, tea.Cmd, bool) {
	return overlay.Event{}, nil, false
}
func (m *fixScrollModal) Render(overlay.Env) []string { return m.lines }
func (m *fixScrollModal) Footer(overlay.Env) string   { return "esc close" }
func (m *fixScrollModal) Cursor(overlay.Env) (overlay.Cursor, bool) {
	return overlay.Cursor{}, false
}
func (m *fixScrollModal) Scroll(delta int) { m.scrolls = append(m.scrolls, delta) }

func fixOverflowLines(count int) []string {
	lines := make([]string, 0, count)
	for i := range count {
		lines = append(lines, fmt.Sprintf("line %02d", i))
	}
	return lines
}

func TestFixModalOverflowDrawsCueAndForwardsScroll(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	modal := &fixScrollModal{lines: fixOverflowLines(100)}
	model.PushModal(modal)
	model.View()
	snapshot := model.Snapshot()
	require.False(t, snapshot.ModalContent.Empty())

	view := strings.Split(plainView(model), "\n")
	last := view[snapshot.ModalContent.Min.Y+snapshot.ModalContent.Dy()-1]
	require.Contains(t, last, "more · pgup/pgdn")
	require.Contains(t, plainView(model), "line 00")

	content := snapshot.ModalContent
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	require.NotEmpty(t, modal.scrolls, "pgdown was not forwarded to Scroll")
	require.Greater(t, modal.scrolls[0], 0)

	_, _ = model.Update(tea.MouseWheelMsg{
		X: content.Min.X + 1, Y: content.Min.Y + 1, Button: tea.MouseWheelDown,
	})
	require.Len(t, modal.scrolls, 2)
	require.Equal(t, 3, modal.scrolls[1])
	require.Equal(t, 1, model.ModalDepth())
}

func TestFixModalWithoutScrollAdvertisesResize(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	model.PushModal(&recordModal{lines: fixOverflowLines(100)})
	model.View()
	view := plainView(model)
	require.Contains(t, view, "more · resize")
	require.NotContains(t, view, "more · pgup/pgdn")
}

func TestFixModalWithoutOverflowHasNoCue(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	model.PushModal(&fixScrollModal{lines: []string{"one", "two"}})
	model.View()
	require.NotContains(t, plainView(model), "more ·")
}
