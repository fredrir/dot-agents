package export

import (
	"strings"

	xansi "github.com/charmbracelet/x/ansi"
)

// clean removes terminal escape sequences and control characters. Newlines and
// tabs survive; carriage returns and every other C0/C1 control do not. Nothing
// written by the Markdown or HTML exporters can therefore contain a live
// OSC/CSI/ESC sequence.
func clean(s string) string {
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
