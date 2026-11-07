package output_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/output"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// requireNoOutputEscapes fails on any escape other than well-formed SGR and on
// control runes, proving the viewer never hands an injected sequence to the
// terminal, the wrapper, search or the clipboard.
func requireNoOutputEscapes(t *testing.T, lines []string) {
	t.Helper()
	for _, line := range lines {
		require.True(t, utf8.ValidString(line), "invalid UTF-8 %q", line)
		for _, r := range line {
			if r == 0x1b {
				continue // validated as SGR below
			}
			if (r >= 0x80 && r <= 0x9f) || (r < 0x20 && r != '\t') || r == 0x7f {
				t.Fatalf("control rune %U in %q", r, line)
			}
		}
		for i := 0; i < len(line); {
			if line[i] != 0x1b {
				i++
				continue
			}
			j := i + 1
			allowed := false
			if j < len(line) && line[j] == '[' {
				k := j + 1
				for k < len(line) && line[k] >= 0x20 && line[k] <= 0x3f {
					k++
				}
				if k < len(line) && line[k] == 'm' {
					allowed = true
					i = k + 1
				}
			}
			require.True(t, allowed, "non-SGR escape in %q", line)
		}
	}
}

func TestOutputViewerSanitizesLinesAndKeepsVisibleText(t *testing.T) {
	raw := []string{
		"\x1b]8;;https://evil.example\x1b\\click needle\x1b]8;;\x1b\\",
		"\x1bPq#0;2;0;0;0\x1b\\sixel needle",
		"\x1b_Gi=1,a=T;\x1b\\kitty needle",
		"csi\x1b[2J needle",
		"bel\x07 needle",
		"c1\x9b2J needle",
		"trunc\x1b]0;unterminated",
	}
	title := "\x1b]0;pwn\x07out"
	m := output.New(title, raw)
	require.Equal(t, len(raw), m.Lines(), "sanitizing strips escapes, not lines")

	env := overlay.Env{Width: 60, Height: 12, Theme: theme.New(true)}
	requireNoOutputEscapes(t, m.Render(env))
	requireNoOutputEscapes(t, []string{m.Footer(env)})

	view := render(m, 60, 12)
	joined := strings.Join(view, "\n")
	for _, want := range []string{
		"click needle", "sixel needle", "kitty needle", "csi needle",
		"bel needle", "c1 needle", "trunc",
	} {
		require.Contains(t, joined, want)
	}
	require.NotContains(t, joined, "unterminated", "a truncated string sequence is dropped")
	require.Contains(t, xansi.Strip(m.Footer(env)), "out")

	// Search and copy operate on the visible text of the sanitized line.
	searchType(t, m, "needle")
	require.Contains(t, xansi.Strip(m.Footer(env)), "1/6")
	press(m, key(tea.KeyEnter))
	_, cmd, _ := press(m, typed("y"))
	require.Equal(t, "click needle", clip(t, cmd), "copy never returns escapes")

	// The streaming append path sanitizes only the new line and keeps the
	// original line count and search index.
	m.SetLines(append(append([]string(nil), raw...), "\x1b[31mappended needle\x1b[0m"))
	require.Equal(t, len(raw)+1, m.Lines())
	requireNoOutputEscapes(t, m.Render(env))
	require.Contains(t, xansi.Strip(m.Footer(env)), "1/7")
}

func TestOutputViewerCopiedScreenIsPlainText(t *testing.T) {
	m := output.New("out", []string{
		"\x1b[31mred first\x1b[0m",
		"\x1b]8;;https://e\x1b\\linked second\x1b]8;;\x1b\\",
	})
	render(m, 40, 6)
	_, cmd, _ := press(m, typed("Y"))
	copied := clip(t, cmd)
	require.Contains(t, copied, "red first")
	require.Contains(t, copied, "linked second")
	require.NotContains(t, copied, "\x1b")
}
