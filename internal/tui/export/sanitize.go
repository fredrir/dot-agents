package export

import (
	"strings"
	"unicode/utf8"

	xansi "github.com/charmbracelet/x/ansi"
)

// clean removes terminal escape sequences and control characters. Newlines and
// tabs survive; carriage returns and every other C0/C1 control do not. Nothing
// written by the Markdown or HTML exporters can therefore contain a live
// OSC/CSI/ESC sequence.
func clean(s string) string {
	if plainText(s) {
		// Nothing to strip: return the caller's string without copying. This
		// is the common path for tool output and is what keeps a large text
		// export allocation-light.
		return s
	}
	s = xansi.Strip(s)
	var b strings.Builder
	b.Grow(len(s))
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == 0x1b {
			// xansi.Strip normally consumes whole sequences. This fallback
			// keeps stray or malformed sequences from leaking through.
			i = skipEscape(runes, i+1)
			continue
		}
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r == '\r':
			// CRLF (and stray CR) becomes LF/removed.
		case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f:
			// Other C0/C1 controls and DEL.
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// plainText reports whether s is valid UTF-8 without escape sequences, C0/C1
// controls or DEL, i.e. clean would return it unchanged. Newlines and tabs are
// allowed.
func plainText(s string) bool {
	nonASCII := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		switch {
		case b == '\n' || b == '\t':
		case b < 0x20 || b == 0x7f:
			return false
		case b >= 0x80:
			// C1 controls are encoded as C2 80..9F in UTF-8.
			if b == 0xC2 && i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9F {
				return false
			}
			nonASCII = true
		}
	}
	return !nonASCII || utf8.ValidString(s)
}

// skipEscape consumes the body of an escape sequence starting at i and returns
// the index of its last byte.
func skipEscape(runes []rune, i int) int {
	if i >= len(runes) {
		return i
	}
	switch runes[i] {
	case '[': // CSI: parameters/intermediates then a final byte 0x40-0x7e
		for i++; i < len(runes); i++ {
			if runes[i] >= 0x40 && runes[i] <= 0x7e {
				return i
			}
		}
		return len(runes) - 1
	case ']', 'P', 'X', '^', '_': // OSC/DCS/SOS/PM/APC: terminated by BEL or ST
		for i++; i < len(runes); i++ {
			if runes[i] == 0x07 {
				return i
			}
			if runes[i] == 0x1b && i+1 < len(runes) && runes[i+1] == '\\' {
				return i + 1
			}
		}
		return len(runes) - 1
	default:
		return i
	}
}

// oneLine collapses all whitespace (including newlines) into single spaces. It
// is used for headers such as tool names, summaries and document titles.
func oneLine(s string) string {
	return strings.Join(strings.Fields(clean(s)), " ")
}

// indent prefixes every non-empty line with prefix. Empty lines are left empty
// so blank lines in tool output keep their shape.
func indent(lines []string, prefix string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		if line == "" {
			out[i] = ""
			continue
		}
		out[i] = prefix + line
	}
	return out
}

// trimRightLines removes terminal padding from rendered lines while preserving
// intentional leading indentation.
func trimRightLines(lines []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = strings.TrimRight(line, " \t")
	}
	return out
}
