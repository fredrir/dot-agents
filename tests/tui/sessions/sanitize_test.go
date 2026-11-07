package sessions_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/sessions"
)

func requireNoSessionsEscapes(t *testing.T, lines []string) {
	t.Helper()
	for _, line := range lines {
		require.True(t, utf8.ValidString(line), "invalid UTF-8 %q", line)
		for _, r := range line {
			if r == 0x1b {
				continue // validated as SGR below
			}
			if (r >= 0x80 && r <= 0x9f) || (r < 0x20) || r == 0x7f {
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

func TestSessionsSanitizeNamesPreviewsAndProjects(t *testing.T) {
	items := []sessions.Item{{
		ID:        "id\x1b[2J1",
		Name:      "Al\x1bPq#0;2;0;0;0\x1b\\pha\u202e",
		Preview:   "prev\x1b]8;;https://evil\x1b\\iew\x1b]8;;\x1b\\ text",
		Project:   "/work/\u202eevil\x1b[2J",
		UpdatedAt: testNow, Messages: 3,
	}}
	m := sessions.New(sessions.Options{Items: items, PageSize: 10})
	lines := m.Render(env(100, 24))
	requireNoSessionsEscapes(t, lines)
	plain := renderText(lines)
	require.Contains(t, plain, "Alpha")
	require.Contains(t, plain, "preview text")
	require.Contains(t, plain, "/work/evil")
	require.NotContains(t, plain, "\u202e")

	footer := m.Footer(env(100, 24))
	requireNoSessionsEscapes(t, []string{footer})
}

func TestSessionsShortIDIsRuneSafe(t *testing.T) {
	// The eighth byte would fall inside the multi-byte rune.
	items := []sessions.Item{{
		ID: strings.Repeat("a", 7) + "é-world", Name: "", Preview: "hello",
		Project: "/work/x", UpdatedAt: testNow, Messages: 1,
	}}
	m := sessions.New(sessions.Options{Items: items, PageSize: 10})
	lines := m.Render(env(120, 24))
	requireNoSessionsEscapes(t, lines)
	for i, line := range lines {
		require.True(t, utf8.ValidString(line), "line %d is invalid UTF-8: %q", i, line)
	}
	require.NotContains(t, renderText(lines), "\uFFFD")
}

func TestSessionsProjectFilterAndSearchLabelsAreSanitized(t *testing.T) {
	items := []sessions.Item{{
		ID: "s1", Name: "Alpha", Preview: "hello", Project: "/work/\x1b]0;pwn\x07alpha",
		UpdatedAt: testNow, Messages: 1,
	}}
	project := "/work/\x1b]0;pwn\x07alpha"
	m := sessions.New(sessions.Options{
		Items: items, Projects: []sessions.Project{{Cwd: project, Conversations: 1}}, PageSize: 10,
	})
	press(t, m, key("right"))
	require.Equal(t, project, m.Project())
	lines := m.Render(env(120, 24))
	requireNoSessionsEscapes(t, lines)
	plain := renderText(lines)
	require.Contains(t, plain, "alpha")
	require.NotContains(t, plain, "\x1b")
}
