package textsafe_test

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/textsafe"
)

func TestSanitizeRemovesEscapeSequences(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "hello, 世界", "hello, 世界"},
		{"sgr", "a\x1b[31mred\x1b[0mb", "aredb"},
		{"csi clear", "\x1b[2J\x1b[Hhome", "home"},
		{"csi private", "\x1b[?25lhidden\x1b[?25h", "hidden"},
		{"osc title", "\x1b]0;owned\x07text", "text"},
		{"osc 52 clipboard", "clip\x1b]52;c;SGVsbG8=\x07end", "clipend"},
		{"osc 8 hyperlink", "see \x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\ now", "see link now"},
		{"dcs sixel", "\x1bPq#0;2;0;0;0#0~~@@\x1b\\ok", "ok"},
		{"apc kitty graphics", "\x1b_Ga=T;f=100;AAAA\x1b\\after", "after"},
		{"sos", "\x1bXpayload\x1b\\x", "x"},
		{"pm", "\x1b^payload\x1b\\y", "y"},
		{"two byte escapes", "\x1b7\x1b8\x1bc", ""},
		{"charset designation", "\x1b(Bok", "ok"},
		{"two byte escape before printable", "a\x1bb", "a"},
		{"lone esc at end", "a\x1b", "a"},
		{"lone esc before newline", "a\x1b\nb", "a\nb"},
		{"c0 and del", "a\x00b\x07c\x7fd", "abcd"},
		{"cr dropped", "a\r\nb\rc", "a\nbc"},
		{"tab and newline kept", "a\tb\nc", "a\tb\nc"},
		{"encoded c1 csi", "a\u009b31mb", "a31mb"},
		{"encoded c1 osc", "a\u009d0;title\u0007b", "a0;titleb"},
		{"raw c1 csi", "a\x9b31mb", "ab"},
		{"raw c1 osc", "a\x9d0;title\x07b", "ab"},
		{"raw c1 st", "a\x9cb", "ab"},
		{"truncated csi", "a\x1b[31", "a"},
		{"truncated osc", "a\x1b]0;unterminated", "a"},
		{"truncated dcs", "a\x1bPq#0", "a"},
		{"malformed csi stops at newline", "a\x1b[31\nb", "a\nb"},
		{"invalid utf8", "a" + string([]byte{0xff}) + "b", "a\ufffdb"},
		{"invalid utf8 run", string([]byte{0xff, 0xfe}), "\ufffd\ufffd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, textsafe.Sanitize(tt.in))
		})
	}
}

func TestSanitizeKeepsOrdinaryFormatControls(t *testing.T) {
	// Sanitize is the low-level cleaner: bidi controls are a display problem,
	// so Display/OneLine remove them rather than Sanitize.
	in := "a\u202eb\u200bc\u200d👩\u200d💻"
	require.Equal(t, in, textsafe.Sanitize(in))
}

func TestDisplayStripsDangerousFormatControls(t *testing.T) {
	dangerous := []rune{
		0x00ad, 0x061c, 0x180e, 0x200b, 0x200e, 0x200f, 0x202a, 0x202b,
		0x202c, 0x202d, 0x202e, 0x2060, 0x2066, 0x2069, 0xfeff, 0xfff9,
		0x1d173, 0xe0001, 0xe0041,
	}
	for _, r := range dangerous {
		require.Equal(t, "ab", textsafe.Display("a"+string(r)+"b"), "U+%04X", r)
	}

	// ZWNJ and ZWJ are required for shaping and emoji; keep them.
	for _, in := range []string{
		"👩\u200d💻",
		"می\u200cخواهم",
		"क\u200dष",
	} {
		require.Equal(t, in, textsafe.Display(in))
	}
	require.True(t, utf8.ValidString(textsafe.Display("a\u202e👩\u200d💻b")))
}

func TestOneLineCollapsesWhitespace(t *testing.T) {
	in := "  a\n\tb \u00a0 c\u202e\u200b  "
	require.Equal(t, "a b c", textsafe.OneLine(in))
	require.Equal(t, "tool name", textsafe.OneLine("\x1b]0;title\x07tool\nname"))
	require.Equal(t, "", textsafe.OneLine("\x1b[2J\x00\t\n"))
}

func TestSanitizeKeepSGR(t *testing.T) {
	kept := []string{
		"\x1b[m",
		"\x1b[0m",
		"\x1b[1;31m",
		"\x1b[38;2;255;0;0m",
		"\x1b[38:2::255:0:0m",
	}
	for _, sgr := range kept {
		require.Equal(t, "a"+sgr+"b", textsafe.SanitizeKeepSGR("a"+sgr+"b"), "%q", sgr)
	}

	removed := []string{
		"\x1b[2J",
		"\x1b[?25l",
		"\x1b[31x",
		"\x1b]0;title\x07",
		"\x1bPq#0;2;0;0;0\x1b\\",
		"\x1b_Ga=T\x1b\\",
		"\x1b7",
	}
	for _, seq := range removed {
		require.Equal(t, "ab", textsafe.SanitizeKeepSGR("a"+seq+"b"), "%q", seq)
	}

	// It is a display variant: dangerous format controls go away, ZWJ stays.
	require.Equal(t, "a\x1b[31mb👩\u200d💻", textsafe.SanitizeKeepSGR("a\u202e\x1b[31mb👩\u200d💻"))
}

