package diff_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/diff"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func requireNoDiffEscapes(t *testing.T, lines []string) {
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

func TestDiffParseSanitizesPathAndLines(t *testing.T) {
	input := "edited \x1b]8;;https://evil\x1b\\internal/foo.go\x1b]8;;\x1b\\\n\n" +
		"--- a/\x1b[31minternal/foo.go\x1b[0m\n" +
		"+++ b/\x1b]0;pwn\x07internal/foo.go\n" +
		"@@ -1 +1 @@\n" +
		"-\x1b[2Jold \x1b]8;;https://evil\x1b\\link\x1b]8;;\x1b\\\n" +
		"+\x1bPq#0;2;0;0;0\x1b\\new value\n"
	file := diff.Parse(input)
	require.Equal(t, "internal/foo.go", file.Path)
	require.Equal(t, 1, file.Added)
	require.Equal(t, 1, file.Removed)
	for _, line := range file.Lines {
		require.NotContains(t, line.Text, "\x1b")
	}
	require.Contains(t, file.Lines[3].Text, "old link")
	require.Contains(t, file.Lines[4].Text, "new value")

	th := theme.New(true)
	out := diff.Render(th, file, 80, diff.Options{LineNumbers: true, ShowStats: true, TabWidth: 4})
	requireNoDiffEscapes(t, out)
	plain := xansi.Strip(strings.Join(out, "\n"))
	require.Contains(t, plain, "internal/foo.go")
	require.Contains(t, plain, "- old link")
	require.Contains(t, plain, "+ new value")
	require.Contains(t, plain, "+1")
	require.Contains(t, plain, "-1")
	for i, line := range out {
		require.LessOrEqual(t, xansi.StringWidth(line), 80, "line %d is wider than the render width", i)
	}
}

func TestDiffRenderSanitizesDirectFile(t *testing.T) {
	file := diff.File{
		Path: "\x1b]0;pwn\x07pkg/file.go",
		Lines: []diff.Line{
			{Kind: diff.Add, Text: "\x1b[2Jadded \x1bPq#0\x1b\\value", NewNo: 1, HasNew: true},
			{Kind: diff.Del, Text: "removed\x07 value", OldNo: 1, HasOld: true},
		},
		Added: 1, Removed: 1, Hunks: 1,
	}
	out := diff.Render(theme.New(true), file, 60, diff.Options{LineNumbers: true, ShowStats: true})
	requireNoDiffEscapes(t, out)
	plain := xansi.Strip(strings.Join(out, "\n"))
	require.Contains(t, plain, "pkg/file.go")
	require.Contains(t, plain, "added value")
	require.Contains(t, plain, "removed value")
}

func TestDiffQuotedPathCannotReintroduceEscapes(t *testing.T) {
	// strconv.Unquote turns a literal backslash-x1b inside a git-quoted path
	// into a real ESC after the raw line was sanitized; the final path must be
	// sanitized again.
	file := diff.Parse("--- \"a/foo\\x1b[31mbar.go\"\n+++ \"b/foo\\x1b[31mbar.go\"\n@@ -1 +1 @@\n-a\n+b\n")
	require.NotContains(t, file.Path, "\x1b")
	require.Contains(t, file.Path, "bar.go")
	out := diff.Render(theme.New(true), file, 60, diff.Options{ShowStats: true})
	requireNoDiffEscapes(t, out)
}

func TestDiffFallbackPathIsSanitized(t *testing.T) {
	file := diff.ParseWithPath("@@ -1 +1 @@\n-a\n+b\n", "\x1b]8;;x\x1b\\pkg/fallback.go\x1b]8;;\x1b\\")
	require.Equal(t, "pkg/fallback.go", file.Path)
	out := diff.Render(&theme.Theme{}, file, 40, diff.Options{ShowStats: true})
	requireNoDiffEscapes(t, out)
	require.Contains(t, strings.Join(out, "\n"), "pkg/fallback.go")
}
