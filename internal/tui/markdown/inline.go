package markdown

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

type textFlags uint8

const (
	flagBold textFlags = 1 << iota
	flagItalic
	flagCode
	flagStrike
	flagLink
)

const (
	flagCombinations = 1 << 5
	maxInlineDepth   = 8
)

type baseStyle uint8

const (
	baseText baseStyle = iota
	baseMuted
	baseStyleCount
)

type ansiStyle struct {
	prefix string
	suffix string
}

func makeANSI(style lipgloss.Style) ansiStyle {
	const marker = "\x00"
	rendered := style.Render(marker)
	index := strings.IndexByte(rendered, 0)
	if index < 0 {
		return ansiStyle{}
	}
	return ansiStyle{prefix: rendered[:index], suffix: rendered[index+1:]}
}

func (s ansiStyle) Render(text string) string {
	if text == "" {
		return ""
	}
	if s.prefix == "" && s.suffix == "" {
		return text
	}
	return s.prefix + text + s.suffix
}

type inlineStyles struct {
	styles   [baseStyleCount][flagCombinations]ansiStyle
	heading  [6]ansiStyle
	rule     ansiStyle
	bullet   ansiStyle
	code     ansiStyle
	taskDone ansiStyle
	taskTodo ansiStyle
}

func newInlineStyles(t *theme.Theme) inlineStyles {
	var s inlineStyles
	p := t.RenderPalette
	colorEnabled := t.ColorEnabled()
	for base := 0; base < int(baseStyleCount); base++ {
		textStyle := t.Text
		if baseStyle(base) == baseMuted {
			textStyle = t.Muted
		}
		for flags := 0; flags < flagCombinations; flags++ {
			s.styles[base][flags] = makeANSI(buildInlineStyle(p, colorEnabled, textStyle, textFlags(flags)))
		}
	}
	for i, headingStyle := range []lipgloss.Style{
		t.Accent.Bold(true),
		t.Text.Bold(true),
		t.Muted.Bold(true),
		t.Muted,
		t.Muted,
		t.Faint,
	} {
		s.heading[i] = makeANSI(headingStyle)
	}
	s.rule = makeANSI(t.Rule)
	s.bullet = makeANSI(t.Muted)
	s.code = makeANSI(t.Muted)
	s.taskDone = makeANSI(t.Success)
	s.taskTodo = makeANSI(t.Muted)
	return s
}

func buildInlineStyle(p theme.Palette, colorEnabled bool, base lipgloss.Style, flags textFlags) lipgloss.Style {
	if flags&flagCode != 0 {
		s := lipgloss.NewStyle()
		if colorEnabled {
			s = s.Foreground(lipgloss.Color(p.Inline))
		}
		if flags&flagBold != 0 {
			s = s.Bold(true)
		}
		if flags&flagItalic != 0 {
			s = s.Italic(true)
		}
		return s
	}
	s := base
	if flags&flagBold != 0 {
		s = s.Bold(true)
	}
	if flags&flagItalic != 0 {
		s = s.Italic(true)
	}
	if flags&flagStrike != 0 {
		s = s.Strikethrough(true)
	}
	if flags&flagLink != 0 {
		if colorEnabled {
			s = s.Foreground(lipgloss.Color(p.Link))
		}
		s = s.Underline(true)
	}
	return s
}

func (s *inlineStyles) style(base baseStyle, flags textFlags) ansiStyle {
	return s.styles[int(base)][int(flags)]
}

type fragment struct {
	text  string
	base  baseStyle
	flags textFlags
}

func appendFragment(out []fragment, text string, base baseStyle, flags textFlags) []fragment {
	if text == "" {
		return out
	}
	if n := len(out); n > 0 && out[n-1].base == base && out[n-1].flags == flags {
		out[n-1].text += text
		return out
	}
	return append(out, fragment{text: text, base: base, flags: flags})
}

func hasInlineMarkup(text string) bool {
	return strings.ContainsAny(text, "*_`~[\\") || strings.Contains(text, "![")
}

