package find_test

import (
	"reflect"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/find"
)

func fuzzFindSeeds() [][3]any {
	return [][3]any{
		{"foo", "Foo bar foo", false},
		{"foo", "FOO BAR", true},
		{"", "anything", false},
		{"a+", "baaaac", true},
		{"^", "line", false},
		{`\b`, "word boundary", false},
		{`\d+`, "x12 y345", false},
		{"(", "invalid regex", true},
		{"[", "[", true},
		{"é", "café éé", true},
		{"👩\u200d💻", "x👩\u200d💻y", true},
		{"\x1b[31m", "\x1b[31mfoo\x1b[0m bar", false},
		{"foo|bar", "\x1b[31mfoo\x1b[0m bar", true},
	}
}

func fuzzHighlightStyle() lipgloss.Style {
	return lipgloss.NewStyle().
		Background(lipgloss.Color("#ffcc00")).
		Foreground(lipgloss.Color("#000000")).
		Bold(true)
}

func FuzzCompileMatchHighlight(f *testing.F) {
	for _, seed := range fuzzFindSeeds() {
		f.Add(seed[0].(string), seed[1].(string), seed[2].(bool), false, 1)
		f.Add(seed[0].(string), seed[1].(string), seed[2].(bool), true, -1)
	}
	f.Fuzz(func(t *testing.T, query, line string, caseSensitive, regex bool, delta int) {
		q, err := find.Compile(query, caseSensitive, regex)
		spans := q.Match(line)
		if err != nil {
			if spans != nil {
				t.Fatalf("invalid pattern %q returned spans %v", query, spans)
			}
		}

		// Match offsets are rune offsets into find's plain text, which is the
		// raw line when it has no ESC (xansi.Strip would drop invalid UTF-8).
		plain := fuzzFindPlain(line)
		runes := []rune(plain)
		prevEnd := 0
		for _, span := range spans {
			start, end := span[0], span[1]
			if start < 0 || end > len(runes) || start >= end {
				t.Fatalf("span %v out of range for %q (%d runes)", span, plain, len(runes))
			}
			if start < prevEnd {
				t.Fatalf("spans overlap or are unsorted: %v", spans)
			}
			prevEnd = end
		}
		if len(spans) > len(runes) {
			t.Fatalf("%d spans for %d runes", len(spans), len(runes))
		}

		style := fuzzHighlightStyle()
		visible := fuzzFindVisible(line)
		if got := fuzzFindVisible(find.Highlight(line, spans, style)); got != visible {
			t.Fatalf("Highlight changed visible text: %q -> %q", visible, got)
		}
		// Highlight accepts unsorted, overlapping, negative and out-of-range
		// spans; it must clamp them and still preserve every visible byte.
		weird := [][2]int{{-10, -1}, {0, 0}, {len(runes) - 1, len(runes) + 10}, {-1, len(runes) + 1}}
		if got := fuzzFindVisible(find.Highlight(line, weird, style)); got != visible {
			t.Fatalf("Highlight with adversarial spans changed text: %q -> %q", visible, got)
		}
	})
}

