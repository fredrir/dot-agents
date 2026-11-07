package app

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/paths"
)

// TestNewToastAlwaysHasADeadline guards interrupt failures and other direct
// toast constructions: a zero until made toastActive false and hid the text.
func TestNewToastAlwaysHasADeadline(t *testing.T) {
	before := time.Now()
	msg := newToast("interrupt failed", toastError)

	require.Equal(t, "interrupt failed", msg.text)
	require.Equal(t, toastError, msg.level)
	require.False(t, msg.until.IsZero())
	require.WithinDuration(t, before.Add(toastFor), msg.until, time.Second)
}

func TestUpdateNormalizesAToastWithoutDeadline(t *testing.T) {
	m := New(t.Context(), Deps{Layout: paths.Layout{Home: t.TempDir()}})
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	_, _ = m.Update(toastMsg{text: "interrupt failed", level: toastError})

	require.True(t, m.toastActive(), "a toast arriving without until must still be visible")
	require.Contains(t, m.View().Content, "interrupt failed")
}