func (r *Renderer) parseInline(text string, base baseStyle, flags textFlags, depth int, out []fragment) []fragment {
	if depth > maxInlineDepth {
		return appendFragment(out, text, base, flags)
	}
	var previous byte
	for len(text) > 0 {
		index := strings.IndexAny(text, "\\`*_~[!")
		if index < 0 {
			return appendFragment(out, text, base, flags)
		}
		if index > 0 {
			out = appendFragment(out, text[:index], base, flags)
			previous = text[index-1]
			text = text[index:]
		}

		switch text[0] {
		case '\\':
			if len(text) == 1 {
				return out
			}
			_, size := utf8.DecodeRuneInString(text[1:])
			out = appendFragment(out, text[1:1+size], base, flags)
			previous = text[1+size-1]
			text = text[1+size:]

		case '`':
			run := markerRun(text, '`')
			closeAt := findCodeClosing(text[run:], run)
			if closeAt < 0 {
				content := text[run:]
				if space := strings.IndexAny(content, " \t\n"); space > 0 {
					out = appendFragment(out, content[:space], base, flags|flagCode)
					previous = content[space-1]
					text = content[space:]
					continue
				}
				return appendFragment(out, content, base, flags|flagCode)
			}
			out = appendFragment(out, text[run:run+closeAt], base, flags|flagCode)
			previous = '`'
			text = text[run+closeAt+run:]

		case '*', '_', '~':
			marker := text[0]
			run := markerRun(text, marker)
			if marker == '~' {
				if run < 2 {
					out = appendFragment(out, text[:1], base, flags)
					previous = marker
					text = text[1:]
					continue
				}
				run = 2
			} else if run > 3 {
				run = 3
			}
			if len(text) <= run {
				return out
			}
			if unicode.IsSpace(rune(text[run])) || (marker == '_' && isWordByte(previous)) {
				out = appendFragment(out, text[:run], base, flags)
				previous = text[run-1]
				text = text[run:]
				continue
			}
			closeAt := findClosing(text[run:], marker, run)
			if closeAt < 0 {
				style := flags
				if marker == '~' {
					style |= flagStrike
				} else {
					if run != 1 {
						style |= flagBold
					}
					if run == 1 || run == 3 {
						style |= flagItalic
					}
				}
				return r.parseInline(text[run:], base, style, depth+1, out)
			}
			style := flags
			if marker == '~' {
				style |= flagStrike
			} else {
				if run != 1 {
					style |= flagBold
				}
				if run == 1 || run == 3 {
					style |= flagItalic
				}
			}
			out = r.parseInline(text[run:run+closeAt], base, style, depth+1, out)
			previous = marker
			text = text[run+closeAt+run:]

		case '[':
			label, rest, ok := bracketLabel(text)
			if !ok {
				out = appendFragment(out, text[1:], base, flags)
				return out
			}
			labelText, remainder := linkTarget(label, rest)
			out = r.parseInline(labelText, base, flags|flagLink, depth+1, out)
			previous = ']'
			text = remainder

		case '!':
			if len(text) > 1 && text[1] == '[' {
				if label, rest, ok := bracketLabel(text[1:]); ok {
					labelText, remainder := linkTarget(label, rest)
					out = appendFragment(out, "image: "+labelText, base, flags|flagItalic)
					previous = ']'
					text = remainder
					continue
				}
			}
			out = appendFragment(out, "!", base, flags)
			previous = '!'
			text = text[1:]
		}
	}
	return out
}

func markerRun(text string, marker byte) int {
	n := 0
	for n < len(text) && text[n] == marker {
		n++
	}
	return n
}

func findClosing(s string, marker byte, run int) int {
	for offset := 0; offset < len(s); {
		index := strings.IndexByte(s[offset:], marker)
		if index < 0 {
			return -1
		}
		position := offset + index
		if position > 0 && !isSpaceByte(s[position-1]) && markerRun(s[position:], marker) == run {
			return position
		}
		offset = position + 1
	}
	return -1
}

func findCodeClosing(s string, run int) int {
	for offset := 0; offset < len(s); {
		index := strings.IndexByte(s[offset:], '`')
		if index < 0 {
			return -1
		}
		position := offset + index
		if markerRun(s[position:], '`') == run {
			return position
		}
		offset = position + 1
	}
	return -1
}

