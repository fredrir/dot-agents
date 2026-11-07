package notify

import (
	"strings"
	"unicode"
)

func Format(kind Kind, agent, message string) (title, body string) {
	title = headline(kind)
	if agent = sanitize(agent); agent != "" {
		title = truncate(title+" - "+agent, MaxTextLength)
	}
	return title, sanitize(message)
}

func headline(kind Kind) string {
	switch kind {
	case Done:
		return "work finished"
	case Failed:
		return "work failed"
	case Input:
		return "needs your input"
	default:
		return "notification"
	}
}

func sanitize(text string) string {
	text = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		default:
			return r
		}
	}, text)
	return truncate(strings.Join(strings.Fields(text), " "), MaxTextLength)
}

func truncate(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return strings.TrimRight(string(runes[:limit]), " ")
}

func mentions(text, name string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(name))
}
