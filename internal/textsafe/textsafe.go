// Package textsafe removes terminal escape sequences and control characters
// from untrusted text before it is written to a terminal, a notification
// daemon or a document.
//
// [Sanitize] is the conservative baseline: escape sequences (CSI, OSC, DCS,
// APC, SOS, PM, two-byte escapes and lone ESC) and C0/C1/DEL controls are
// dropped, while newlines, tabs and ordinary Unicode survive. [Display] also
// removes Unicode format controls that can reorder or hide text (bidi
// overrides, zero-width spaces, tag characters), but keeps ZWNJ and ZWJ so
// Persian/Indic text and emoji sequences still render. [OneLine] is [Display]
// with all whitespace collapsed into single spaces. [SanitizeKeepSGR] keeps
// only well-formed SGR colour/attribute sequences, for callers that want
// styled tool output without exposing other escapes.
//
// Invalid UTF-8 is replaced with U+FFFD, so every result is valid UTF-8.
// Malformed or truncated escape sequences are consumed without panicking or
// looping; an unterminated string sequence (OSC/DCS/APC/...) is dropped to the
// end of the input.
package textsafe

import (
	"strings"
	"unicode/utf8"
)

const (
	esc = 0x1b
	bel = 0x07
	st  = 0x9c
)

type options struct {
	keepSGR   bool
	stripForm bool
}

// Sanitize drops terminal escape sequences, C0/C1 controls and DEL from s.
// Newlines and tabs are preserved; invalid UTF-8 becomes U+FFFD. Unicode
// format controls (including bidi overrides) are preserved: use [Display] when
// text is shown to a person.
func Sanitize(s string) string { return clean(s, options{}) }

// Display is Sanitize for human-facing text: it additionally removes
// dangerous Unicode format controls (bidi overrides, zero-width spaces, BOM,
// tag characters). ZWNJ (U+200C) and ZWJ (U+200D) are kept because they are
// required for correct Persian/Indic shaping and emoji sequences.
func Display(s string) string { return clean(s, options{stripForm: true}) }

// OneLine is Display with every run of whitespace collapsed into one space and
// leading/trailing whitespace removed. It is meant for table cells, titles and
// other single-line fields.
func OneLine(s string) string { return strings.Join(strings.Fields(Display(s)), " ") }

// SanitizeKeepSGR behaves like [Display] but keeps well-formed SGR sequences
// (CSI with a final 'm' and only digits, ';' or ':' as parameters). Every
// other escape sequence is removed. It is intended for styled tool output that
// is rendered by a trusted terminal UI.
func SanitizeKeepSGR(s string) string { return clean(s, options{keepSGR: true, stripForm: true}) }

// SanitizeBytes is Sanitize for a byte slice.
func SanitizeBytes(b []byte) []byte { return []byte(Sanitize(string(b))) }

// StripANSI is an alias for Sanitize. It is named for callers that already
// think of escape sequences as ANSI codes.
func StripANSI(s string) string { return Sanitize(s) }

func clean(s string, o options) string {
	if plain(s, o) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == esc:
			i = escape(s, i, o, &b)
		case c < utf8.RuneSelf:
			if c == '\n' || c == '\t' || (c >= 0x20 && c != 0x7f) {
				b.WriteByte(c)
			}
			// All other C0 controls and DEL are dropped.
			i++
		case c >= 0x80 && c <= 0x9f:
			// Raw 8-bit C1 controls are not valid UTF-8. Treat the
			// introducers like their ESC forms; drop the rest.
			i = c1(s, i, o, &b)
		default:
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && size == 1 {
				b.WriteRune(utf8.RuneError)
				i++
				continue
			}
			if r >= 0x80 && r <= 0x9f {
				i += size
				continue
			}
			if o.stripForm && dangerousFormat(r) {
				i += size
				continue
			}
			b.WriteString(s[i : i+size])
			i += size
		}
	}
	return b.String()
}

// plain reports whether clean would return s unchanged.
func plain(s string, o options) bool {
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if c == '\n' || c == '\t' {
				i++
				continue
			}
			if c < 0x20 || c == 0x7f {
				return false
			}
			i++
			continue
		}
		if c >= 0x80 && c <= 0x9f {
			return false
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			return false
		}
		if r >= 0x80 && r <= 0x9f {
			return false
		}
		if o.stripForm && dangerousFormat(r) {
			return false
		}
		i += size
	}
	return true
}

