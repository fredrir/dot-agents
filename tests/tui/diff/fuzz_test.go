package diff_test

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/colorprofile"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/textsafe"
	"github.com/fredrir/dot-agents/internal/tui/diff"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func fuzzDiffSeeds() [][2]string {
	return [][2]string{
		{"", ""},
		{"", "fallback/path.go"},
		{"edited internal/tui/diff/diff.go (2 replacements)\n\n" +
			"--- internal/tui/diff/diff.go\n" +
			"+++ internal/tui/diff/diff.go\n" +
			"@@ -10,3 +10,4 @@ func Parse(text string) File {\n" +
			" \tone\n" +
			"-\told\n" +
			"+\tnew\n" +
			"+\textra\n" +
			" \tlast\n", ""},
		{"diff --git a/foo.go b/foo.go\n" +
			"index 1234567..89abcde 100644\n" +
			"--- a/foo.go\n" +
			"+++ b/foo.go\n" +
			"@@ -1,2 +1,2 @@\n" +
			"-old\n" +
			"+new\n" +
			" same\n", ""},
		{"--- \"a/\\x1b[31mred.go\"\n+++ \"b/\\x1b[31mred.go\"\n@@ -1 +1 @@\n-a\n+b\n", "fallback"},
		{"@@ -0,0 +0,0 @@\n+new file\n", ""},
		{"@@ -1,999999999999999999999 +1,2 @@\n-a\n+b\n+c\n", ""},
		{"@@ -1,2 +1,2 @@\n\\ No newline at end of file\n+one\n", ""},
		{"@@ malformed hunk @@\n+++ not a header\n--- not a header\n", ""},
		{"a\r\nb\r\n--- old\r+++ new\r@@ -1 +1 @@\r-x\r+y\r", ""},
		{"\x1b[2J\x1b[H--- a\x00.go\n+++ b\x7f.go\n@@ -1 +1 @@\n-\xff\n+\xfe\n", ""},
		{"--- a\n+++ b\n@@ -1,1 +1,1 @@\n \u202econtext\u200b\n-\u202eold\n+\u200bnew\n", ""},
		{"Binary files a/x and b/x differ\n", ""},
		{"diff --cc merge.go\nindex 1,2..3\n--- a/merge.go\n+++ b/merge.go\n@@@ -1,1 -1,1 +1,1 @@@\n", ""},
	}
}

func FuzzParseWithPath(f *testing.F) {
	for _, seed := range fuzzDiffSeeds() {
		f.Add(seed[0], seed[1])
	}
	f.Fuzz(func(t *testing.T, text, fallback string) {
		file := diff.ParseWithPath(text, fallback)
		fuzzCheckFile(t, file, text)

		// Parse is exactly ParseWithPath with an empty fallback.
		if got, want := diff.Parse(text), diff.ParseWithPath(text, ""); !reflect.DeepEqual(got, want) {
			t.Fatalf("Parse and ParseWithPath disagree for %q", text)
		}
	})
}

func fuzzCheckFile(t *testing.T, file diff.File, text string) {
	t.Helper()
	if file.Added < 0 || file.Removed < 0 || file.Hunks < 0 {
		t.Fatalf("negative counters: %+v", file)
	}
	lines := fuzzInputLines(text)
	var plus, minus, hunks int
	for _, line := range lines {
		if strings.HasPrefix(line, "+") {
			plus++
		}
		if strings.HasPrefix(line, "-") {
			minus++
		}
	}
	if file.Added > plus {
		t.Fatalf("Added=%d exceeds %d input '+' lines", file.Added, plus)
	}
	if file.Removed > minus {
		t.Fatalf("Removed=%d exceeds %d input '-' lines", file.Removed, minus)
	}
	if file.Added+file.Removed > len(file.Lines) {
		t.Fatalf("Added+Removed=%d exceeds %d parsed lines", file.Added+file.Removed, len(file.Lines))
	}

	// Line numbers are only meaningful inside a hunk. Each hunk resets them,
	// and old/new numbers advance by exactly one for every consumed line.
	oldNext, newNext := -1, -1
	for i, line := range file.Lines {
		switch line.Kind {
		case diff.Hunk:
			hunks++
			oldNext, newNext = -1, -1
		case diff.Context:
			fuzzCheckNumber(t, i, line, "old", line.HasOld, line.OldNo, oldNext)
			fuzzCheckNumber(t, i, line, "new", line.HasNew, line.NewNo, newNext)
			oldNext, newNext = line.OldNo+1, line.NewNo+1
		case diff.Add:
			if line.HasOld {
				t.Fatalf("line %d: addition has an old number: %+v", i, line)
			}
			fuzzCheckNumber(t, i, line, "new", line.HasNew, line.NewNo, newNext)
			newNext = line.NewNo + 1
		case diff.Del:
			if line.HasNew {
				t.Fatalf("line %d: deletion has a new number: %+v", i, line)
			}
			fuzzCheckNumber(t, i, line, "old", line.HasOld, line.OldNo, oldNext)
			oldNext = line.OldNo + 1
		default:
			if line.HasOld || line.HasNew || line.OldNo != 0 || line.NewNo != 0 {
				t.Fatalf("line %d: %s carries line numbers: %+v", i, line.Kind, line)
			}
		}
	}
	if file.Hunks != hunks {
		t.Fatalf("Hunks=%d but %d hunk header lines", file.Hunks, hunks)
	}
}

