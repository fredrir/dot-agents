package markdown_test

// Environment-level regression tests: the theme profile is chosen from TERM,
// COLORTERM, CLICOLOR and NO_COLOR, and Markdown must degrade with it. These
// tests intentionally go through theme.New (not NewForProfile) so a future
// environment change cannot silently leak truecolor into a degraded terminal.

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/markdown"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const a11yDoc = "# Profile\n\n" +
	"Text with `inline code`, a [link](https://example.test/a), and **bold**.\n\n" +
	"```go\nfunc main() {\n\tprintln(\"hi\")\n}\n```\n"

var a11ySGR = regexp.MustCompile("\x1b\\[[0-9;]*m")

// a11yClearColorEnv removes every variable theme.New reads and restores the
// environment after the test.
func a11yClearColorEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"NO_COLOR", "CLICOLOR", "COLORTERM", "TERM"} {
		old, existed := os.LookupEnv(key)
		require.NoError(t, os.Unsetenv(key))
		t.Cleanup(func() {
			if existed {
				_ = os.Setenv(key, old)
				return
			}
			_ = os.Unsetenv(key)
		})
	}
}

// a11yColorSGR returns the SGR sequences in s that set a foreground or
// background color, including 38/48 extended forms.
func a11yColorSGR(s string) []string {
	var found []string
	for _, seq := range a11ySGR.FindAllString(s, -1) {
		params := strings.TrimSuffix(strings.TrimPrefix(seq, "\x1b["), "m")
		for _, field := range strings.Split(params, ";") {
			value, err := strconv.Atoi(field)
			if err != nil {
				continue
			}
			switch {
			case value == 38 || value == 48,
				value >= 30 && value <= 37,
				value >= 40 && value <= 47,
				value >= 90 && value <= 97,
				value >= 100 && value <= 107:
				found = append(found, seq)
			}
		}
	}
	return found
}

func TestAccessibleMarkdownEnvironmentProfiles(t *testing.T) {
	a11yClearColorEnv(t)
	cases := []struct {
		name  string
		env   map[string]string
		level int // 0 none, 1 ANSI16, 2 ANSI256, 3 truecolor
	}{
		{name: "no-color", env: map[string]string{"NO_COLOR": "1", "TERM": "xterm-256color"}},
		{name: "no-color-overrides-truecolor", env: map[string]string{"NO_COLOR": "1", "COLORTERM": "truecolor", "TERM": "xterm-256color"}},
		{name: "ansi", env: map[string]string{"TERM": "xterm"}, level: 1},
		{name: "ansi256", env: map[string]string{"TERM": "xterm-256color"}, level: 2},
		{name: "truecolor", env: map[string]string{"TERM": "xterm", "COLORTERM": "truecolor"}, level: 3},
	}
	for _, dark := range []bool{true, false} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		for _, tc := range cases {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				a11yClearColorEnv(t)
				for key, value := range tc.env {
					t.Setenv(key, value)
				}
				th := theme.New(dark)
				r := markdown.New(th)
				rendered := strings.Join(r.Render(a11yDoc, 72), "\n")
				streamed := strings.Join(r.RenderStreaming(a11yDoc+"\n"+strings.Repeat("filler sentence for the streaming path. ", 80), 72), "\n")

				for _, text := range []string{rendered, streamed} {
					plain := xansi.Strip(text)
					require.Contains(t, plain, "inline code")
					require.Contains(t, plain, "link")
					require.Contains(t, plain, "println")
					require.NotContains(t, plain, "```")

					colors := a11yColorSGR(text)
					if tc.level == 0 {
						require.Empty(t, colors, "degraded Markdown emitted color")
						require.NotContains(t, text, "\x1b[38")
						require.NotContains(t, text, "\x1b[48")
						continue
					}
					for _, color := range colors {
						if tc.level < 3 {
							require.NotContains(t, color, "38;2;", "truecolor leaked at level %d", tc.level)
							require.NotContains(t, color, "48;2;", "truecolor leaked at level %d", tc.level)
						}
						if tc.level < 2 {
							require.NotContains(t, color, "38;5;", "256-color leaked at level %d", tc.level)
							require.NotContains(t, color, "48;5;", "256-color leaked at level %d", tc.level)
						}
					}
					if tc.level >= 2 {
						require.NotEmpty(t, colors, "profile should render color")
					}
				}
			})
		}
	}
}

func TestAccessibleMarkdownNoColorKeepsStructure(t *testing.T) {
	a11yClearColorEnv(t)
	t.Setenv("NO_COLOR", "")
	th := theme.New(true)
	require.True(t, th.NoColor)
	lines := markdown.New(th).Render("A `code` [link](https://example.test).\n\n- one\n- two\n\n```\nraw\n```", 40)
	joined := xansi.Strip(strings.Join(lines, "\n"))
	// Structure survives without color: markers are removed but content and
	// list/heading shape remain readable in a screen reader.
	require.Contains(t, joined, "code")
	require.Contains(t, joined, "link")
	require.Contains(t, joined, "one")
	require.Contains(t, joined, "raw")
	require.Empty(t, a11yColorSGR(strings.Join(lines, "\n")))
}
