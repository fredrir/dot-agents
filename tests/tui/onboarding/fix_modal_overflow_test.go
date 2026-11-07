package onboarding_test

// Regression tests for the review page at real box sizes: the save validation
// error, validation status and skip-validation toggle must stay visible when
// the terminal is too short for every review line.

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/tui/onboarding"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func fixRender(m *onboarding.Model, width, height int) []string {
	return m.Render(overlay.Env{Width: width, Height: height, Theme: theme.New(true)})
}

func fixView(m *onboarding.Model, width, height int) string {
	return strings.Join(fixRender(m, width, height), "\n")
}

func fixFooter(m *onboarding.Model, width int) string {
	return m.Footer(overlay.Env{Width: width, Height: 17, Theme: theme.New(true)})
}

func TestFixReviewKeepsSaveErrorAndToggleVisibleAt80x24(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	m := onboarding.New(onboarding.Options{
		Path: path,
		Probe: func(context.Context, config.Provider, string) ([]string, error) {
			return nil, errors.New("connection refused")
		},
	})

	fill(t, m, "https://example.test/v1", "sk-test", "model-a")
	enter(t, m) // failed validation -> review
	events := ctrlS(t, m)
	require.Empty(t, events, "an unvalidated review must not save")

	// 80x24 gives the centered box 68 content columns and 17 rows.
	lines := fixRender(m, 68, 17)
	require.LessOrEqual(t, len(lines), 17, "render must fit the box")
	view := strings.Join(lines, "\n")
	require.Contains(t, view, "Validation: failed")
	require.Contains(t, view, "save without validating")
	require.Contains(t, view, "validation failed; retry it")
	require.Contains(t, view, "… ", "clipped review rows need an affordance")

	footer := fixFooter(m, 68)
	require.LessOrEqual(t, lipgloss.Width(footer), 68)
	require.Contains(t, footer, "r retry")
	require.Contains(t, footer, "esc back")
}

func TestFixReviewRetryRunsValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	calls := 0
	m := onboarding.New(onboarding.Options{
		Path: path,
		Probe: func(context.Context, config.Provider, string) ([]string, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("temporary failure")
			}
			return []string{"model-a"}, nil
		},
	})
	fill(t, m, "https://example.test/v1", "sk-test", "model-a")
	enter(t, m) // review after failure
	require.Contains(t, fixView(m, 80, 40), "Validation: failed")

	send(t, m, tea.KeyPressMsg{Code: 'r', Text: "r"})
	require.Equal(t, 2, calls, "r on review must retry validation")
	view := fixView(m, 80, 40)
	require.Contains(t, view, "Validation: passed")
	require.NotContains(t, view, "has not been validated")

	events := ctrlS(t, m)
	require.Len(t, events, 1)
	require.Equal(t, "save", events[0].Kind)
}

func TestFixFooterKeepsEscapeHintAtEveryWidth(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	m := onboarding.New(onboarding.Options{Path: path})
	for _, width := range []int{10, 12, 24, 40, 68, 80} {
		footer := fixFooter(m, width)
		require.LessOrEqual(t, lipgloss.Width(footer), width, "footer at %d: %q", width, footer)
		require.Contains(t, footer, "esc", "footer at %d lost the escape hint: %q", width, footer)
		if width >= 8 {
			require.Contains(t, footer, "esc close", "footer at %d clipped esc close: %q", width, footer)
		}
	}
}

func TestFixReviewKeepsToggleAndErrorOnVeryShortBox(t *testing.T) {
	m := onboarding.New(onboarding.Options{
		Path: filepath.Join(t.TempDir(), "settings.json"),
		Probe: func(context.Context, config.Provider, string) ([]string, error) {
			return nil, errors.New("connection refused")
		},
	})
	fill(t, m, "https://example.test/v1", "sk-test", "model-a")
	enter(t, m)
	require.Empty(t, ctrlS(t, m))

	for _, height := range []int{3, 4, 5} {
		lines := fixRender(m, 40, height)
		require.LessOrEqual(t, len(lines), height, "height %d", height)
		view := strings.Join(lines, "\n")
		require.Contains(t, view, "save without validating", "height %d: %q", height, view)
		require.Contains(t, view, "validation failed", "height %d: %q", height, view)
		require.Contains(t, view, "… ", "height %d: %q", height, view)
	}
}
