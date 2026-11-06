package app

import (
	"image"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func (m *Model) onKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.palette.IsOpen() && m.palette.Picker {
		return m.pickerKey(msg)
	}
	if m.globalKey(msg) {
		return nil
	}
	if m.palette.IsOpen() {
		if cmd, handled := m.commandKey(msg); handled {
			return cmd
		}
	}
	switch msg.String() {
	case "esc":
		return m.escape()
	case "ctrl+c":
		switch {
		case strings.TrimSpace(m.input.Value()) != "":
			m.input.Reset()
			m.palette.Close()
		case m.running:
			m.session.Agent.Abort()
		default:
			return m.quit()
		}
		return nil
	case "ctrl+d":
		if m.input.Value() == "" {
			return m.quit()
		}
	case "enter":
		return m.submit()
	}
	cmd := m.input.Update(msg)
	m.syncCommands()
	return cmd
}

func (m *Model) globalKey(msg tea.KeyPressMsg) bool {
	switch msg.String() {
	case "ctrl+t":
		m.showThinking = !m.showThinking
	case "ctrl+o":
		m.showTools = !m.showTools
	case "ctrl+g":
		m.pickAgent()
	case "shift+tab":
		m.cycleThinking()
	case "pgup":
		m.viewport().Page(-1)
	case "pgdown":
		m.viewport().Page(1)
	case "ctrl+end":
		m.viewport().Bottom()
	default:
		return false
	}
	return true
}

func (m *Model) pickerKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+c":
		m.palette.Close()
	case "enter":
		return m.choose()
	case "up", "ctrl+p":
		m.palette.Move(-1)
	case "down", "ctrl+n", "tab":
		m.palette.Move(1)
	case "backspace":
		m.palette.Backspace()
	default:
		if msg.Text != "" && msg.Mod&^tea.ModShift == 0 {
			m.palette.Type(msg.Text)
		}
	}
	return nil
}

func (m *Model) commandKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	switch msg.String() {
	case "up", "ctrl+p":
		m.palette.Move(-1)
	case "down", "ctrl+n":
		m.palette.Move(1)
	case "tab":
		if item, ok := m.palette.Selected(); ok {
			m.input.SetValue(item.Title)
			m.syncCommands()
		}
	case "esc":
		m.palette.Close()
	case "enter":
		item, ok := m.palette.Selected()
		if !ok {
			return nil, false
		}
		m.input.Reset()
		m.palette.Close()
		return m.run(item.Value), true
	default:
		return nil, false
	}
	return nil, true
}

// syncCommands opens the command palette while the input is a bare slash command.
func (m *Model) syncCommands() {
	value := m.input.Value()
	if strings.HasPrefix(value, "/") && !strings.ContainsAny(value, " \n") {
		if !m.palette.IsOpen() {
			m.palette.Open(pickCommand, "", commands, false, "")
		}
		m.palette.Filter(value[1:])
		return
	}
	if m.palette.IsOpen() && !m.palette.Picker {
		m.palette.Close()
	}
}

// escape stops whatever agent is on screen; with nothing running it leaves a subagent view.
func (m *Model) escape() tea.Cmd {
	if m.child != nil {
		if view, ok := m.childAgent(); ok && view.Working() {
			return m.interrupt(m.child.name)
		}
		m.child = nil
		return nil
	}
	if m.running && m.session != nil {
		m.session.Agent.Abort()
	}
	return nil
}

func (m *Model) submit() tea.Cmd {
	text := strings.TrimSpace(m.input.Value())
	if text == "" || m.session == nil {
		return nil
	}
	if command, ok := commandNamed(text); ok {
		m.input.Reset()
		m.palette.Close()
		return m.run(command)
	}
	m.input.Remember(text)
	m.input.Reset()
	m.palette.Close()
	if m.child != nil {
		m.child.view.Bottom()
		return m.send(m.child.name, text)
	}
	m.view.Bottom()
	m.feed.Queue(text)
	m.session.Agent.Submit(llm.UserText(llm.OriginTyped, "", text))
	return m.animate()
}

func (m *Model) viewport() *transcript.Viewport {
	if m.child != nil {
		return m.child.view
	}
	return m.view
}

func (m *Model) blocks() []transcript.Block {
	if m.child != nil {
		return m.child.feed.Blocks()
	}
	return m.feed.Blocks()
}

func (m *Model) onWheel(msg tea.MouseWheelMsg) {
	switch msg.Button {
	case tea.MouseWheelUp:
		m.viewport().Scroll(-wheelLines)
	case tea.MouseWheelDown:
		m.viewport().Scroll(wheelLines)
	default:
	}
}

// onClick expands or collapses the thinking or tool block under the pointer.
func (m *Model) onClick(msg tea.MouseClickMsg) {
	if msg.Button != tea.MouseLeft || !image.Pt(msg.X, msg.Y).In(m.transcriptArea) {
		return
	}
	block := m.viewport().At(msg.Y - m.transcriptArea.Min.Y)
	if toggler, ok := block.(transcript.Toggler); ok {
		toggler.Toggle(m.renderContext(m.transcriptArea.Dx()))
	}
}
