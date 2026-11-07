// Package welcome renders the empty-conversation screen: at most three rows
// that state the build, the current state and the one action worth taking. It
// is pure rendering: the app supplies the status and the live key hints.
package welcome

import (
	"os"
	"strings"

	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const (
	// maxWidth keeps the block within the brand measure on wide terminals.
	maxWidth = 84
	// actionGap separates the key hints on the action row.
	actionGap = "   "
	// minCwd is the smallest project path fragment worth keeping beside the
	// model. Below it the path is dropped instead of reduced to an ellipsis.
	minCwd = 8

	labelSend        = "send"
	labelPreferences = "preferences"
	labelHelp        = "help"
	labelCancel      = "cancel"

	fallbackSend        = "enter"
	fallbackPreferences = "ctrl+,"
	fallbackHelp        = "?"
	fallbackCancel      = "esc"
)

// Status describes the empty screen. Render draws only Version, Model,
// Thinking, Cwd, Configured and Working. The remaining fields are shell facts
// exposed by the app through WelcomeStatus for dialogs, help and tests; they
// are deliberately not part of the welcome itself.
//
// Problem and warnings belong to the persistent issue banner, and the config
// path is shown by the setup wizard, not the empty screen.
type Status struct {
	Model      string
	Thinking   string
	Provider   string
	Cwd        string
	ConfigPath string
	Problem    string
	Session    string
	Agent      string
	Version    string
	Configured bool
	Providers  int
	Models     int
	Working    bool
	// Mode is the current execution mode and ModeHint explains it. ModeKeys
	// optionally holds the live keybinding that cycles modes.
	Mode     string
	ModeHint string
	ModeKeys string
}

// Control is one discoverable key binding. Render only reads the key; the
// label selects the action row it belongs to.
type Control struct {
	Keys  string
	Label string
}

// DefaultControls lists the key hints the action row needs. The app passes the
// live keymap so remapped keys are shown; these defaults keep the package
// usable on its own.
func DefaultControls() []Control {
	return []Control{
		{Keys: fallbackSend, Label: labelSend},
		{Keys: fallbackPreferences, Label: labelPreferences},
		{Keys: fallbackHelp, Label: labelHelp},
		{Keys: fallbackCancel, Label: labelCancel},
	}
}

// Render draws the welcome screen into width columns and height rows.
//
// The block is at most three non-blank lines: the wordmark, one status row and
// one action row. The whole block is centered when it fits; on a terminal too
// short for it the rows are kept in that priority order. Every returned line is
// at most width visible cells and the result has exactly max(height, 0) lines.
// A nil theme or a non-positive width returns nil.
func Render(t *theme.Theme, st Status, width, height int, controls []Control) []string {
	if t == nil || width <= 0 || height <= 0 {
		return nil
	}
	measure := min(width, maxWidth)
	lines := block(t, st, measure, controls)
	if len(lines) > height {
		lines = lines[:height]
	}

	pad := strings.Repeat(" ", max((width-measure)/2, 0))
	top := (height - len(lines)) / 2

	out := make([]string, 0, height)
	for range top {
		out = append(out, "")
	}
	for _, line := range lines {
		if line == "" {
			out = append(out, "")
			continue
		}
		out = append(out, fit(pad+line, width))
	}
	for len(out) < height {
		out = append(out, "")
	}
	return out
}

// block builds the three rows in priority order. It never returns blanks, so
// the non-blank count is bounded by construction.
func block(t *theme.Theme, st Status, width int, controls []Control) []string {
	lines := []string{header(t, st)}
	if status := statusLine(t, st, width); status != "" {
		lines = append(lines, status)
	}
	lines = append(lines, actionLine(t, st, width, controls))
	return lines
}

// header is the wordmark and build version.
func header(t *theme.Theme, st Status) string {
	line := t.Accent.Bold(true).Render("dot-agents")
	if version := strings.TrimSpace(st.Version); version != "" {
		line += " " + t.Faint.Render(version)
	}
	return line
}

// statusLine names the current state: the missing model, an opening session,
// or the configured model and project. The project path yields first when the
// row runs out of width, because the model stays the useful part.
func statusLine(t *theme.Theme, st Status, width int) string {
	switch {
	case !st.Configured:
		return t.Error.Bold(true).Render("No model configured")
	case st.Working:
		return t.Text.Render("opening session")
	}

	model := strings.TrimSpace(st.Model)
	thinking := strings.TrimSpace(st.Thinking)
	cwd := shortenHome(st.Cwd)

	var head strings.Builder
	if model != "" {
		head.WriteString(t.Accent.Bold(true).Render(model))
	}
	if thinking != "" {
		if head.Len() > 0 {
			head.WriteString(" ")
		}
		head.WriteString(t.Muted.Render(thinking))
	}
	if cwd == "" {
		return head.String()
	}

	headText := head.String()
	separator := ", "
	if headText == "" {
		separator = ""
	}
	room := width - xansi.StringWidth(headText) - xansi.StringWidth(separator)
	if headText != "" && room < minCwd {
		return headText
	}
	cwd = xansi.Truncate(cwd, max(room, 1), "…")
	return headText + t.Muted.Render(separator+cwd)
}

// actionLine names the primary action for the current state plus help. At
// narrow widths the secondary help hint yields first, then the primary label is
// shortened, then reduced to its key before any ellipsis is used.
func actionLine(t *theme.Theme, st Status, width int, controls []Control) string {
	primary := action{
		key:   keyFor(controls, labelSend, fallbackSend),
		label: "send",
	}
	switch {
	case !st.Configured:
		primary = action{
			key:   keyFor(controls, labelPreferences, fallbackPreferences),
			label: "set up a model",
			short: "set up",
		}
	case st.Working:
		primary = action{key: keyFor(controls, labelCancel, fallbackCancel), label: "cancel"}
	}
	help := action{key: keyFor(controls, labelHelp, fallbackHelp), label: "help"}

	if line := actionsText(t, primary, help); xansi.StringWidth(line) <= width {
		return line
	}
	line := actionsText(t, primary)
	if xansi.StringWidth(line) <= width {
		return line
	}
	if primary.short != "" {
		line = actionsText(t, action{key: primary.key, label: primary.short})
		if xansi.StringWidth(line) <= width {
			return line
		}
	}
	// The key is the part that must survive: it is the only thing the user can
	// act on. Only a terminal narrower than the key itself gets an ellipsis.
	line = t.Accent.Render(primary.key)
	return fit(line, width)
}

type action struct {
	key   string
	label string
	short string
}

func actionsText(t *theme.Theme, actions ...action) string {
	parts := make([]string, 0, len(actions))
	for _, item := range actions {
		parts = append(parts, t.Accent.Render(item.key)+" "+t.Muted.Render(item.label))
	}
	return strings.Join(parts, actionGap)
}

// keyFor returns the live key hint for a label, falling back to the documented
// default so the action row never loses its primary key.
func keyFor(controls []Control, label, fallback string) string {
	for _, control := range controls {
		if !strings.EqualFold(strings.TrimSpace(control.Label), label) {
			continue
		}
		if keys := strings.TrimSpace(control.Keys); keys != "" {
			return keys
		}
	}
	return fallback
}

func fit(line string, width int) string {
	if width <= 0 {
		return ""
	}
	if xansi.StringWidth(line) <= width {
		return line
	}
	return xansi.Truncate(line, width, "…")
}

func shortenHome(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	home = strings.TrimRight(home, string(os.PathSeparator))
	if home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if strings.HasPrefix(path, home+string(os.PathSeparator)) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}
