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

func Sanitize(s string) string { return clean(s, options{}) }

func Display(s string) string { return clean(s, options{stripForm: true}) }

func OneLine(s string) string { return strings.Join(strings.Fields(Display(s)), " ") }

func SanitizeKeepSGR(s string) string { return clean(s, options{keepSGR: true, stripForm: true}) }

func SanitizeBytes(b []byte) []byte { return []byte(Sanitize(string(b))) }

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
			i++
		case c >= 0x80 && c <= 0x9f:
			i = c1(s, i, &b)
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
		j++
		for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2f {
			j++
		}
		if j < len(s) && s[j] >= 0x30 && s[j] <= 0x7e {
			j++
		}
		return j
	case c >= 0x30 && c <= 0x7e:
		return j + 1
	case c == esc:
		return j
	default:
		return j
	}
}

func c1(s string, i int, b *strings.Builder) int {
	switch s[i] {
	case 0x9b:
		return csi(s, i, i+1, options{}, b)
	case 0x9d, 0x90, 0x98, 0x9e, 0x9f:
		return stringSeq(s, i+1)
	default:
		return i + 1
	}
}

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

func sgr(params string) bool {
	for i := 0; i < len(params); i++ {
		c := params[i]
		if (c < '0' || c > '9') && c != ';' && c != ':' {
			return false
		}
	}
	return true
}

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

func dangerousFormat(r rune) bool {
	switch {
	case r == 0x00ad,
		r == 0x061c,
		r == 0x180e,
		r == 0x200b,
		r == 0x200e, r == 0x200f,
		r >= 0x202a && r <= 0x202e,
		r >= 0x2060 && r <= 0x2064,
		r >= 0x2066 && r <= 0x206f,
		r == 0xfeff,
		r >= 0xfff9 && r <= 0xfffb,
		r >= 0x1d173 && r <= 0x1d17a,
		r == 0xe0001,
		r >= 0xe0020 && r <= 0xe007f:
		return true
	}
	return false
}
