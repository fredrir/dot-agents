package textsafe_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/textsafe"
)

// fuzzSeeds are realistic and adversarial inputs: escape sequences of every
// kind, malformed/truncated sequences, invalid UTF-8 and Unicode format
// controls. They run as ordinary tests and seed the fuzz corpus.
func fuzzSeeds() []string {
	return []string{
		"",
		"plain text with spaces",
		"line one\nline two\twith tab",
		"\x1b[31mred\x1b[0m and \x1b[1mbold\x1b[0m",
		"\x1b]0;window title\x07body",
		"\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\",
		"\x1bPq#0;2;0;0;0#0~~@@\x1b\\ok",
		"\x1b_Ga=T;f=100;AAAA\x1b\\after",
		"\x1b[?25lhidden\x1b[?25h",
		"\x1b[2J\x1b[H",
		"a\r\nb\rc",
		"lone \x1b",
		"lone \x1b\nnext",
		"\x1b[31",                  // truncated CSI
		"\x1b]0;unterminated",      // truncated OSC
		"a\x1b[31\nb",              // malformed CSI with newline
		"a\x00b\x07c\x7fd",         // C0 and DEL
		"\u009b31m encoded C1 CSI", // C1 introducer encoded as UTF-8
		"\x9b31m raw C1 CSI",       // raw 8-bit C1 introducer
		"\x9d0;title\x07 raw OSC",
		"a\u202eb\u200bc\u200e\u200fd",
		"👩\u200d💻 می\u200cخواهم क\u200dष",
		"café 世界 🚀 e\u0301",
		"bad \xff\xfe utf8",
		"mixed \x1b[38;2;255;0;0mcolour\x1b[0m and \u202eRTL\u202c",
	}
}

func FuzzSanitizeInvariants(f *testing.F) {
	for _, seed := range fuzzSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := textsafe.Sanitize(s)
		assertUnsafeFree(t, "Sanitize", out, false)
		if !utf8.ValidString(out) {
			t.Fatalf("Sanitize(%q) is not valid UTF-8", s)
		}
		if again := textsafe.Sanitize(out); again != out {
			t.Fatalf("Sanitize is not idempotent: %q -> %q -> %q", s, out, again)
		}
		if strings.Count(out, "\n") > strings.Count(s, "\n") {
			t.Fatalf("Sanitize introduced a newline: %q -> %q", s, out)
		}
		if strings.Count(out, "\t") > strings.Count(s, "\t") {
			t.Fatalf("Sanitize introduced a tab: %q -> %q", s, out)
		}
		if plainFuzzInput(s) && out != s {
			t.Fatalf("Sanitize changed plain input: %q -> %q", s, out)
		}
		if textsafe.StripANSI(s) != out {
			t.Fatalf("StripANSI differs from Sanitize for %q", s)
		}
		if string(textsafe.SanitizeBytes([]byte(s))) != out {
			t.Fatalf("SanitizeBytes differs from Sanitize for %q", s)
		}
		// Width helpers must at least accept every sanitized result.
		if width := xansi.StringWidth(out); width < 0 {
			t.Fatalf("negative width %d for %q", width, out)
		}
	})
}

func FuzzDisplay(f *testing.F) {
	for _, seed := range fuzzSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := textsafe.Display(s)
		assertUnsafeFree(t, "Display", out, false)
		if !utf8.ValidString(out) {
			t.Fatalf("Display(%q) is not valid UTF-8", s)
		}
		if again := textsafe.Display(out); again != out {
			t.Fatalf("Display is not idempotent: %q -> %q -> %q", s, out, again)
		}
		if again := textsafe.Sanitize(out); again != out {
			t.Fatalf("Display output is not Sanitize-stable: %q -> %q", out, again)
		}
		// Sanitizing first then stripping format controls must give the same
		// display text as doing both in one pass.
		if viaSanitize := textsafe.Display(textsafe.Sanitize(s)); viaSanitize != out {
			t.Fatalf("Display(Sanitize(%q)) = %q, want %q", s, viaSanitize, out)
		}
		if strings.Count(out, "\n") > strings.Count(s, "\n") {
			t.Fatalf("Display introduced a newline: %q -> %q", s, out)
		}
		if strings.Count(out, "\t") > strings.Count(s, "\t") {
			t.Fatalf("Display introduced a tab: %q -> %q", s, out)
		}
	})
}