func fuzzCheckNumber(t *testing.T, index int, line diff.Line, side string, has bool, number, next int) {
	t.Helper()
	if !has {
		t.Fatalf("line %d: %s line has no %s number: %+v", index, line.Kind, side, line)
	}
	if number < 0 {
		t.Fatalf("line %d: negative %s number %d", index, side, number)
	}
	if next >= 0 && number != next {
		t.Fatalf("line %d: %s number %d, want %d (%+v)", index, side, number, next, line)
	}
}

// fuzzInputLines mirrors the parser's line normalization so tests can compare
// counters against the input it actually saw.
func fuzzInputLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	for i := range lines {
		lines[i] = textsafe.Sanitize(lines[i])
	}
	return lines
}

func FuzzRender(f *testing.F) {
	seeds := fuzzDiffSeeds()
	widths := []uint8{0, 1, 2, 3, 5, 10, 20, 40, 80, 120, 200}
	for i, seed := range seeds {
		width := widths[i%len(widths)]
		f.Add(seed[0], seed[1], width, uint8(i%17), uint8(i))
	}
	f.Fuzz(func(t *testing.T, text, fallback string, widthArg, previewArg, flagArg uint8) {
		file := diff.ParseWithPath(text, fallback)
		width := int(widthArg) % 201
		opts := diff.Options{
			LineNumbers: flagArg&1 != 0,
			Preview:     int(previewArg) % 20,
			ShowStats:   flagArg&2 != 0,
			TabWidth:    int(flagArg>>2) % 40,
		}
		th := theme.NewForProfile(true, colorprofile.TrueColor)
		lines := diff.Render(th, file, width, opts)
		if width <= 0 {
			if lines != nil {
				t.Fatalf("Render at width %d returned %d lines", width, len(lines))
			}
			return
		}
		for i, line := range lines {
			if !utf8.ValidString(line) {
				t.Fatalf("line %d is not valid UTF-8: %q", i, line)
			}
			if strings.ContainsAny(line, "\r\n") {
				t.Fatalf("line %d contains a newline: %q", i, line)
			}
			if got := xansi.StringWidth(line); got > width {
				t.Fatalf("line %d width %d exceeds %d: %q", i, got, width, line)
			}
			if !fuzzOnlySGR(line) {
				t.Fatalf("line %d contains a non-SGR escape or control: %q", i, line)
			}
		}

		// A nil theme falls back to the zero theme and must keep the same
		// width contract.
		for i, line := range diff.Render(nil, file, width, opts) {
			if got := xansi.StringWidth(line); got > width {
				t.Fatalf("nil theme line %d width %d exceeds %d: %q", i, got, width, line)
			}
			if !fuzzOnlySGR(line) {
				t.Fatalf("nil theme line %d contains a non-SGR escape or control: %q", i, line)
			}
		}
	})
}

// fuzzOnlySGR reports whether s consists of ordinary text (no C0/C1 controls
// or DEL) and well-formed SGR escape sequences only.
func fuzzOnlySGR(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == '\x1b' {
			n := fuzzSGREnd(s[i:])
			if n <= 0 {
				return false
			}
			i += n
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return false
		}
		i += size
	}
	return true
}

// fuzzSGREnd returns the byte length of an SGR sequence at the start of s.
func fuzzSGREnd(s string) int {
	if len(s) < 3 || s[0] != 0x1b || s[1] != '[' {
		return 0
	}
	for i := 2; i < len(s); i++ {
		switch c := s[i]; {
		case c == 'm':
			return i + 1
		case c >= '0' && c <= '9', c == ';', c == ':':
		default:
			return 0
		}
	}
	return 0
}