func TestSanitizeBytesAndStripANSI(t *testing.T) {
	require.Equal(t, []byte("ok"), textsafe.SanitizeBytes([]byte("\x1b[31mok\x1b[0m")))
	require.Equal(t, "ok", textsafe.StripANSI("\x1b]8;;x\x1b\\ok\x1b]8;;\x1b\\"))
}

func TestTruncatedAndMalformedSequencesTerminate(t *testing.T) {
	inputs := []string{
		"\x1b",
		"\x1b[",
		"\x1b[?",
		"\x1b[999999999999999999999999",
		"\x1b]",
		"\x1b]52;c;",
		"\x1bP",
		"\x1bPq",
		"\x1b_",
		"\x1b^",
		"\x1bX",
		"\x1b(",
		"\x1b#",
		"\x1b\x1b",
		"\x1b\n",
		"a\x1b]0;never ended\nnext line",
	}
	for _, in := range inputs {
		got := textsafe.Sanitize(in)
		require.True(t, utf8.ValidString(got), "%q -> %q", in, got)
		require.NotContains(t, got, "\x1b", "%q", in)
		require.Equal(t, got, textsafe.Sanitize(got), "idempotent for %q", in)
	}
}

func TestIdempotence(t *testing.T) {
	inputs := []string{
		"",
		"plain",
		"\x1b[31mred\x1b[0m",
		"\x1b]52;c;SGVsbG8=\x07",
		"\x1bPq#0;2;0;0;0#0~~@@\x1b\\",
		"\x1b_Ga=T;f=100\x1b\\",
		"a\x1b[31\nb",
		"a\u202eb\u200bc👩\u200d💻",
		"a" + string([]byte{0xff, 0xfe}) + "b",
		"\u009b31m\u009d0;t\u0007",
		"a\x9b31m\x9d0;t\x07b",
	}
	for _, in := range inputs {
		once := textsafe.Sanitize(in)
		require.Equal(t, once, textsafe.Sanitize(once), "Sanitize(%q)", in)
		display := textsafe.Display(in)
		require.Equal(t, display, textsafe.Display(display), "Display(%q)", in)
		line := textsafe.OneLine(in)
		require.Equal(t, line, textsafe.OneLine(line), "OneLine(%q)", in)
		sgr := textsafe.SanitizeKeepSGR(in)
		require.Equal(t, sgr, textsafe.SanitizeKeepSGR(sgr), "SanitizeKeepSGR(%q)", in)
	}
}

func TestSanitizeLargeInputIsLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("allocates a few megabytes")
	}
	payload := strings.Repeat("safe text \x1b]52;c;SGVsbG8=\x07 and \x1b[31mcolour\x1b[0m\n", 20000)
	got := textsafe.Sanitize(payload)
	require.NotContains(t, got, "\x1b")
	require.NotContains(t, got, "\x07")
	require.Contains(t, got, "safe text  and colour\n")
	require.Equal(t, got, textsafe.Sanitize(got))
}

func FuzzSanitize(f *testing.F) {
	seeds := []string{
		"",
		"plain",
		"\x1b[31mred\x1b[0m",
		"\x1b]0;title\x07",
		"\x1b]52;c;SGVsbG8=\x07",
		"\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\",
		"\x1bPq#0;2;0;0;0#0~~@@\x1b\\",
		"\x1b_Ga=T;f=100\x1b\\",
		"\x1b[31\n",
		"a\u202eb👩\u200d💻",
		string([]byte{0xff, 0x00, 0x9b, '3', '1', 'm'}),
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, in string) {
		got := textsafe.Sanitize(in)
		require.True(t, utf8.ValidString(got))
		for _, r := range got {
			if r == '\n' || r == '\t' {
				continue
			}
			require.False(t, unicode.IsControl(r), "control rune U+%04X survived", r)
		}
		require.NotContains(t, got, "\x1b")
		require.Equal(t, got, textsafe.Sanitize(got), "Sanitize must be idempotent")

		display := textsafe.Display(in)
		require.True(t, utf8.ValidString(display))
		for _, r := range display {
			if r == '\n' || r == '\t' {
				continue
			}
			require.False(t, unicode.IsControl(r), "control rune U+%04X survived Display", r)
			require.NotEqual(t, '\u202e', r)
			require.NotEqual(t, '\u200b', r)
		}
		require.Equal(t, display, textsafe.Display(display))

		line := textsafe.OneLine(in)
		require.NotContains(t, line, "\n")
		require.NotContains(t, line, "\t")
		require.Equal(t, line, textsafe.OneLine(line))
	})
}

func BenchmarkSanitizePlain(b *testing.B) {
	s := strings.Repeat("ordinary UTF-8 text, no escapes at all. ", 64)
	b.ReportAllocs()
	for b.Loop() {
		if got := textsafe.Sanitize(s); len(got) != len(s) {
			b.Fatal("unexpected length")
		}
	}
}

func BenchmarkSanitizeEscapes(b *testing.B) {
	s := strings.Repeat("safe \x1b[31mred\x1b[0m \x1b]52;c;SGVsbG8=\x07 text\n", 64)
	b.ReportAllocs()
	for b.Loop() {
		_ = textsafe.Sanitize(s)
	}
}

func BenchmarkOneLine(b *testing.B) {
	s := strings.Repeat("  word\n\tword \u202e", 64)
	b.ReportAllocs()
	for b.Loop() {
		_ = textsafe.OneLine(s)
	}
}