func FuzzState(f *testing.F) {
	for _, seed := range fuzzFindSeeds() {
		f.Add(seed[0].(string), seed[1].(string), seed[2].(bool), false, 7)
		f.Add(seed[0].(string), seed[1].(string), seed[2].(bool), true, -7)
	}
	f.Fuzz(func(t *testing.T, query, line string, caseSensitive, regex bool, delta int) {
		lines := []string{line, "\x1b[31m" + line + "\x1b[0m", ""}
		s := find.State{}
		s.Query = find.Query{Text: query, CaseSensitive: caseSensitive, Regex: regex}
		s.Search(lines)

		compiled, compileErr := find.Compile(query, caseSensitive, regex)
		if compileErr != nil {
			if s.Err == nil {
				t.Fatalf("Search(%q) did not report the regexp error", query)
			}
			if len(s.Matches) != 0 || s.Current != 0 {
				t.Fatalf("failed search kept matches: %+v", s)
			}
			if _, ok := s.CurrentMatch(); ok {
				t.Fatalf("failed search has a current match: %+v", s)
			}
			if one, total := s.Count(); one != 0 || total != 0 {
				t.Fatalf("failed search Count = %d, %d", one, total)
			}
			s.Next(delta)
			if s.Current != 0 {
				t.Fatalf("failed search Next moved Current to %d", s.Current)
			}
			return
		}
		if s.Err != nil {
			t.Fatalf("Search(%q) returned unexpected error: %v", query, s.Err)
		}
		if s.Query.Text != query || s.Query.CaseSensitive != caseSensitive || s.Query.Regex != regex {
			t.Fatalf("Search changed the query: %+v", s.Query)
		}
		if got, want := s.Open, query != ""; got != want {
			t.Fatalf("Open = %v, want %v", got, want)
		}

		// Matches are sorted by line and start offset, non-overlapping within
		// a line and fully inside the ANSI-stripped rune range.
		if len(s.Matches) > 0 {
			if s.Current < 0 || s.Current >= len(s.Matches) {
				t.Fatalf("Current %d out of range for %d matches", s.Current, len(s.Matches))
			}
		} else if s.Current != 0 {
			t.Fatalf("no matches but Current = %d", s.Current)
		}
		prevLine, prevEnd := -1, 0
		for i, match := range s.Matches {
			if match.Line < 0 || match.Line >= len(lines) {
				t.Fatalf("match %d has line %d", i, match.Line)
			}
			plain := fuzzFindPlain(lines[match.Line])
			runes := []rune(plain)
			if match.Start < 0 || match.End > len(runes) || match.Start >= match.End {
				t.Fatalf("match %d range [%d,%d) outside %d runes", i, match.Start, match.End, len(runes))
			}
			if match.Text != string(runes[match.Start:match.End]) {
				t.Fatalf("match %d text %q, want %q", i, match.Text, string(runes[match.Start:match.End]))
			}
			if match.Line < prevLine || (match.Line == prevLine && match.Start < prevEnd) {
				t.Fatalf("matches are unsorted or overlap at %d: %+v", i, s.Matches)
			}
			prevLine, prevEnd = match.Line, match.End
		}
		if one, total := s.Count(); total != len(s.Matches) {
			t.Fatalf("Count total %d != %d matches", total, len(s.Matches))
		} else if total > 0 && (one < 1 || one > total) {
			t.Fatalf("Count position %d outside 1..%d", one, total)
		} else if total == 0 && one != 0 {
			t.Fatalf("Count position %d with no matches", one)
		}
		if match, ok := s.CurrentMatch(); ok {
			if !reflect.DeepEqual(match, s.Matches[s.Current]) {
				t.Fatalf("CurrentMatch = %+v, want %+v", match, s.Matches[s.Current])
			}
		} else if len(s.Matches) != 0 {
			t.Fatalf("CurrentMatch missing for %d matches", len(s.Matches))
		}

		// Spans are exactly the matches for a line, ordered and in range.
		for index := range lines {
			runes := []rune(fuzzFindPlain(lines[index]))
			spans := s.Spans(index)
			prev := 0
			var want [][2]int
			for _, match := range s.Matches {
				if match.Line == index {
					want = append(want, [2]int{match.Start, match.End})
				}
			}
			if !reflect.DeepEqual(spans, want) {
				t.Fatalf("Spans(%d) = %v, want %v", index, spans, want)
			}
			for _, span := range spans {
				if span[0] < 0 || span[1] > len(runes) || span[0] >= span[1] || span[0] < prev {
					t.Fatalf("Spans(%d) has bad span %v for %d runes", index, span, len(runes))
				}
				prev = span[1]
			}
		}

		// Next wraps in both directions without leaving the valid range.
		n := len(s.Matches)
		start := s.Current
		if n == 0 {
			s.Next(delta)
			if s.Current != 0 {
				t.Fatalf("Next on empty matches set Current = %d", s.Current)
			}
			return
		}
		for _, step := range []int{0, n, -n} {
			s.Next(step)
			if s.Current != start {
				t.Fatalf("Next(%d) moved Current from %d to %d", step, start, s.Current)
			}
		}
		s.Next(1)
		if want := (start + 1) % n; s.Current != want {
			t.Fatalf("Next(1) = %d, want %d", s.Current, want)
		}
		s.Next(-1)
		if s.Current != start {
			t.Fatalf("Next(-1) = %d, want %d", s.Current, start)
		}
		s.Next(delta)
		want := (start + delta%n) % n
		if want < 0 {
			want += n
		}
		if s.Current != want {
			t.Fatalf("Next(%d) = %d, want %d", delta, s.Current, want)
		}

		// Re-running the same search keeps the same matches and selection.
		before := s
		before.Matches = append([]find.Match(nil), s.Matches...)
		s.Search(lines)
		if !reflect.DeepEqual(s.Matches, before.Matches) {
			t.Fatalf("Search is not idempotent for %q", query)
		}
		if s.Current != before.Current {
			t.Fatalf("Search moved Current from %d to %d", before.Current, s.Current)
		}

		// Compile's own match result must agree with the state snapshot.
		for index, raw := range lines {
			plain := fuzzFindPlain(raw)
			if got, want := compiled.Match(plain), s.Spans(index); !reflect.DeepEqual(fuzzStateSpans(got), want) {
				t.Fatalf("compiled.Match(%q) = %v, state spans %v", plain, got, want)
			}
		}
	})
}

func fuzzStateSpans(spans [][2]int) [][2]int {
	if len(spans) == 0 {
		return nil
	}
	return spans
}

// fuzzFindPlain mirrors find's plainText: the raw line is used when it has no
// ESC, and xansi.Strip otherwise. Calling xansi.Strip unconditionally would
// drop invalid UTF-8 that Match still counts as one rune per byte.
func fuzzFindPlain(s string) string {
	if strings.IndexByte(s, 0x1b) < 0 {
		return s
	}
	return xansi.Strip(s)
}

// fuzzFindVisible removes ANSI sequences byte-for-byte while preserving
// invalid UTF-8, matching the chunks Highlight tokenizes.
func fuzzFindVisible(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			i += fuzzFindEscapeLen(s[i:])
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// fuzzFindEscapeLen mirrors find.escapeLen.
func fuzzFindEscapeLen(s string) int {
	if len(s) < 2 {
		return len(s)
	}
	switch s[1] {
	case '[':
		for i := 2; i < len(s); i++ {
			b := s[i]
			if b >= 0x40 && b <= 0x7e {
				return i + 1
			}
			if b < 0x20 || b > 0x3f {
				return i
			}
		}
		return len(s)
	case ']', 'P', 'X', '^', '_':
		for i := 2; i < len(s); i++ {
			if s[i] == 0x07 {
				return i + 1
			}
			if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
				return i + 2
			}
		}
		return len(s)
	case '(', ')', '*', '+', '-', '.', '/', '#', '%':
		if len(s) >= 3 {
			return 3
		}
		return len(s)
	default:
		return 2
	}
}
