package find

import (
	"strings"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
)

func Highlight(line string, spans [][2]int, style lipgloss.Style) string {
	if line == "" || len(spans) == 0 {
		return line
	}
	prefix, suffix := styleEdges(style)
	if prefix == "" {
		return line
	}

	chunks := tokenize(line)
	visible := 0
	for _, c := range chunks {
		if !c.escape {
			visible++
		}
	}
	if visible == 0 {
		return line
	}

	marked := make([]bool, visible)
	any := false
	for _, span := range spans {
		start, end := span[0], span[1]
		switch {
		case start < 0:
			start = 0
		case start > visible:
			start = visible
		}
		if end > visible {
			end = visible
		}
		for i := start; i < end; i++ {
			marked[i] = true
			any = true
		}
	}
	if !any {
		return line
	}

	var out strings.Builder
	out.Grow(len(line) + len(spans)*(len(prefix)+len(suffix)))

	active := ""
	index := 0
	for i := 0; i < len(chunks); i++ {
		c := chunks[i]
		if c.escape {
			out.WriteString(c.text)
			active = nextSGR(active, c.text)
			continue
		}
		if !marked[index] {
			out.WriteString(c.text)
			index++
			continue
		}
		out.WriteString(prefix)
		for i < len(chunks) && !chunks[i].escape && marked[index] {
			out.WriteString(chunks[i].text)
			index++
			i++
		}
		out.WriteString(suffix)
		out.WriteString(active)
		i--
	}
	return out.String()
}

type chunk struct {
	text   string
	escape bool
}

func tokenize(s string) []chunk {
	chunks := make([]chunk, 0, len(s))
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			n := escapeLen(s[i:])
			chunks = append(chunks, chunk{text: s[i : i+n], escape: true})
			i += n
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		if size <= 0 {
			size = 1
		}
		chunks = append(chunks, chunk{text: s[i : i+size]})
		i += size
	}
	return chunks
}

func escapeLen(s string) int {
	if len(s) < 2 {
		return len(s)
	}
	switch s[1] {
	case '[':
		for i := 2; i < len(s); i++ {
			b := s[i]
			if b >= 0x40 && b <= 0x7e {
				return i + 1
			}
			if b < 0x20 || b > 0x3f {
				return i
			}
		}
		return len(s)
	case ']', 'P', 'X', '^', '_':
		for i := 2; i < len(s); i++ {
			if s[i] == 0x07 {
				return i + 1
			}
			if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
				return i + 2
			}
		}
		return len(s)
	case '(', ')', '*', '+', '-', '.', '/', '#', '%':
		if len(s) >= 3 {
			return 3
		}
		return len(s)
	default:
		return 2
	}
}

func styleEdges(style lipgloss.Style) (string, string) {
	const sentinel = "\x00"
	styled := style.Render(sentinel)
	i := strings.Index(styled, sentinel)
	if i < 0 {
		return "", ""
	}
	prefix, suffix := styled[:i], styled[i+len(sentinel):]
	if !onlyEscapes(prefix) || !onlyEscapes(suffix) {
		return "", ""
	}
	return prefix, suffix
}

func onlyEscapes(s string) bool {
	for i := 0; i < len(s); {
		if s[i] != 0x1b {
			return false
		}
		n := escapeLen(s[i:])
		if n <= 0 {
			return false
		}
		i += n
	}
	return true
}

func nextSGR(active, seq string) string {
	if len(seq) < 3 || seq[0] != 0x1b || seq[1] != '[' || seq[len(seq)-1] != 'm' {
		return active
	}
	params := seq[2 : len(seq)-1]
	if params == "" {
		return ""
	}
	parts := strings.Split(params, ";")
	first := 0
	for first < len(parts) && parts[first] == "0" {
		first++
	}
	if first == len(parts) {
		return ""
	}
	if first > 0 {
		return "\x1b[" + strings.Join(parts[first:], ";") + "m"
	}
	return active + seq
}
