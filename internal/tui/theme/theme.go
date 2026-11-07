package theme

import (
	"image/color"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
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

// The canonical palettes are truecolor values. Every text color that carries
// meaning keeps at least 4.5:1 contrast against both the terminal background
// (#000 or #FFF) and the Surface/Selected backgrounds, with Text > Muted >
// Faint so the hierarchy survives the stricter contrast floor.
var dark = Palette{
	Text: "#D5D8DE", Muted: "#A6AEBC", Faint: "#969EAC", Rule: "#33373F",
	Surface: "#22252B", Selected: "#2D323B",
	Accent: "#7AA2F7", Agent: "#B79CF2", Success: "#98C379", Warning: "#E5C07B", Error: "#EF7A85",
	Code: "#1D2025", Inline: "#E2A58A", Link: "#7AA2F7",
}

var light = Palette{
	Text: "#2B2F36", Muted: "#575D68", Faint: "#626873", Rule: "#E3E5E9",
	Surface: "#F4F5F7", Selected: "#E7EAF0",
	Accent: "#2D58BF", Agent: "#6A42B8", Success: "#2C7428", Warning: "#815600", Error: "#B42B3D",
	Code: "#F6F7F9", Inline: "#A94A27", Link: "#2D58BF",
}

// 16-color render palettes. ANSI basics cannot express subtle grays or keep
// every semantic hue legible on both a light surface and a dark selection, so
// these palettes sacrifice hue before contrast: every text role clears 4.5:1
// against the terminal background, Surface and Selected. Dark keeps bright
// roles and a blue selection; light uses near-black roles on a gray selection.
// The canonical truecolor palettes above keep the intended colors.
var ansiDark = Palette{
	Text: "15", Muted: "7", Faint: "7", Rule: "8",
	Surface: "0", Selected: "4",
	Accent: "14", Agent: "13", Success: "10", Warning: "11", Error: "13",
	Code: "0", Inline: "13", Link: "14",
}

var ansiLight = Palette{
	Text: "0", Muted: "0", Faint: "0", Rule: "7",
	Surface: "15", Selected: "7",
	Accent: "0", Agent: "0", Success: "0", Warning: "0", Error: "0",
	Code: "15", Inline: "0", Link: "0",
}

// 256-color render palettes. These indexes were chosen against the actual
// xterm RGB values so the contrast floor also holds after quantization.
var ansi256Dark = Palette{
	Text: "255", Muted: "252", Faint: "250", Rule: "240",
	Surface: "235", Selected: "237",
	Accent: "111", Agent: "147", Success: "114", Warning: "180", Error: "210",
	Code: "234", Inline: "180", Link: "111",
}

var ansi256Light = Palette{
	Text: "234", Muted: "238", Faint: "240", Rule: "253",
	Surface: "255", Selected: "189",
	Accent: "25", Agent: "91", Success: "22", Warning: "58", Error: "124",
	Code: "255", Inline: "124", Link: "25",
}

type Theme struct {
	Dark    bool
	Profile colorprofile.Profile
	NoColor bool

	// Palette is the canonical truecolor palette. It is the source of truth for
	// consumers that want the brand colors rather than terminal output (HTML
	// export, documentation), and it never depends on the color profile.
	Palette Palette

	// RenderPalette holds the palette values that terminal renderers may emit
	// for the active Profile: truecolor hex for TrueColor, ANSI indexes for
	// ANSI, ANSI256 indexes for ANSI256, and the zero Palette when colors are
	// disabled. Renderers that turn palette values into SGR output (markdown,
	// inline styles, syntax highlighting) must read this field and never
	// Palette, or a degraded terminal receives colors it cannot display.
	RenderPalette Palette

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

	// SelectedAccent is the accent for a selected row. Some degraded profiles
	// use a different background for selection, so it may differ from Accent.
	SelectedAccent lipgloss.Style
}

// New builds a theme for the current environment. NO_COLOR, CLICOLOR=0 and
// TERM=dumb disable all foreground/background colors; attributes such as bold
// and italic remain. Otherwise TERM/COLORTERM select an ANSI or ANSI256
// palette, falling back to truecolor when the environment does not say.
// Callers that already know the profile can use NewForProfile directly.
func New(isDark bool) *Theme {
	return NewForProfile(isDark, profileFromEnv())
}

func profileFromEnv() colorprofile.Profile {
	if colorsDisabled() {
		return colorprofile.ASCII
	}
	switch strings.ToLower(os.Getenv("COLORTERM")) {
	case "truecolor", "24bit":
		return colorprofile.TrueColor
	}
	term := strings.ToLower(os.Getenv("TERM"))
	switch {
	case strings.Contains(term, "256color"):
		return colorprofile.ANSI256
	case term != "":
		return colorprofile.ANSI
	default:
		return colorprofile.TrueColor
	}
}

// NewForProfile builds a theme for an explicit color profile. It deliberately
// does not inspect the environment, which keeps profile tests independent of
// the test runner's TERM/NO_COLOR settings; New applies those overrides. The
// Palette field stays canonical truecolor (for HTML export and other consumers)
// while the lipgloss styles and RenderPalette use the profile-specific values.
func NewForProfile(isDark bool, profile colorprofile.Profile) *Theme {
	base := light
	if isDark {
		base = dark
	}

	// RenderPalette always mirrors what the lipgloss styles below are allowed
	// to emit, so every terminal renderer degrades together instead of only
	// the widgets that happen to go through the Theme style fields.
	render := base
	colorEnabled := profile > colorprofile.ASCII
	switch {
	case !colorEnabled:
		render = Palette{}
	case profile == colorprofile.ANSI:
		if isDark {
			render = ansiDark
		} else {
			render = ansiLight
		}
	case profile == colorprofile.ANSI256:
		if isDark {
			render = ansi256Dark
		} else {
			render = ansi256Light
		}
	}

	fg := func(value string) lipgloss.Style {
		if !colorEnabled {
			return lipgloss.NewStyle()
		}
		return lipgloss.NewStyle().Foreground(lipgloss.Color(value))
	}
	selectedText, selectedAccent := render.Text, render.Accent
	if colorEnabled && profile == colorprofile.ANSI && !isDark {
		// The ANSI light selection uses a gray background; black foreground
		// keeps every role at 4.5:1 on it.
		selectedText, selectedAccent = "0", "0"
	}
	surface := fg(render.Text)
	selected := fg(selectedText)
	if colorEnabled {
		surface = surface.Background(lipgloss.Color(render.Surface))
		selected = selected.Background(lipgloss.Color(render.Selected))
	}

	return &Theme{
		Dark: isDark, Profile: profile, NoColor: !colorEnabled,
		Palette: base, RenderPalette: render,
		Text: fg(render.Text), Muted: fg(render.Muted), Faint: fg(render.Faint), Rule: fg(render.Rule),
		Accent: fg(render.Accent), Agent: fg(render.Agent), Success: fg(render.Success), Warning: fg(render.Warning), Error: fg(render.Error),
		Thinking: fg(render.Muted).Italic(true),
		Bar:      fg(render.Accent),
		Surface:  surface,
		Selected: selected,

		SelectedAccent: fg(selectedAccent).Inherit(selected),
	}
}

// ColorEnabled reports whether the current environment permits colors.
func ColorEnabled() bool { return !colorsDisabled() }

// ColorEnabled reports whether this theme renders colors.
func (t *Theme) ColorEnabled() bool { return t.Profile > colorprofile.ASCII }

func colorsDisabled() bool {
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return true
	}
	if os.Getenv("CLICOLOR") == "0" {
		return true
	}
	return strings.EqualFold(os.Getenv("TERM"), "dumb")
}

// Color resolves a palette value for cursor-style consumers. In monochrome
// mode it returns nil so the terminal keeps its default cursor color.
func (t *Theme) Color(hex string) color.Color {
	if t.NoColor {
		return nil
	}
	return lipgloss.Color(hex)
}
