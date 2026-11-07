package app

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/dustin/go-humanize"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/palette"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

const (
	pickCommand  = "command"
	pickModel    = "model"
	pickThinking = "thinking"
	pickAgent    = "agent"
	pickResume   = "resume"

	conversationLimit = 50
	openerChars       = 80
)

// builtInCommands are implemented by the phase A shell.
var builtInCommands = []palette.Item{
	{Title: "/model", Value: "model"},
	{Title: "/thinking", Hint: "shift+tab", Value: "thinking"},
	{Title: "/agents", Value: "agents"},
	{Title: "/resume", Value: "resume"},
	{Title: "/new", Value: "new"},
	{Title: "/mode", Hint: "alt+m", Value: "mode"},
	{Title: "/plan", Value: "plan"},
	{Title: "/theme", Value: "theme"},
	{Title: "/width", Value: "width"},
	{Title: "/compact", Value: "compact"},
	{Title: "/queue", Value: "queue"},
	{Title: "/retry", Value: "retry"},
	{Title: "/dismiss", Value: "dismiss"},
	{Title: "/toggle-thinking", Value: "toggle-thinking"},
	{Title: "/toggle-tools", Value: "toggle-tools"},
	{Title: "/quit", Value: "quit"},
}

// stubCommands are placeholders for phase B/C features. A feature that
// registers a command with the same Value replaces both the item and the
// behavior without editing this file.
var stubCommands = []palette.Item{
	{Title: "/help", Value: "help"},
	{Title: "/search", Value: "search"},
	{Title: "/history", Value: "history"},
	{Title: "/timeline", Value: "timeline"},
	{Title: "/sessions", Value: "sessions"},
	{Title: "/settings", Value: "settings"},
	{Title: "/permissions", Value: "permissions"},
	{Title: "/rewind", Value: "rewind"},
	{Title: "/export", Value: "export"},
	{Title: "/output", Value: "output"},
	{Title: "/copy", Value: "copy"},
	{Title: "/attach", Value: "attach"},
	{Title: "/shell", Value: "shell"},
	{Title: "/editor", Value: "editor"},
}

// commandBindings lets palette hints follow remapped keys.
var commandBindings = map[string]keymap.Action{
	"agents":          keymap.Agents,
	"mode":            keymap.Mode,
	"plan":            keymap.Plan,
	"queue":           keymap.QueueEdit,
	"retry":           keymap.Retry,
	"dismiss":         keymap.DismissIssue,
	"thinking":        keymap.ThinkingLevel,
	"toggle-thinking": keymap.ToggleThinking,
	"toggle-tools":    keymap.ToggleTools,
	"quit":            keymap.Quit,
	"help":            keymap.Help,
	"search":          keymap.Search,
	"history":         keymap.History,
	"timeline":        keymap.Timeline,
	"sessions":        keymap.Sessions,
	"settings":        keymap.Preferences,
	"permissions":     keymap.Preferences,
	"rewind":          keymap.Rewind,
	"export":          keymap.Export,
	"output":          keymap.Output,
	"copy":            keymap.Copy,
	"attach":          keymap.Attach,
	"shell":           keymap.Shell,
	"editor":          keymap.Editor,
}

// commandItems merges core, feature and stub commands, first value wins. The
// command palette and commandNamed both use it, so a feature command is
// reachable both ways.
func (m *Model) commandItems() []palette.Item {
	items := make([]palette.Item, 0, len(builtInCommands)+len(stubCommands))
	seen := make(map[string]bool, len(builtInCommands)+len(stubCommands))
	add := func(item palette.Item) {
		if item.Value == "" || seen[item.Value] {
			return
		}
		seen[item.Value] = true
		if action, ok := commandBindings[item.Value]; ok {
			if hint := m.keys.Hint(action); hint != "" {
				item.Hint = hint
			}
		}
		items = append(items, item)
	}
	for _, item := range builtInCommands {
		add(item)
	}
	for _, item := range registeredCommands() {
		add(item)
	}
	for _, item := range stubCommands {
		add(item)
	}
	return items
}

func (m *Model) commandNamed(text string) (string, bool) {
	for _, command := range m.commandItems() {
		if command.Title == text {
			return command.Value, true
		}
	}
	return "", false
}

