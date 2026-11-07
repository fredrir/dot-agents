package transcript_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

const (
	sanitizeDCS    = "\x1bPq#0;2;0;0;0#0;2;100;100;100\x1b\\"
	sanitizeAPC    = "\x1b_Gi=1,a=T;\x1b\\"
	sanitizeOSC    = "\x1b]8;;https://evil.example\x1b\\"
	sanitizeOSCEnd = "\x1b]8;;\x1b\\"
	sanitizeOSC52  = "\x1b]52;c;Zm9vYmFy\x07"
	sanitizeCSI    = "\x1b[2J"
	sanitizeC1     = "\x9b2J"
)

// requireNoTerminalEscapes fails on any escape except the well-formed SGR
// sequences the theme itself applies, and on every C0/C1 control except
// newline and tab. It also proves the output is valid UTF-8.
func requireNoTerminalEscapes(t *testing.T, where string, lines []string) {
	t.Helper()
	for _, line := range lines {
		require.True(t, utf8.ValidString(line), "%s: invalid UTF-8 %q", where, line)
		for _, r := range line {
			if r == 0x1b {
				continue // validated as an SGR sequence below
			}
			if (r >= 0x80 && r <= 0x9f) || (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f {
				t.Fatalf("%s: control rune %U in %q", where, r, line)
			}
		}
		for i := 0; i < len(line); {
			switch line[i] {
			case 0x1b:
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
				require.True(t, allowed, "%s: non-SGR escape in %q", where, line)
				continue
			case 0x07:
				t.Fatalf("%s: BEL in %q", where, line)
			}
			i++
		}
	}
}

func TestToolOutputStripsAllTerminalSequences(t *testing.T) {
	output := strings.Join([]string{
		"dcs-before" + sanitizeDCS + "dcs-after",
		"apc-before" + sanitizeAPC + "apc-after",
		"osc8-before" + sanitizeOSC + "link text" + sanitizeOSCEnd + "osc8-after",
		"osc52-before" + sanitizeOSC52 + "osc52-after",
		"csi-before" + sanitizeCSI + "csi-after",
		"bel-before\x07bel-after",
		"c1-before" + sanitizeC1 + "c1-after",
		"truncated\x1b]0;unterminated",
		"invalid\xffutf8",
		"tabbed\ttext",
	}, "\n")

	for _, open := range []bool{false, true} {
		tool := &transcript.Tool{
			Name: "ba" + sanitizeCSI + "sh", Label: "la" + sanitizeOSC52 + "bel",
			Summary: "su" + sanitizeDCS + "mmary", Output: output,
		}
		if open {
			value := true
			tool.Open = &value
		}
		c := toolContext(100)
		lines := tool.Render(c)
		requireNoTerminalEscapes(t, "tool", lines)
		plain := ansi.Strip(strings.Join(lines, "\n"))
		for _, want := range []string{
			"dcs-before", "dcs-after", "apc-before", "apc-after",
			"link text", "osc8-after", "osc52-after", "csi-after",
			"bel-after", "c1-after", "truncated",
		} {
			require.Contains(t, plain, want, "open=%v visible text survives", open)
		}
		if open {
			require.Contains(t, plain, "invalid", "the expanded body keeps visible text")
		}
		require.Contains(t, plain, "bash")
		require.Contains(t, plain, "label")
		require.Contains(t, plain, "summary")
		require.NotContains(t, plain, "unterminated")
		require.NotContains(t, plain, "invalid\xff")
	}

	// The expanded body keeps one body line per source line: escapes are
	// stripped, newlines are not.
	tool := &transcript.Tool{Name: "bash", Output: output}
	value := true
	tool.Open = &value
	require.Len(t, tool.Render(toolContext(100)), 1+len(strings.Split(output, "\n")))
}

func TestTranscriptBlocksSanitizeModelText(t *testing.T) {
	c := toolContext(64)
	blocks := []transcript.Block{
		&transcript.User{Text: "hel\u202elo " + sanitizeCSI + "world"},
		&transcript.User{Text: "file", Attachments: []transcript.Attachment{{
			Name: "na\u202eme" + sanitizeOSC52, IsImage: true,
		}}},
		&transcript.Prose{Text: "plain " + sanitizeCSI + "prose " + sanitizeOSC + "link" + sanitizeOSCEnd},
		&transcript.Prose{Text: "stream " + sanitizeDCS + "delta", Streaming: true},
		&transcript.Thinking{Text: "think" + sanitizeAPC + "ing " + sanitizeCSI + "now"},
		&transcript.Notice{Sender: "sys" + sanitizeCSI + "tem", Text: "know" + sanitizeOSC52 + "ledge"},
		&transcript.Notice{Quiet: true, Text: "quiet " + sanitizeCSI + "note"},
		&transcript.Failure{Text: "fail" + sanitizeDCS + "ure " + sanitizeOSC52 + "detail"},
		&transcript.Marker{Text: "inter" + sanitizeCSI + "rupted"},
	}
	for _, block := range blocks {
		lines := block.Render(c)
		requireNoTerminalEscapes(t, "block", lines)
		plain := ansi.Strip(strings.Join(lines, "\n"))
		require.NotContains(t, plain, "\u202e")
		switch block.(type) {
		case *transcript.User:
		case *transcript.Prose:
			require.True(t, strings.Contains(plain, "prose") || strings.Contains(plain, "stream"))
		case *transcript.Thinking:
			require.Contains(t, plain, "thinking")
		case *transcript.Notice:
			require.True(t, strings.Contains(plain, "ledge") || strings.Contains(plain, "note"))
		case *transcript.Failure:
			require.Contains(t, plain, "failure")
		case *transcript.Marker:
			require.Contains(t, plain, "interrupted")
		}
	}
}

func TestZeroContextSanitizesBlocks(t *testing.T) {
	blocks := []transcript.Block{
		&transcript.User{Text: "hello " + sanitizeCSI},
		&transcript.User{Text: "file", Attachments: []transcript.Attachment{{Name: "a" + sanitizeOSC52}}},
		&transcript.Prose{Text: "# title " + sanitizeCSI + "\n\nbody"},
		&transcript.Prose{Text: "stream " + sanitizeDCS, Streaming: true},
		&transcript.Thinking{Text: "think " + sanitizeAPC},
		&transcript.Notice{Sender: "shell" + sanitizeCSI, Text: "note " + sanitizeOSC52},
		&transcript.Notice{Quiet: true, Text: "quiet " + sanitizeCSI},
		&transcript.Failure{Text: "boom " + sanitizeDCS},
		&transcript.Marker{Text: "interrupted" + sanitizeCSI},
		&transcript.Tool{Name: "bash" + sanitizeCSI, Label: "job" + sanitizeOSC52, Output: "line " + sanitizeDCS + "one\nline two", Summary: "exit" + sanitizeCSI + " 0"},
	}
	for _, block := range blocks {
		lines := block.Render(transcript.Context{Width: 40})
		requireNoTerminalEscapes(t, "zero-context", lines)
	}
}