// escape consumes an escape sequence starting at s[i] == ESC and returns the
// index just past it. A lone ESC is dropped without consuming the following
// byte, so a newline after it is still preserved.
func escape(s string, i int, o options, b *strings.Builder) int {
	j := i + 1
	if j >= len(s) {
		return j
	}
	switch s[j] {
	case '[':
		return csi(s, i, j+1, o, b)
	case ']', 'P', 'X', '^', '_':
		return stringSeq(s, j+1)
	case '\\':
		return j + 1
	}
	c := s[j]
	switch {
	case c >= 0x20 && c <= 0x2f:
		// ESC with one or more intermediates and a final byte, for
		// example "ESC ( B" (charset selection) or "ESC # 8".
		j++
		for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2f {
			j++
		}
		if j < len(s) && s[j] >= 0x30 && s[j] <= 0x7e {
			j++
		}
		return j
	case c >= 0x30 && c <= 0x7e:
		// Two-byte escape such as ESC 7 / ESC 8 / ESC c.
		return j + 1
	case c == esc:
		// Leave the next ESC for the main loop.
		return j
	default:
		// ESC followed by a C0/C1 control: drop only the ESC.
		return j
	}
}

// c1 consumes a raw 8-bit C1 control at s[i].
func c1(s string, i int, o options, b *strings.Builder) int {
	switch s[i] {
	case 0x9b:
		// Never preserve a raw C1 CSI: the result must stay valid UTF-8.
		return csi(s, i, i+1, options{}, b)
	case 0x9d, 0x90, 0x98, 0x9e, 0x9f:
		return stringSeq(s, i+1)
	default:
		return i + 1
	}
}

// csi consumes a CSI sequence whose parameter bytes start at s[i]. start is
// the index of the ESC or C1 introducer, used to copy a safe SGR sequence
// verbatim. A malformed byte ends the sequence early; that byte is processed
// by the main loop as ordinary input.
func csi(s string, start, i int, o options, b *strings.Builder) int {
	j := i
	for j < len(s) {
		c := s[j]
		if c >= 0x40 && c <= 0x7e {
			if o.keepSGR && c == 'm' && sgr(s[i:j]) {
				b.WriteString(s[start : j+1])
			}
			return j + 1
		}
		if c >= 0x20 && c <= 0x3f {
			j++
			continue
		}
		return j
	}
	return j
}

// sgr reports whether params is a well-formed SGR parameter list: digits,
// semicolons and colons only. The empty list is a valid reset.
func sgr(params string) bool {
	for i := 0; i < len(params); i++ {
		c := params[i]
		if (c < '0' || c > '9') && c != ';' && c != ':' {
			return false
		}
	}
	return true
}

// stringSeq consumes the payload of an OSC/DCS/SOS/PM/APC string up to BEL,
// ST (ESC \), the 8-bit ST, or the end of the input.
func stringSeq(s string, i int) int {
	for i < len(s) {
		switch s[i] {
		case bel, st:
			return i + 1
		case esc:
			if i+1 < len(s) && s[i+1] == '\\' {
				return i + 2
			}
			i++
		default:
			i++
		}
	}
	return i
}

// dangerousFormat reports whether r is a Unicode format control that can
// reorder or hide visible text. ZWNJ and ZWJ are deliberately not listed.
func dangerousFormat(r rune) bool {
	switch {
	case r == 0x00ad, // soft hyphen
		r == 0x061c,              // Arabic letter mark
		r == 0x180e,              // Mongolian vowel separator
		r == 0x200b,              // zero-width space
		r == 0x200e, r == 0x200f, // LRM, RLM
		r >= 0x202a && r <= 0x202e,   // bidi embedding/override
		r >= 0x2060 && r <= 0x2064,   // word joiner, invisible operators
		r >= 0x2066 && r <= 0x206f,   // bidi isolates, deprecated format controls
		r == 0xfeff,                  // BOM / zero-width no-break space
		r >= 0xfff9 && r <= 0xfffb,   // interlinear annotation
		r >= 0x1d173 && r <= 0x1d17a, // musical format controls
		r == 0xe0001,                 // language tag
		r >= 0xe0020 && r <= 0xe007f: // tag characters
		return true
	}
	return false
}
