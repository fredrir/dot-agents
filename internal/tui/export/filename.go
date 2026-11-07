package export

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxSlugRunes = 48
	maxSlugBytes = 96
	maxFilenameBytes = 200

	fallbackSlug = "transcript"
	timeLayout   = "20060102-150405"
)

func Filename(title string, format Format, at time.Time) string {
	if at.IsZero() {
		at = time.Now()
	}
	suffix := "-" + at.Format(timeLayout) + extension(format)
	slugBytes := maxSlugBytes
	if room := maxFilenameBytes - len(suffix); room < slugBytes {
		slugBytes = room
	}
	if slugBytes < len(fallbackSlug) {
		slugBytes = len(fallbackSlug)
	}
	return slugWithin(title, maxSlugRunes, slugBytes) + suffix
}

func extension(format Format) string {
	switch format {
	case Markdown:
		return ".md"
	case HTML:
		return ".html"
	case Text:
		return ".txt"
	default:
		return ".txt"
	}
}

func slug(title string) string {
	return slugWithin(title, maxSlugRunes, maxSlugBytes)
}

func slugWithin(title string, maxRunes, maxBytes int) string {
	var b strings.Builder
	runes := 0
	pendingDash := false
	for _, r := range title {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			if b.Len() > 0 {
				pendingDash = true
			}
			continue
		}
		r = unicode.ToLower(r)
		size := utf8.RuneLen(r)
		if size < 0 {
			continue
		}
		dashRunes, dashBytes := 0, 0
		if pendingDash {
			dashRunes, dashBytes = 1, 1
		}
		if runes+dashRunes+1 > maxRunes || b.Len()+dashBytes+size > maxBytes {
			break
		}
		if pendingDash {
			b.WriteByte('-')
			runes++
			pendingDash = false
		}
		b.WriteRune(r)
		runes++
	}
	out := b.String()
	if out == "" || reservedName(out) {
		return fallbackSlug
	}
	return out
}

func reservedName(s string) bool {
	if s == "" {
		return false
	}
	upper := strings.ToUpper(s)
	switch upper {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(upper) == 4 && (strings.HasPrefix(upper, "COM") || strings.HasPrefix(upper, "LPT")) {
		return upper[3] >= '0' && upper[3] <= '9'
	}
	return false
}
