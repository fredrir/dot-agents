package markdown

import (
	"strings"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/ansi"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const cachedWidths = 4

// Renderer renders Markdown with the theme, caching one glamour renderer per width.
type Renderer struct {
	style   ansi.StyleConfig
	byWidth map[int]*glamour.TermRenderer
	order   []int
}

func New(t *theme.Theme) *Renderer {
	return &Renderer{style: style(t), byWidth: map[int]*glamour.TermRenderer{}}
}

func (r *Renderer) Render(text string, width int) []string {
	text = strings.ReplaceAll(strings.TrimSpace(text), "\t", "    ")
	if text == "" {
		return nil
	}
	renderer := r.renderer(max(width, 10))
	if renderer == nil {
		return plain(text, width)
	}
	out, err := renderer.Render(text)
	if err != nil {
		return plain(text, width)
	}
	return trimBlank(strings.Split(strings.TrimRight(out, "\n"), "\n"))
}

func (r *Renderer) renderer(width int) *glamour.TermRenderer {
	if renderer, ok := r.byWidth[width]; ok {
		return renderer
	}
	renderer, err := glamour.NewTermRenderer(glamour.WithStyles(r.style), glamour.WithWordWrap(width))
	if err != nil {
		return nil
	}
	if len(r.order) >= cachedWidths {
		delete(r.byWidth, r.order[0])
		r.order = r.order[1:]
	}
	r.byWidth[width] = renderer
	r.order = append(r.order, width)
	return renderer
}

func plain(text string, width int) []string {
	return strings.Split(lipgloss.NewStyle().Width(width).Render(text), "\n")
}

func trimBlank(lines []string) []string {
	start, end := 0, len(lines)
	for start < end && strings.TrimSpace(xansi.Strip(lines[start])) == "" {
		start++
	}
	for end > start && strings.TrimSpace(xansi.Strip(lines[end-1])) == "" {
		end--
	}
	return lines[start:end]
}

func style(t *theme.Theme) ansi.StyleConfig {
	p := t.Palette
	color := func(hex string) *string { return &hex }
	yes, zero, two := true, uint(0), uint(2)
	quote := "│ "
	chroma := "onedark"
	if !t.Dark {
		chroma = "github"
	}
	return ansi.StyleConfig{
		Document:   ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Text)}, Margin: &zero},
		Paragraph:  ansi.StyleBlock{},
		BlockQuote: ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Muted)}, Indent: &zero, IndentToken: &quote},
		List:       ansi.StyleList{LevelIndent: 2},
		Heading:    ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{BlockSuffix: "\n", Bold: &yes, Color: color(p.Text)}},
		H1:         ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Accent), Bold: &yes}},
		H2:         ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Text), Bold: &yes}},
		H3:         ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Muted), Bold: &yes}},
		H4:         ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Muted)}},
		H5:         ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Muted)}},
		H6:         ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Faint)}},
		Text:       ansi.StylePrimitive{},
		Strong:     ansi.StylePrimitive{Bold: &yes},
		Emph:       ansi.StylePrimitive{Italic: &yes},

		Strikethrough:  ansi.StylePrimitive{CrossedOut: &yes},
		HorizontalRule: ansi.StylePrimitive{Color: color(p.Rule), Format: "\n────────\n"},
		Item:           ansi.StylePrimitive{BlockPrefix: "• "},
		Enumeration:    ansi.StylePrimitive{BlockPrefix: ". "},
		Task:           ansi.StyleTask{Ticked: "✓ ", Unticked: "○ "},
		Link:           ansi.StylePrimitive{Color: color(p.Link), Underline: &yes},
		LinkText:       ansi.StylePrimitive{Color: color(p.Link)},
		Image:          ansi.StylePrimitive{Color: color(p.Link), Underline: &yes},
		ImageText:      ansi.StylePrimitive{Color: color(p.Muted), Format: "image: {{.text}}"},
		Code:           ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Inline)}},
		CodeBlock: ansi.StyleCodeBlock{
			StyleBlock: ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Muted)}, Margin: &two},
			Theme:      chroma,
		},
		Table: ansi.StyleTable{StyleBlock: ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: color(p.Text)}}},
	}
}