// run executes a slash command. Registered feature handlers win so features can
// replace stubs and built-ins without touching this switch.
func (m *Model) run(command string) tea.Cmd {
	if handler := commandHandler(command); handler != nil {
		return handler(m)
	}
	switch command {
	case "model":
		return m.pickModel()
	case "thinking":
		return m.pickThinking()
	case "agents":
		return m.pickAgent()
	case "resume":
		return m.listConversations()
	case "new":
		return m.open("", "", "")
	case "mode":
		return m.cycleMode()
	case "plan":
		return m.setMode(ModePlan)
	case "theme":
		return m.cycleTheme()
	case "width":
		return m.cycleWidth()
	case "compact":
		return m.toggleCompact()
	case "queue":
		return m.queueEdit()
	case "retry":
		return m.retryLatestIssue()
	case "dismiss":
		return m.dismissLatestIssue()
	case "toggle-thinking":
		return m.toggleThinking()
	case "toggle-tools":
		return m.toggleTools()
	case "quit":
		return m.quit()
	}
	for _, stub := range stubCommands {
		if stub.Value == command {
			return m.stub(stub.Value)
		}
	}
	return m.notify("unknown command /"+command, toastWarn)
}

// stub reports a feature that belongs to a later build.
func (m *Model) stub(feature string) tea.Cmd {
	return m.notify(feature+" is coming in this build", toastInfo)
}

// toggleThinking flips thinking blocks through setDisplay, so the choice is
// applied, persisted and restored on the next start instead of only living in
// this run's model.
func (m *Model) toggleThinking() tea.Cmd {
	display := m.display
	display.Thinking = !display.Thinking
	return tea.Batch(m.setDisplay(display), m.notify("thinking blocks "+onOff(display.Thinking), toastInfo))
}

// toggleTools flips tool output the same way thinking blocks are toggled.
func (m *Model) toggleTools() tea.Cmd {
	display := m.display
	display.Tools = !display.Tools
	return tea.Batch(m.setDisplay(display), m.notify("tool output "+onOff(display.Tools), toastInfo))
}

func onOff(value bool) string {
	if value {
		return "on"
	}
	return "off"
}

// cycleTheme walks auto -> dark -> light and applies the theme live.
func (m *Model) cycleTheme() tea.Cmd {
	next := prefs.ThemeAuto
	switch m.display.Theme {
	case prefs.ThemeAuto:
		next = prefs.ThemeDark
	case prefs.ThemeDark:
		next = prefs.ThemeLight
	case prefs.ThemeLight:
		next = prefs.ThemeAuto
	}
	display := m.display
	display.Theme = next
	return tea.Batch(m.setDisplay(display), m.notify("theme: "+next, toastInfo))
}

// cycleWidth walks the reading widths, ending back at automatic.
func (m *Model) cycleWidth() tea.Cmd {
	widths := []int{0, 72, 88, 108, 120, 140}
	next := widths[0]
	for i, width := range widths {
		if width == m.display.Width {
			next = widths[(i+1)%len(widths)]
			break
		}
	}
	display := m.display
	display.Width = next
	label := fmt.Sprint(next)
	if next == 0 {
		label = "auto"
	}
	return tea.Batch(m.setDisplay(display), m.notify("width: "+label, toastInfo))
}

func (m *Model) toggleCompact() tea.Cmd {
	display := m.display
	display.Compact = !display.Compact
	return tea.Batch(m.setDisplay(display), m.notify("compact "+onOff(display.Compact), toastInfo))
}

func (m *Model) openPicker(kind, title string, items []palette.Item, current string) tea.Cmd {
	return m.pushModal(newPaletteModal(kind, title, items, current))
}

// onPick dispatches a palette selection. Feature pickers are consulted first
// for their own kinds; the core kinds are handled here.
func (m *Model) onPick(event overlay.Event) tea.Cmd {
	if handler := pickHandler(event.Action); handler != nil {
		item, _ := event.Data.(palette.Item)
		return handler(m, item)
	}
	switch event.Action {
	case pickCommand:
		return m.run(event.Value)
	case pickModel:
		if m.session == nil {
			return nil
		}
		agent := m.session.Agent
		return func() tea.Msg {
			if err := agent.SetModel(event.Value); err != nil {
				return newToast(err.Error(), toastError)
			}
			return nil
		}
	case pickThinking:
		if m.session == nil {
			return nil
		}
		_ = m.session.Agent.SetThinking(event.Value)
	case pickAgent:
		return m.switchRecipient(event.Value, true)
	case pickResume:
		return m.open(event.Value, "", "")
	}
	return nil
}

