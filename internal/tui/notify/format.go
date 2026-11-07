package notify

import (
	"strings"
	"unicode"
)

// Format builds the title and body for a notice. The title is the plain headline for kind
// ("work finished", "work failed" or "needs your input") with " - agent" appended when
// agent is non-empty. The body is message. Both are sanitized like [Notifier.Send]
// sanitizes a [Notice].
func Format(kind Kind, agent, message string) (title, body string) {
	title = headline(kind)
	if agent = sanitize(agent); agent != "" {
		title = truncate(title+" - "+agent, MaxTextLength)
	}
	return title, sanitize(message)
}

// headline is the agent-independent title for kind.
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

// sanitize removes terminal control characters, collapses whitespace and truncates text to
// MaxTextLength runes. Newlines and tabs become spaces; other controls are dropped so an
// ESC cannot start a new escape sequence and a BEL cannot terminate an OSC payload early.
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

// truncate cuts s to limit runes without splitting a UTF-8 sequence. A trailing space left
// by the cut is removed.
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

// mentions reports whether text already contains name, ignoring ASCII case.
func mentions(text, name string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(name))
}