func bracketLabel(text string) (label, rest string, ok bool) {
	depth := 0
	for i := 1; i < len(text); i++ {
		switch text[i] {
		case '[':
			depth++
		case ']':
			if depth == 0 {
				return text[1:i], text[i+1:], true
			}
			depth--
		}
	}
	return "", "", false
}

func linkTarget(label, rest string) (string, string) {
	if !strings.HasPrefix(rest, "(") {
		return label, rest
	}
	if close := strings.IndexByte(rest, ')'); close >= 0 {
		return label, rest[close+1:]
	}
	return label, ""
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func isWordByte(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func (r *Renderer) plainInline(text string, base baseStyle) string {
	fragments := r.parseInline(text, base, 0, 0, nil)
	if len(fragments) == 0 {
		return ""
	}
	if len(fragments) == 1 {
		return fragments[0].text
	}
	var b strings.Builder
	b.Grow(len(text))
	for _, fragment := range fragments {
		b.WriteString(fragment.text)
	}
	return b.String()
}

func (r *Renderer) renderInlineANSI(text string, base baseStyle, width int) string {
	fragments := r.parseInline(text, base, 0, 0, nil)
	if len(fragments) == 0 {
		return ""
	}
	width = max(width, 1)

	var out strings.Builder
	out.Grow(len(text) + len(text)/4)
	var word []fragment
	wordWidth := 0
	lastSpace := true

	flushWord := func() {
		if len(word) == 0 {
			return
		}
		if wordWidth <= width {
			for _, fragment := range word {
				out.WriteString(r.inline.style(fragment.base, fragment.flags).Render(fragment.text))
			}
		} else {
			column := 0
			for _, fragment := range word {
				style := r.inline.style(fragment.base, fragment.flags)
				remaining := fragment.text
				for len(remaining) > 0 {
					cluster, size, cells := nextCluster(remaining)
					if column > 0 && column+cells > width {
						out.WriteByte('\n')
						column = 0
					}
					out.WriteString(style.Render(cluster))
					column += cells
					remaining = remaining[size:]
				}
			}
		}
		word = word[:0]
		wordWidth = 0
		lastSpace = false
	}

	appendWord := func(fragment fragment) {
		if fragment.text == "" {
			return
		}
		if n := len(word); n > 0 && word[n-1].base == fragment.base && word[n-1].flags == fragment.flags {
			word[n-1].text += fragment.text
		} else {
			word = append(word, fragment)
		}
		wordWidth += textWidth(fragment.text)
	}

	for _, fragment := range fragments {
		remaining := fragment.text
		tokenStart := 0
		for i := 0; i < len(remaining); {
			cluster, size, _ := nextCluster(remaining[i:])
			runeValue, _ := utf8.DecodeRuneInString(cluster)
			switch {
			case unicode.IsSpace(runeValue):
				if tokenStart < i {
					appendWord(fragmentOf(fragment, remaining[tokenStart:i]))
				}
				flushWord()
				if out.Len() > 0 && !lastSpace {
					out.WriteByte(' ')
					lastSpace = true
				}
				i += size
				tokenStart = i
			case cluster == "-":
				if tokenStart < i {
					appendWord(fragmentOf(fragment, remaining[tokenStart:i]))
				}
				appendWord(fragmentOf(fragment, cluster))
				flushWord()
				i += size
				tokenStart = i
			default:
				i += size
			}
		}
		if tokenStart < len(remaining) {
			appendWord(fragmentOf(fragment, remaining[tokenStart:]))
		}
	}
	flushWord()
	return out.String()
}

func fragmentOf(f fragment, text string) fragment {
	return fragment{text: text, base: f.base, flags: f.flags}
}

func nextCluster(s string) (cluster string, size, cells int) {
	if s[0] < utf8.RuneSelf {
		return s[:1], 1, 1
	}
	cluster, cells = xansi.FirstGraphemeCluster(s, xansi.GraphemeWidth)
	return cluster, len(cluster), cells
}

func textWidth(s string) int {
	width := 0
	for i := 0; i < len(s); {
		_, size, cells := nextCluster(s[i:])
		width += cells
		i += size
	}
	return width
}
