package app

import (
	"image"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

// appOnlyBindings used to live here: ctrl+k (command palette), ctrl+shift+x
// (dismiss issue) and shift+tab (thinking level) were hardcoded and therefore
// invisible to remapping, help and the settings editor. They are keymap actions
// now (palette, dismiss-issue, thinking-level) with safe defaults that work on
// terminals without the Kitty keyboard protocol.

// stubActionLabels are phase B/C features. A feature replaces one by calling
// registerAction with the same action from its own file.
var stubActionLabels = map[keymap.Action]string{
	keymap.Help:        "help",
	keymap.History:     "prompt history",
	keymap.Search:      "search",
	keymap.Timeline:    "timeline",
	keymap.Sessions:    "sessions",
	keymap.Preferences: "preferences",
	keymap.Output:      "output viewer",
	keymap.Rewind:      "rewind",
	keymap.Export:      "export",
	keymap.Attach:      "attachments",
	keymap.Copy:        "copy",
	keymap.Editor:      "external editor",
}

func (m *Model) onKey(msg tea.KeyPressMsg) tea.Cmd {
	if action, ok := m.keys.Action(msg.String()); ok {
		if cmd, handled := m.onAction(action); handled {
			return cmd
		}
	}
	return m.inputUpdate(msg)
}

// onAction is the central action dispatch. Built-ins run first, then feature
// handlers from actionHandlers, then the placeholder stubs.
func (m *Model) onAction(action keymap.Action) (tea.Cmd, bool) {
	switch action {
	case keymap.Send:
		return m.submit(), true
	case keymap.Queue:
		return m.queuePrompt(), true
	case keymap.QueueRecall:
		return m.queueRecall(), true
	case keymap.Newline, keymap.Complete:
		// The composer owns these keys.
		return nil, false
	case keymap.Cancel, keymap.Back:
		return m.escape(), true
	case keymap.Quit:
		if m.input.Editing() {
			m.cancelQueueEdit()
		}
		m.saveDraft()
		return m.quit(), true
	case keymap.Clear:
		return m.clear(), true
	case keymap.Commands:
		if strings.TrimSpace(m.input.Value()) != "" {
			return nil, false
		}
		return m.openCommands(), true
	case keymap.Help, keymap.Shell:
		// Prefix keys only act on an empty composer; otherwise they type.
		if strings.TrimSpace(m.input.Value()) != "" {
			return nil, false
		}
	case keymap.Palette:
		return m.openCommands(), true
	case keymap.DismissIssue:
		return m.dismissLatestIssue(), true
	case keymap.ThinkingLevel:
		m.cycleThinking()
		return nil, true
	case keymap.ToggleThinking:
		return m.toggleThinking(), true
	case keymap.ToggleTools:
		return m.toggleTools(), true
	case keymap.Expand:
		return m.expandAllTools(), true
	case keymap.Agents:
		if handler := actionHandler(action); handler != nil {
			return handler(m), true
		}
		return m.pickAgent(), true
	case keymap.Mode:
		if handler := actionHandler(action); handler != nil {
			return handler(m), true
		}
		return m.cycleMode(), true
	case keymap.Plan:
		if handler := actionHandler(action); handler != nil {
			return handler(m), true
		}
		return m.setMode(ModePlan), true
	case keymap.ScrollUp:
		m.viewport().Scroll(-wheelLines)
		return nil, true
	case keymap.ScrollDown:
		m.viewport().Scroll(wheelLines)
		return nil, true
	case keymap.PageUp:
		m.viewport().Page(-1)
		return nil, true
	case keymap.PageDown:
		m.viewport().Page(1)
		return nil, true
	case keymap.Bottom:
		m.viewport().Bottom()
		return nil, true
	case keymap.QueueEdit:
		return m.queueEdit(), true
	case keymap.Retry:
		return m.retryLatestIssue(), true
	case keymap.Interrupt:
		return m.interruptRecipient(), true
	case keymap.History, keymap.Search, keymap.Output, keymap.Timeline, keymap.Rewind,
		keymap.Sessions, keymap.Export, keymap.Preferences, keymap.Attach, keymap.Editor, keymap.Copy:
		// Handled by registered feature actions (see stubActionLabels).
	case keymap.SearchNext, keymap.SearchPrev:
		// Search navigation only when a search is active and the composer is
		// empty; otherwise n/N type into the composer.
		if handler := actionHandler(action); handler != nil && m.highlight != nil && strings.TrimSpace(m.input.Value()) == "" {
			return handler(m), true
		}
		return nil, false
	}
	if handler := actionHandler(action); handler != nil {
		return handler(m), true
	}
	if label, ok := stubActionLabels[action]; ok {
		return m.stub(label), true
	}
	return nil, false
}

// openCommands shows the slash command palette.
func (m *Model) openCommands() tea.Cmd {
	if palette, ok := m.modal().(*paletteModal); ok && palette.list.Kind == pickCommand {
		return nil
	}
	return m.openPicker(pickCommand, "commands", m.commandItems(), "")
}

// escape returns from a child view or cancels the root turn. It never
// interrupts a working child; ctrl+c does that for the current recipient.
func (m *Model) escape() tea.Cmd {
	// Completion closes before any other escape behavior.
	if m.input.CompletionOpen() {
		m.input.CloseCompletion()
		return nil
	}
	if m.input.Editing() {
		return m.cancelQueueEdit()
	}
	if cStateFor(m).shell != nil {
		m.CancelLocalShell()
		return nil
	}
	if session := b1SearchPeek(m); session != nil && session.query != "" {
		session.b1Clear(m)
		return nil
	}
	if m.child != nil {
		return m.returnToLead()
	}
	if m.running && m.session != nil && m.Recipient() == domainRoot {
		m.session.Agent.Abort()
	}
	return nil
}

// clear empties the composer, interrupts the recipient, closes a dialog, or
// quits, in that order.
func (m *Model) clear() tea.Cmd {
	if m.modal() != nil {
		return m.popModal()
	}
	if m.input.CompletionOpen() {
		m.input.CloseCompletion()
		return nil
	}
	if m.input.Editing() {
		return m.cancelQueueEdit()
	}
	if cStateFor(m).shell != nil {
		m.CancelLocalShell()
		return nil
	}
	if m.input.Value() != "" {
		m.input.Reset()
		m.saveDraft()
		// A cleared draft is no longer in the way of a deferred approval.
		m.syncPermissionModal()
		return nil
	}
	if m.recipientWorking() {
		return m.interruptRecipient()
	}
	m.saveDraft()
	return m.quit()
}

// submit sends the composer to the recipient, runs a slash command, or runs
// direct shell input. Shell commands never reach the model.
func (m *Model) submit() tea.Cmd {
	text := strings.TrimSpace(m.input.Value())
	if m.input.Editing() {
		return m.submitQueueEdit(text)
	}
	attachments := m.input.Attachments()
	if text == "" && len(attachments) == 0 {
		return nil
	}
	if text != "" {
		if command, ok := m.commandNamed(text); ok {
			m.input.SetValue("")
			return m.run(command)
		}
		if command, ok := shellCommand(m.input.Value()); ok {
			return m.submitShell(command)
		}
	}
	if m.session == nil {
		return m.notify("no session; configure a model first", toastWarn)
	}
	if m.sessionDead() {
		// The composer is untouched: a dead connection must not eat the draft.
		return m.refuseDeadSession()
	}
	if m.Recipient() == domainRoot {
		if len(attachments) > 0 {
			m.input.SetValue("")
			m.invalidateDraftTick()
			m.syncPermissionModal()
			return m.rootSendCommand(text, attachments)
		}
		m.input.SetValue("")
		m.syncPermissionModal()
		if m.viewingAgent(domainRoot) {
			m.view.Bottom()
		}
		return m.deliverRoot(text, []llm.Part{{Kind: llm.PartText, Text: text}}, text)
	}
	wire := text
	if note := ChildAttachmentNote(attachments); note != "" {
		wire += "\n\n" + note
	}
	m.input.SetValue("")
	m.invalidateDraftTick()
	m.syncPermissionModal()
	recipient := m.Recipient()
	if m.child != nil {
		m.child.stale = true
	}
	return tea.Batch(m.sendToComposer(recipient, wire, text), m.loadChild())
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

// onClick retries or dismisses a failure, or expands/collapses the thinking or
// tool block under the pointer.
func (m *Model) onClick(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft {
		return nil
	}
	if cmd, handled := m.clickIssue(msg.X, msg.Y); handled {
		return cmd
	}
	if !image.Pt(msg.X, msg.Y).In(m.transcriptArea) {
		return nil
	}
	block := m.viewport().At(msg.Y - m.transcriptArea.Min.Y)
	if toggler, ok := block.(transcript.Toggler); ok {
		toggler.Toggle(m.renderContext(m.transcriptArea.Dx()))
	}
	return nil
}
