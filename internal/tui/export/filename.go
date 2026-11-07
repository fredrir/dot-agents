package export

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// maxSlugRunes bounds the slug in runes, separators included.
	maxSlugRunes = 48
	// maxSlugBytes bounds the slug in bytes. Multibyte letters (CJK, emoji,
	// Deseret) hit this cap before the rune cap.
	maxSlugBytes = 96
	// maxFilenameBytes bounds the whole base name in bytes, timestamp and
	// extension included. Common filesystems cap a path component at 255
	// bytes; 200 leaves a safety margin.
	maxFilenameBytes = 200

	// fallbackSlug is used when title yields no safe letters or digits.
	fallbackSlug = "transcript"
	timeLayout   = "20060102-150405"
)

// Filename returns a filesystem-safe export name: a slug of title, a local
// timestamp and the extension for format. Empty/all-punctuation titles become
// "transcript". Unsupported formats get the .txt extension. The result is at
// most maxFilenameBytes bytes, including the timestamp and extension.
func Filename(title string, format Format, at time.Time) string {
	if at.IsZero() {
		at = time.Now()
	}
	suffix := "-" + at.Format(timeLayout) + extension(format)
	// Reserve the suffix first so multibyte slugs cannot push the base name
	// past maxFilenameBytes. The longest suffix ("-" + 15 + ".html") is 21
	// bytes, so the 96-byte slug cap normally decides the limit.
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

// slug reduces title to lowercase letters and digits whose runs are joined by
// single dashes, within the default rune and byte caps.
func slug(title string) string {
	return slugWithin(title, maxSlugRunes, maxSlugBytes)
}

// slugWithin appends candidate runes while counting the bytes and runes they
// and their separators will occupy, so the result never exceeds maxRunes or
// maxBytes even when a single rune is several bytes wide. Truncation happens
// at a rune boundary; a dash is only written in front of a following rune, so
// the slug never starts or ends with a separator.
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

// reservedName reports whether s is a Windows device name, which cannot be
// used as a file name even with an extension.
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
