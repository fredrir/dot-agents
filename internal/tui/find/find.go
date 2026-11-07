// Package find is the search engine behind transcript search and the searchable prompt
// history picker.
//
// It is independent of the transcript and app packages so both can depend on it without
// creating an import cycle. Rendering-related helpers (Highlight and FilterHistory) are
// included here too, because search overlays and the composer need them without pulling in
// the transcript renderer.
//
// # Offsets
//
// Every offset in this package is a rune offset into the text with ANSI escape sequences
// removed (the visible text). That is true for the spans returned by Query.Match and
// State.Spans as well as for Match.Start and Match.End. Match and Search accept lines that
// still contain ANSI styling (for example glamour output): escape sequences are stripped
// before matching, so the returned offsets line up with Highlight, which re-inserts styling
// around visible runes.
//
// # Zero-width matches
//
// Regular expressions can match the empty string (^, \b, ...). Such matches cannot be
// highlighted or stepped through, so they are ignored.
package find

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	xansi "github.com/charmbracelet/x/ansi"
)

// Query is a compiled search pattern. Use Compile to build one; the zero value and any
// Query with an empty Text match nothing.
type Query struct {
	// Text is the pattern exactly as the user typed it.
	Text string
	// CaseSensitive disables Unicode case folding when false.
	CaseSensitive bool
	// Regex treats Text as a regular expression instead of a literal string.
	Regex bool

	compiled *regexp.Regexp
}

// Compile builds a Query. An empty text compiles to a Query that matches nothing and
// returns no error. Literal text is quoted, so regexp metacharacters have no special
// meaning unless regex is true.
func Compile(text string, caseSensitive, regex bool) (Query, error) {
	q := Query{Text: text, CaseSensitive: caseSensitive, Regex: regex}
	if text == "" {
		return q, nil
	}
	re, err := q.expression()
	if err != nil {
		return q, fmt.Errorf("search pattern %q: %w", text, err)
	}
	q.compiled = re
	return q, nil
}

// expression returns the regular expression for q, compiling it on demand when q was not
// built with Compile, was built by hand, or had its exported fields changed afterwards. A
// nil expression matches nothing.
func (q Query) expression() (*regexp.Regexp, error) {
	if q.Text == "" {
		return nil, nil
	}
	source := q.Text
	if !q.Regex {
		source = regexp.QuoteMeta(source)
	}
	if !q.CaseSensitive {
		source = "(?i)" + source
	}
	if q.compiled != nil && q.compiled.String() == source {
		return q.compiled, nil
	}
	return regexp.Compile(source)
}

// Match returns the non-overlapping rune spans of q in line, in order. The line may
// contain ANSI escape sequences; they are ignored and do not count towards the offsets.
// Each span is a half-open [start, end) pair suitable for Highlight.
func (q Query) Match(line string) [][2]int {
	if q.Text == "" {
		return nil
	}
	re, err := q.expression()
	if err != nil || re == nil {
		return nil
	}
	return runeSpans(plainText(line), re)
}

// runeSpans converts the regexp byte matches in plain to rune offsets.
func runeSpans(plain string, re *regexp.Regexp) [][2]int {
	locs := re.FindAllStringIndex(plain, -1)
	if len(locs) == 0 {
		return nil
	}
	spans := make([][2]int, 0, len(locs))
	prevByte, prevRune := 0, 0
	for _, loc := range locs {
		start := prevRune + utf8.RuneCountInString(plain[prevByte:loc[0]])
		end := start + utf8.RuneCountInString(plain[loc[0]:loc[1]])
		if loc[0] != loc[1] {
			spans = append(spans, [2]int{start, end})
		}
		prevByte, prevRune = loc[1], end
	}
	if len(spans) == 0 {
		return nil
	}
	return spans
}

// plainText removes ANSI escape sequences when the string has any. Callers already pass
// plain text most of the time, so the common path avoids the extra allocation.
func plainText(s string) string {
	if strings.IndexByte(s, 0x1b) < 0 {
		return s
	}
	return xansi.Strip(s)
}