func FuzzOneLine(f *testing.F) {
	for _, seed := range fuzzSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := textsafe.OneLine(s)
		assertUnsafeFree(t, "OneLine", out, false)
		if !utf8.ValidString(out) {
			t.Fatalf("OneLine(%q) is not valid UTF-8", s)
		}
		if again := textsafe.OneLine(out); again != out {
			t.Fatalf("OneLine is not idempotent: %q -> %q -> %q", s, out, again)
		}
		if strings.ContainsAny(out, "\n\r\t") {
			t.Fatalf("OneLine kept whitespace: %q", out)
		}
		if strings.HasPrefix(out, " ") || strings.HasSuffix(out, " ") || strings.Contains(out, "  ") {
			t.Fatalf("OneLine did not collapse spaces: %q", out)
		}
		if out != textsafe.OneLine(textsafe.Sanitize(s)) {
			t.Fatalf("OneLine(Sanitize(%q)) != OneLine(%q)", s, s)
		}
	})
}

func FuzzSanitizeKeepSGR(f *testing.F) {
	for _, seed := range fuzzSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := textsafe.SanitizeKeepSGR(s)
		assertUnsafeFree(t, "SanitizeKeepSGR", out, true)
		if !utf8.ValidString(out) {
			t.Fatalf("SanitizeKeepSGR(%q) is not valid UTF-8", s)
		}
		if again := textsafe.SanitizeKeepSGR(out); again != out {
			t.Fatalf("SanitizeKeepSGR is not idempotent: %q -> %q -> %q", s, out, again)
		}
		// Removing the retained SGR sequences gives exactly the display text:
		// only well-formed SGR survives and format controls are stripped.
		if plain := textsafe.Sanitize(out); plain != textsafe.Display(s) {
			t.Fatalf("Sanitize(SanitizeKeepSGR(%q)) = %q, want %q", s, plain, textsafe.Display(s))
		}
		if strings.Count(out, "\n") > strings.Count(s, "\n") {
			t.Fatalf("SanitizeKeepSGR introduced a newline: %q -> %q", s, out)
		}
		if strings.Count(out, "\t") > strings.Count(s, "\t") {
			t.Fatalf("SanitizeKeepSGR introduced a tab: %q -> %q", s, out)
		}
	})
}

// assertUnsafeFree checks that out contains no raw ESC (unless keepSGR allows
// well-formed SGR sequences), no C0/C1 controls and no DEL. Newlines and tabs
// are the only permitted controls.
func assertUnsafeFree(t *testing.T, fn, out string, keepSGR bool) {
	t.Helper()
	if !utf8.ValidString(out) {
		t.Fatalf("%s produced invalid UTF-8: %q", fn, out)
	}
	for i := 0; i < len(out); {
		r, size := utf8.DecodeRuneInString(out[i:])
		if r == utf8.RuneError && size == 1 {
			t.Fatalf("%s produced an invalid byte at %d: %q", fn, i, out)
		}
		if r == '\x1b' {
			if !keepSGR {
				t.Fatalf("%s left an escape at %d: %q", fn, i, out)
			}
			n := fuzzSGRLen(out[i:])
			if n <= 0 {
				t.Fatalf("%s left a non-SGR escape at %d: %q", fn, i, out)
			}
			i += n
			continue
		}
		if r == '\n' || r == '\t' {
			i += size
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			t.Fatalf("%s left control U+%04X at %d: %q", fn, r, i, out)
		}
		i += size
	}
}

// fuzzSGRLen returns the byte length of a well-formed SGR sequence at the
// start of s, or 0 when s does not start with one.
func fuzzSGRLen(s string) int {
	if len(s) < 3 || s[0] != 0x1b || s[1] != '[' {
		return 0
	}
	for i := 2; i < len(s); i++ {
		c := s[i]
		switch {
		case c == 'm':
			return i + 1
		case c >= '0' && c <= '9', c == ';', c == ':':
			continue
		default:
			return 0
		}
	}
	return 0
}

// plainFuzzInput reports whether Sanitize must return s unchanged: valid UTF-8
// with no escape, C0 (except newline/tab), C1 or DEL bytes/runes.
func plainFuzzInput(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
		case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f:
			return false
		}
	}
	return true
}
