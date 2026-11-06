package theme

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

type Palette struct {
	Text     string
	Muted    string
	Faint    string
	Rule     string
	Surface  string
	Selected string
	Accent   string
	Agent    string
	Success  string
	Warning  string
	Error    string
	Code     string
	Inline   string
	Link     string
}

var dark = Palette{
	Text: "#D5D8DE", Muted: "#8B929E", Faint: "#5D6470", Rule: "#33373F",
	Surface: "#22252B", Selected: "#2D323B",
	Accent: "#7AA2F7", Agent: "#B79CF2", Success: "#98C379", Warning: "#E5C07B", Error: "#EF7A85",
	Code: "#1D2025", Inline: "#E2A58A", Link: "#7AA2F7",
}

var light = Palette{
	Text: "#2B2F36", Muted: "#676D78", Faint: "#A2A7B0", Rule: "#E3E5E9",
	Surface: "#F4F5F7", Selected: "#E7EAF0",
	Accent: "#3567D6", Agent: "#7A4FCF", Success: "#3D8B37", Warning: "#9A6700", Error: "#C93648",
	Code: "#F6F7F9", Inline: "#B5532E", Link: "#3567D6",
}

type Theme struct {
	Dark    bool
	Palette Palette

	Text     lipgloss.Style
	Muted    lipgloss.Style
	Faint    lipgloss.Style
	Rule     lipgloss.Style
	Accent   lipgloss.Style
	Agent    lipgloss.Style
	Success  lipgloss.Style
	Warning  lipgloss.Style
	Error    lipgloss.Style
	Thinking lipgloss.Style
	Bar      lipgloss.Style
	Surface  lipgloss.Style
	Selected lipgloss.Style
}

func New(isDark bool) *Theme {
	p := light
	if isDark {
		p = dark
	}
	fg := func(hex string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(hex)) }
	return &Theme{
		Dark: isDark, Palette: p,
		Text: fg(p.Text), Muted: fg(p.Muted), Faint: fg(p.Faint), Rule: fg(p.Rule),
		Accent: fg(p.Accent), Agent: fg(p.Agent), Success: fg(p.Success), Warning: fg(p.Warning), Error: fg(p.Error),
		Thinking: fg(p.Muted).Italic(true),
		Bar:      fg(p.Accent),
		Surface:  fg(p.Text).Background(lipgloss.Color(p.Surface)),
		Selected: fg(p.Text).Background(lipgloss.Color(p.Selected)),
	}
}

func (t *Theme) Color(hex string) color.Color { return lipgloss.Color(hex) }