func (m *Model) pickModel() tea.Cmd {
	if m.session == nil {
		return m.notify("no session to change models", toastWarn)
	}
	var items []palette.Item
	for _, ref := range m.deps.Catalog.Refs() {
		provider, id, _ := strings.Cut(ref, "/")
		name := id
		if _, model, err := m.deps.Catalog.File().Lookup(ref); err == nil && model.Name != "" {
			name = model.Name
		}
		items = append(items, palette.Item{Title: name, Hint: provider, Value: ref})
	}
	return m.openPicker(pickModel, "model", items, m.session.Agent.Status().Model.Ref)
}

func thinkingLevels(model llm.Model) []string {
	if len(model.Thinking) == 0 {
		return nil
	}
	return append([]string{"off"}, model.Thinking...)
}

func (m *Model) pickThinking() tea.Cmd {
	if m.session == nil {
		return m.notify("no session to change thinking", toastWarn)
	}
	status := m.session.Agent.Status()
	levels := thinkingLevels(status.Model)
	if len(levels) == 0 {
		return m.notify(status.Model.Name+" has no thinking levels", toastInfo)
	}
	items := make([]palette.Item, 0, len(levels))
	for _, level := range levels {
		items = append(items, palette.Item{Title: level, Value: level})
	}
	return m.openPicker(pickThinking, "thinking", items, status.Thinking)
}

func (m *Model) cycleThinking() {
	if m.session == nil {
		return
	}
	status := m.session.Agent.Status()
	if levels := thinkingLevels(status.Model); len(levels) > 0 {
		_ = m.session.Agent.SetThinking(levels[(slices.Index(levels, status.Thinking)+1)%len(levels)])
	}
}

// expandAllTools opens every tool block, then lifts the global override. The
// override goes through setDisplay so expanding tools stays expanded after a
// restart; the return value carries that asynchronous preference write.
func (m *Model) expandAllTools() tea.Cmd {
	for _, block := range m.blocks() {
		tool, ok := block.(*transcript.Tool)
		if !ok || tool.Open == nil || *tool.Open {
			continue
		}
		tool.Toggle(transcript.Context{Tools: true})
	}
	if m.display.Tools && m.showTools {
		return nil
	}
	display := m.display
	display.Tools = true
	return m.setDisplay(display)
}

func (m *Model) pickAgent() tea.Cmd {
	if m.session == nil {
		return m.notify("no agents yet", toastWarn)
	}
	views := m.agents.list()
	if len(views) <= 1 {
		return m.notify("no subagents yet", toastInfo)
	}
	items := make([]palette.Item, 0, len(views))
	for _, view := range views {
		hint := view.Status
		if view.CurrentTool != "" {
			hint = view.CurrentTool
		}
		items = append(items, palette.Item{Title: strings.Repeat("  ", int(view.Depth)) + view.Name, Hint: hint, Value: view.Name})
	}
	return m.openPicker(pickAgent, "agents", items, m.Recipient())
}

func (m *Model) listConversations() tea.Cmd {
	if m.deps.Store == nil {
		return m.stub("sessions")
	}
	q, cwd := m.deps.Store.Q(), m.deps.Cwd
	var current string
	if m.session != nil {
		current = m.session.Team
	}
	return func() tea.Msg {
		rows, err := q.ListConversations(m.ctx, conversationLimit)
		if err != nil {
			return newToast(err.Error(), toastError)
		}
		items := make([]palette.Item, 0, len(rows))
		for _, row := range rows {
			if row.ID == current {
				continue
			}
			hint := humanize.Time(time.UnixMilli(row.UpdatedAt))
			if row.Cwd != cwd {
				hint = filepath.Base(row.Cwd) + "  " + hint
			}
			items = append(items, palette.Item{Title: opener(row.Opener), Hint: hint, Value: row.ID})
		}
		if len(items) == 0 {
			return newToast("no other conversations", toastInfo)
		}
		return sessionsMsg{items: items}
	}
}

func opener(body string) string {
	var message llm.Message
	if err := json.Unmarshal([]byte(body), &message); err != nil || message.Text() == "" {
		return "untitled"
	}
	text := strings.Join(strings.Fields(message.Text()), " ")
	if runes := []rune(text); len(runes) > openerChars {
		return string(runes[:openerChars-1]) + "…"
	}
	return text
}

func compact(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 1_000_000:
		return fmt.Sprintf("%dk", (n+500)/1000)
	default:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	}
}
