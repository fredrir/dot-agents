package text

import (
	"strings"
	"unicode/utf8"

	"github.com/fredrir/dot-agents/instructions"
)

const excerpts = 4

// piece is a line, or part of one that is too long to keep or cut as a whole.
type piece struct {
	text string
	line int
}

// Shorten cuts s to about limit bytes: 40% from the start, 40% from the end and the rest as
// excerpts spread over the middle. Every gap says which lines are missing.
func Shorten(s string, limit int) string {
	pieces := split(s, max(limit/(5*excerpts), utf8.UTFMax))
	keep := make([]bool, len(pieces))

	first := take(pieces, keep, 0, 1, limit*2/5)
	last := take(pieces, keep, len(pieces)-1, -1, limit*2/5)
	middle := last - first + 1
	for i := range excerpts {
		at := first + middle*(i+1)/(excerpts+1)
		take(pieces, keep, at, 1, limit/5/excerpts)
	}

	var out strings.Builder
	for i := 0; i < len(pieces); {
		if keep[i] {
			out.WriteString(pieces[i].text)
			i++
			continue
		}
		start := i
		for i < len(pieces) && !keep[i] {
			i++
		}
		if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
			out.WriteByte('\n')
		}
		out.WriteString(instructions.Cut(pieces[start].line, pieces[i-1].line) + "\n")
	}
	return out.String()
}

// take keeps pieces from index i on, in steps of step, until budget is used up. It returns the
// index of the first piece it did not reach.
func take(pieces []piece, keep []bool, i, step, budget int) int {
	for ; i >= 0 && i < len(pieces) && !keep[i]; i += step {
		budget -= len(pieces[i].text)
		if budget < 0 {
			break
		}
		keep[i] = true
	}
	return i
}

func split(s string, longest int) []piece {
	var pieces []piece
	line := 0
	for text := range strings.Lines(s) {
		line++
		for len(text) > longest {
			end := breakAt(text, longest)
			pieces = append(pieces, piece{text[:end], line})
			text = text[end:]
		}
		pieces = append(pieces, piece{text, line})
	}
	return pieces
}

// breakAt finds where to split a line before byte end: after a sentence, else after a word,
// else between two characters.
func breakAt(line string, end int) int {
	for !utf8.RuneStart(line[end]) {
		end--
	}
	if i := strings.LastIndex(line[:end], ". "); i >= 0 {
		return i + 2
	}
	if i := strings.LastIndexByte(line[:end], ' '); i >= 0 {
		return i + 1
	}
	return end
}
