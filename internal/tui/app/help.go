package app

// Help dialog (phase B1).
//
// The help modal is generated from the live keymap and command list, so user
// remaps and feature commands show up without a second table. Sections cover
// keybindings, slash commands, modes and the less discoverable workflows.

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/palette"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const b1HelpKeyColumn = 14

// b1ModeCycle documents the order used by cycleMode.
const b1ModeCycle = "smart → plan → auto → normal"

// b1Theme falls back to the dark theme when a modal is rendered without one
// (embedders and a few tests call Render directly).
func b1Theme(env overlay.Env) *theme.Theme {
	if env.Theme != nil {
		return env.Theme
	}
	return theme.New(true)
}

// b1OpenHelp opens the scrollable help dialog.
func (m *Model) b1OpenHelp() tea.Cmd {
	if m.modal() != nil {
		return nil
	}
	return m.pushModal(&b1HelpModal{model: m})
}

// b1HelpAction is one row in a keybinding group.
type b1HelpAction struct {
	action keymap.Action
	label  string
}

// b1HelpGroup keeps the ordering explicit; the keymap package has no grouping.
type b1HelpGroup struct {
	title   string
	actions []b1HelpAction
}

var b1HelpGroups = []b1HelpGroup{
	{title: "Composer", actions: []b1HelpAction{
		{keymap.Send, "send message"},
		{keymap.Newline, "newline"},
		{keymap.Cancel, "cancel / back"},
		{keymap.Clear, "clear / quit"},
		{keymap.Commands, "slash commands"},
		{keymap.History, "prompt history"},
		{keymap.Complete, "complete path"},
		{keymap.Shell, "shell command"},
		{keymap.Attach, "attach file"},
		{keymap.Editor, "external editor"},
		{keymap.QueueEdit, "edit queued message"},
		{keymap.Queue, "queue message"},
		{keymap.QueueRecall, "recall queued message"},
		{keymap.Retry, "retry failure"},
	}},
	{title: "Navigation", actions: []b1HelpAction{
		{keymap.Search, "search transcript"},
		{keymap.SearchNext, "next match"},
		{keymap.SearchPrev, "previous match"},
		{keymap.ScrollUp, "scroll up"},
		{keymap.ScrollDown, "scroll down"},
		{keymap.PageUp, "page up"},
		{keymap.PageDown, "page down"},
		{keymap.Bottom, "bottom"},
	}},
	{title: "Inspect", actions: []b1HelpAction{
		{keymap.Expand, "expand tools"},
		{keymap.Output, "tool output viewer"},
		{keymap.ToggleThinking, "thinking blocks"},
		{keymap.ToggleTools, "tool output"},
		{keymap.Copy, "copy block"},
	}},
	{title: "Agents & sessions", actions: []b1HelpAction{
		{keymap.Agents, "agents"},
		{keymap.Timeline, "timeline"},
		{keymap.Sessions, "sessions"},
		{keymap.Mode, "execution mode"},
		{keymap.Plan, "plan mode"},
		{keymap.Rewind, "rewind"},
		{keymap.Export, "export transcript"},
	}},
	{title: "Display", actions: []b1HelpAction{
		{keymap.Preferences, "preferences"},
		{keymap.Palette, "command palette"},
		{keymap.ThinkingLevel, "cycle thinking level"},
		{keymap.DismissIssue, "dismiss failure banner"},
		{keymap.Help, "help"},
		{keymap.Quit, "quit"},
	}},
}

// b1HelpModal is a centered, scrollable reference sheet.
type b1HelpModal struct {
	model  *Model
	top    int
	height int
}

func (h *b1HelpModal) Kind() overlay.Kind { return overlay.Center }
func (h *b1HelpModal) Title() string      { return "help" }

func (h *b1HelpModal) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "ctrl+c", "?":
			return overlay.Close(), nil, true
		case "up", "k":
			h.scroll(-1)
			return overlay.Event{}, nil, true
		case "down", "j":
			h.scroll(1)
			return overlay.Event{}, nil, true
		case "pgup", "space":
			h.scroll(-max(h.height-1, 1))
			return overlay.Event{}, nil, true
		case "pgdown":
			h.scroll(max(h.height-1, 1))
			return overlay.Event{}, nil, true
		case "home", "g":
			h.top = 0
			return overlay.Event{}, nil, true
		case "end", "G":
			h.top = 1 << 30
			return overlay.Event{}, nil, true
		default:
			if msg.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModMeta|tea.ModSuper) != 0 {
				return overlay.Event{}, nil, false
			}
			return overlay.Event{}, nil, true
		}
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			h.scroll(-1)
		case tea.MouseWheelDown:
			h.scroll(1)
		default:
		}
		return overlay.Event{}, nil, true
	case tea.MouseClickMsg:
		return overlay.Event{}, nil, true
	}
	return overlay.Event{}, nil, false
}

// Scroll moves the help viewport; the shell forwards wheel and pgup/pgdn here
// when the dialog declines them.
func (h *b1HelpModal) Scroll(delta int) { h.scroll(delta) }

func (h *b1HelpModal) scroll(delta int) {
	h.top = max(h.top+delta, 0)
}

func (h *b1HelpModal) Render(env overlay.Env) []string {
	width := max(env.Width, 1)
	lines := b1HelpLines(h.model, b1Theme(env), width)
	height := max(env.Height, 0)
	h.height = height
	if length := len(lines); length > height {
		h.top = clamp(h.top, 0, length-height)
	} else {
		h.top = 0
	}
	if height == 0 {
		return nil
	}
	end := min(h.top+height, len(lines))
	return lines[h.top:end]
}

