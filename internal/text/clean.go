// Package text prepares text that passes from one agent to another.
package text

import (
	"regexp"
	"strings"
	"unicode"
)

var ansi = regexp.MustCompile(`\x1b\][\s\S]*?(?:\x07|\x1b\\|\x{9c})|[\x1b\x{9b}][\[\]()#;?]*(?:\d{1,4}(?:[;:]\d{0,4})*)?[\dA-PR-TZcf-nq-uy=><~]`)

var newlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// Clean removes terminal escapes and characters a reader cannot see. Workers read untrusted
// pages and files, and what they pass on ends up in another model and in the terminal.
func Clean(s string) string {
	s = newlines.Replace(ansi.ReplaceAllString(strings.ToValidUTF8(s, "\uFFFD"), ""))
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Other_Default_Ignorable_Code_Point) {
			return -1
		}
		return r
	}, s))
}
