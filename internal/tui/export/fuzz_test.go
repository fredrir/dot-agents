package export

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

func fuzzCleanSeeds() []string {
	return []string{
		"",
		"plain text\nwith\ttab",
		"\x1b[31mred\x1b[0m",
		"\x1b]0;title\x07body",
		"\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\",
		"\x1bPq#0;2;0;0;0#0~~@@\x1b\\ok",
		"\x1b_Ga=T;f=100\x1b\\after",
		"a\r\nb\rc",
		"\x1b[31",             // truncated CSI
		"\x1b]0;unterminated", // truncated OSC
		"a\x00b\x07c\x7fd",
		"a\x9b31mb",
		"bad \xff\xfe utf8",
		"a\u202eb\u200bc👩\u200d💻",
		"café 世界 🚀",
	}
}

func FuzzClean(f *testing.F) {
	for _, seed := range fuzzCleanSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := clean(s)
		if !utf8.ValidString(out) {
			t.Fatalf("clean(%q) is not valid UTF-8: %q", s, out)
		}
		fuzzExportCheckControls(t, "clean", out)
		if strings.ContainsRune(out, '\r') {
			t.Fatalf("clean kept CR: %q -> %q", s, out)
		}
		if again := clean(out); again != out {
			t.Fatalf("clean is not idempotent: %q -> %q -> %q", s, out, again)
		}
		if !plainText(out) {
			t.Fatalf("plainText(clean(%q)) is false: %q", s, out)
		}
		if oneLine(out) != oneLine(s) {
			t.Fatalf("oneLine(clean(%q)) != oneLine(%q)", s, s)
		}
		if strings.Count(out, "\n") > strings.Count(s, "\n") {
			t.Fatalf("clean introduced a newline: %q -> %q", s, out)
		}
		if strings.Count(out, "\t") > strings.Count(s, "\t") {
			t.Fatalf("clean introduced a tab: %q -> %q", s, out)
		}
	})
}

func fuzzExportCheckControls(t *testing.T, fn, out string) {
	t.Helper()
	for i := 0; i < len(out); {
		r, size := utf8.DecodeRuneInString(out[i:])
		if r == utf8.RuneError && size == 1 {
			t.Fatalf("%s left an invalid byte at %d: %q", fn, i, out)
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

func FuzzFilename(f *testing.F) {
	seeds := []string{
		"",
		"Transcript",
		"untitled",
		"../etc/passwd",
		`..\..\windows\system32`,
		"/absolute/path",
		"a/b\\c",
		".",
		"..",
		"a..b",
		".hidden",
		"trailing.",
		"CON",
		"café 世界 🚀",
		"👩\u200d💻",
		"\x1b[31mred\x1b[0m",
		"a:b*c?d\"e<f>g|h",
		"line\nbreak\ttab",
		strings.Repeat("x", 4096),
	}
	for _, seed := range seeds {
		f.Add(seed, uint8(0))
		f.Add(seed, uint8(3))
	}
	f.Fuzz(func(t *testing.T, title string, formatArg uint8) {
		slugged := slug(title)
		if slugged == "" {
			t.Fatalf("slug(%q) is empty", title)
		}
		if !utf8.ValidString(slugged) {
			t.Fatalf("slug(%q) is not valid UTF-8: %q", title, slugged)
		}
		if got := []rune(slugged); len(got) > maxSlugRunes {
			t.Fatalf("slug(%q) has %d runes, want at most %d", title, len(got), maxSlugRunes)
		}
		if strings.HasPrefix(slugged, "-") || strings.HasSuffix(slugged, "-") || strings.Contains(slugged, "--") {
			t.Fatalf("slug(%q) = %q has an edge or doubled dash", title, slugged)
		}
		for _, r := range slugged {
			if r != '-' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
				t.Fatalf("slug(%q) = %q contains %q", title, slugged, r)
			}
		}
		if again := slug(slugged); again != slugged {
			t.Fatalf("slug is not idempotent: %q -> %q -> %q", title, slugged, again)
		}

		at := time.Date(2026, 2, 3, 14, 5, 6, 0, time.UTC)
		format := Format(formatArg)
		name := Filename(title, format, at)
		if name == "" {
			t.Fatalf("Filename(%q, %d) is empty", title, formatArg)
		}
		if filepath.Base(name) != name || filepath.Clean(name) != name {
			t.Fatalf("Filename(%q, %d) = %q is not a clean base name", title, formatArg, name)
		}
		if strings.ContainsAny(name, `/\`) {
			t.Fatalf("Filename(%q, %d) = %q contains a separator", title, formatArg, name)
		}
		if strings.ContainsAny(name, ":*?\"<>|") || strings.ContainsRune(name, 0) {
			t.Fatalf("Filename(%q, %d) = %q contains an unsafe character", title, formatArg, name)
		}
		if name == "." || name == ".." || strings.HasPrefix(name, ".") {
			t.Fatalf("Filename(%q, %d) = %q is a dot entry", title, formatArg, name)
		}
		if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
			t.Fatalf("Filename(%q, %d) = %q ends with a dot or space", title, formatArg, name)
		}
		if !utf8.ValidString(name) {
			t.Fatalf("Filename(%q, %d) is not valid UTF-8: %q", title, formatArg, name)
		}
		if len(name) > 255 {
			t.Fatalf("Filename(%q, %d) is %d bytes, want at most 255", title, formatArg, len(name))
		}
		if strings.Count(name, ".") != 1 {
			t.Fatalf("Filename(%q, %d) = %q has more than one dot", title, formatArg, name)
		}
		wantExt := ".txt"
		switch format {
		case Markdown:
			wantExt = ".md"
		case HTML:
			wantExt = ".html"
		case Text:
			// Plain text keeps the default suffix.
		}
		if !strings.HasSuffix(name, wantExt) {
			t.Fatalf("Filename(%q, %d) = %q, want suffix %q", title, formatArg, name, wantExt)
		}
	})
}