func (h *b1HelpModal) Footer(env overlay.Env) string {
	_ = env
	return "↑↓ scroll, pgup/pgdn, esc close"
}

func (h *b1HelpModal) Cursor(overlay.Env) (overlay.Cursor, bool) { return overlay.Cursor{}, false }

// b1HelpLines builds the complete (unwindowed) help content.
func b1HelpLines(m *Model, t *theme.Theme, width int) []string {
	line := func(text string) string { return xansi.Truncate(text, width, "…") }
	overrides := m.keys.Overrides()
	var out []string
	out = append(out, line(t.Text.Bold(true).Render("dot-agents help")))
	out = append(out, line(t.Faint.Render("keys, commands and modes, esc closes")))
	out = append(out, "")

	out = append(out, line(t.Accent.Bold(true).Render("Keybindings")))
	for _, group := range b1HelpGroups {
		out = append(out, line("  "+t.Muted.Bold(true).Render(group.title)))
		for _, entry := range group.actions {
			out = append(out, b1HelpActionLine(m, t, width, entry, overrides))
		}
		out = append(out, "")
	}

	out = append(out, line(t.Accent.Bold(true).Render("Slash commands")))
	for _, item := range m.commandItems() {
		text := fmt.Sprintf("  %-18s %s", b3OneLine(item.Title), b3OneLine(item.Hint))
		out = append(out, line(t.Text.Render(strings.TrimRight(text, " "))))
	}
	out = append(out, "")

	out = append(out, line(t.Accent.Bold(true).Render("Modes")))
	mode := m.Mode()
	for _, entry := range []struct {
		mode Mode
		text string
	}{
		{ModeSmart, "auto inside workspace; asks at boundary or unknown"},
		{ModePlan, "blocks mutations and delegation; read-only tools run"},
		{ModeAuto, "trusts every tool; no prompts"},
		{ModeNormal, "manual; asks before mutations and delegation"},
	} {
		style := t.Text
		marker := "  "
		if entry.mode == mode {
			style = t.Warning
			marker = "▸ "
		}
		out = append(out, line(style.Render(marker)+style.Render(fmt.Sprintf("%-7s %s", entry.mode, entry.text))))
	}
	out = append(out, line(t.Faint.Render(fmt.Sprintf(
		"  current: %s  (%s cycles %s)", mode, hintOr(m, keymap.Mode, "alt+m"), b1ModeCycle,
	))))
	out = append(out, "")

	out = append(out, line(t.Accent.Bold(true).Render("Tips")))
	tips := []string{
		hintOr(m, keymap.Search, "ctrl+f") + " searches rendered transcript lines; enter keeps matches, n/N step and esc clears.",
		hintOr(m, keymap.History, "ctrl+r") + " searches prompt history; enter inserts into the composer without sending.",
		hintOr(m, keymap.Output, "ctrl+x") + " opens the selected or newest tool output, with its own search and copy.",
		hintOr(m, keymap.Rewind, "alt+w") + " reopens a checkpoint; " + hintOr(m, keymap.Sessions, "alt+s") + " browses past sessions.",
		hintOr(m, keymap.Export, "alt+e") + " exports the current transcript; " + hintOr(m, keymap.Preferences, "ctrl+,") + " edits display settings and keybindings.",
		"/screen-reader switches to linear output with role labels, ASCII dialogs and static status; /mouse and /alt-screen toggle the terminal modes.",
		"shift+drag selects text in most terminals.",
	}
	for _, tip := range tips {
		out = append(out, b1WrapStyled("  ", tip, width, t.Muted)...)
	}
	return out
}

func b1HelpActionLine(m *Model, t *theme.Theme, width int, entry b1HelpAction, overrides map[string][]string) string {
	hint := b3OneLine(m.KeyHint(entry.action))
	key := hint
	if key == "" {
		key = "—"
	}
	keyStyle := t.Text
	marker := ""
	if keys, changed := overrides[string(entry.action)]; changed {
		keyStyle = t.Warning
		if len(keys) == 0 {
			key = "—"
		}
		marker = "  (remapped)"
	}
	key = xansi.Truncate(key, b1HelpKeyColumn, "…")
	pad := strings.Repeat(" ", max(b1HelpKeyColumn-xansi.StringWidth(key), 0))
	text := "  " + keyStyle.Render(key) + pad + t.Muted.Render(entry.label) + t.Faint.Render(marker)
	return xansi.Truncate(text, width, "…")
}

func hintOr(m *Model, action keymap.Action, fallback string) string {
	if hint := b3OneLine(m.KeyHint(action)); hint != "" {
		return hint
	}
	return fallback
}

// b1WrapStyled wraps plain text and styles each resulting line, keeping the
// continuation lines aligned under the first one.
func b1WrapStyled(prefix, text string, width int, style lipgloss.Style) []string {
	available := max(width-xansi.StringWidth(prefix), 1)
	wrapped := xansi.Wrap(text, available, "")
	parts := strings.Split(wrapped, "\n")
	out := make([]string, 0, len(parts))
	for i, part := range parts {
		indent := prefix
		if i > 0 {
			indent = strings.Repeat(" ", max(xansi.StringWidth(prefix), 1))
		}
		out = append(out, xansi.Truncate(indent+style.Render(part), width, "…"))
	}
	return out
}

func init() {
	registerAction(keymap.Help, func(m *Model) tea.Cmd { return m.b1OpenHelp() })
	registerCommand(palette.Item{Title: "/help", Hint: "keys & commands", Value: "help"}, func(m *Model) tea.Cmd {
		return m.b1OpenHelp()
	})
}
