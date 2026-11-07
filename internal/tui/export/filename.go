package export

import (
	"strings"
	"time"
	"unicode"
)

const (
	maxSlugRunes = 48
	timeLayout   = "20060102-150405"
)

// Filename returns a filesystem-safe export name: a slug of title, a local
// timestamp and the extension for format. Empty/all-punctuation titles become
// "transcript". Unsupported formats get the .txt extension.
func Filename(title string, format Format, at time.Time) string {
	if at.IsZero() {
		at = time.Now()
	}
	return slug(title) + "-" + at.Format(timeLayout) + extension(format)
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
	var b strings.Builder
	pendingDash := false
	written := 0
	for _, r := range title {
		if written >= maxSlugRunes {
			break
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			if written > 0 {
				pendingDash = true
			}
			continue
		}
		if pendingDash {
			b.WriteByte('-')
			pendingDash = false
		}
		b.WriteRune(unicode.ToLower(r))
		written++
	}
	out := b.String()
	if out == "" {
		return "transcript"
	}
	return out
}
