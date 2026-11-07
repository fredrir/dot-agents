package find

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	xansi "github.com/charmbracelet/x/ansi"
)

type Query struct {
	Text string
	CaseSensitive bool
	Regex bool

	compiled *regexp.Regexp
}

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

func plainText(s string) string {
	if strings.IndexByte(s, 0x1b) < 0 {
		return s
	}
	return xansi.Strip(s)
}
