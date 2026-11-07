package app

// Phase C: per-recipient draft persistence.
//
// The in-memory map on Model stays the source of truth while the app runs;
// every save is mirrored to input's per-key draft file so drafts survive a
// restart. Files live under <layout.Home>/drafts (falling back to the user
// config directory). Typing schedules one debounced write instead of touching
// the disk per keystroke, and drafts are only deleted when a message is
// actually submitted or the composer is explicitly cleared.

import (
	"os"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"
)

const draftDebounce = 600 * time.Millisecond

type draftTickMsg struct {
	key string
	seq int
}

type draftSavedMsg struct {
	key   string
	value string
	err   error
}

func init() {
	registerMessage(func(m *Model, msg draftTickMsg) tea.Cmd { return m.onDraftTick(msg) })
	registerMessage(func(m *Model, msg draftSavedMsg) tea.Cmd { return m.onDraftSaved(msg) })
}

// setupInput configures the composer's draft directory, completion root and
// startup draft once the model exists. It is called by New before Init.
func (m *Model) setupInput() {
	m.input.SetCwd(m.cwd())
	m.input.SetDraftDir(m.draftDir())
	m.input.SetDraftKey(m.Recipient())
	m.restoreDraft(m.Recipient())
}

func (m *Model) draftDir() string {
	if home := m.layoutPaths().Home; home != "" {
		return filepath.Join(home, "drafts")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "dot-agents", "drafts")
}

// DraftDir reports where recipient drafts are persisted. It is empty when
// neither the layout nor the user config directory could be resolved.
func (m *Model) DraftDir() string { return m.draftDir() }

// inputUpdate forwards a message to the composer and schedules the debounced
// draft save when the text changed. It is the only path typing takes into the
// composer, so a key never writes a draft file directly.
func (m *Model) inputUpdate(msg tea.Msg) tea.Cmd {
	before := m.input.Value()
	cmd := m.input.Update(msg)
	if m.input.Value() == before || m.input.Editing() {
		return cmd
	}
	// Clearing the draft is one of the moments a deferred approval may take
	// focus (submitting and closing a dialog are the others).
	if m.input.Value() == "" {
		m.syncPermissionModal()
	}
	tick := m.scheduleDraftSave()
	if cmd == nil {
		return tick
	}
	return tea.Batch(cmd, tick)
}

func (m *Model) invalidateDraftTick() { cStateFor(m).draftSeq.Add(1) }

func (m *Model) scheduleDraftSave() tea.Cmd {
	state := cStateFor(m)
	seq := int(state.draftSeq.Add(1))
	key := m.Recipient()
	return tea.Tick(draftDebounce, func(time.Time) tea.Msg {
		return draftTickMsg{key: key, seq: seq}
	})
}

func (m *Model) onDraftTick(msg draftTickMsg) tea.Cmd {
	state := cStateFor(m)
	if int64(msg.seq) != state.draftSeq.Load() || msg.key != m.Recipient() || m.input.Editing() {
		return nil
	}
	// Capture plain values before returning the command: input.Model embeds a
	// textarea and must never be copied into another goroutine.
	key, value := msg.key, m.input.Value()
	row, col := m.input.Line(), m.input.Column()
	if m.input.DraftDir() == "" {
		return nil
	}
	if value == "" {
		snapshot := m.input
		return func() tea.Msg {
			if int64(msg.seq) != state.draftSeq.Load() {
				return nil
			}
			err := snapshot.ClearDraft(key)
			if os.IsNotExist(err) {
				err = nil
			}
			return draftSavedMsg{key: key, err: err}
		}
	}
	return func() tea.Msg {
		if int64(msg.seq) != state.draftSeq.Load() {
			return nil
		}
		// SaveDraftValue takes the key, value and cursor explicitly and never
		// reads the composer, so this write is safe off the UI goroutine.
		return draftSavedMsg{key: key, value: value, err: m.input.SaveDraftValue(key, value, row, col)}
	}
}

func (m *Model) onDraftSaved(msg draftSavedMsg) tea.Cmd {
	if msg.err != nil {
		m.addIssue(IssueWarn, "draft could not be saved", msg.err.Error(), true, nil)
		return nil
	}
	if m.drafts == nil {
		m.drafts = map[string]string{}
	}
	if msg.value == "" {
		delete(m.drafts, msg.key)
	} else {
		m.drafts[msg.key] = msg.value
	}
	return nil
}

// persistDraft mirrors value into the in-memory map and the draft file. An
// empty value removes both: the composer is empty because the user cleared it
// or submitted it, not because a draft should be forgotten. Callers that
// must not delete a saved draft skip saving.
func (m *Model) persistDraft(key, value string) {
	if m.drafts == nil {
		m.drafts = map[string]string{}
	}
	key = normalRecipient(key)
	snapshot := m.input
	var err error
	if value == "" {
		delete(m.drafts, key)
		err = snapshot.ClearDraft(key)
		if os.IsNotExist(err) {
			err = nil
		}
	} else {
		m.drafts[key] = value
		row, col := 0, 0
		if key == m.Recipient() {
			row, col = m.input.Line(), m.input.Column()
		}
		err = snapshot.SaveDraftValue(key, value, row, col)
	}
	if err != nil {
		m.addIssue(IssueWarn, "draft could not be saved", err.Error(), true, nil)
	}
}

// clearDraftFor removes both the in-memory and persisted draft for one
// recipient. It is only called after a successful handoff to the agent or
// shell.
func (m *Model) clearDraftFor(key string) {
	key = normalRecipient(key)
	if m.drafts != nil {
		delete(m.drafts, key)
	}
	snapshot := m.input
	if err := snapshot.ClearDraft(key); err != nil && !os.IsNotExist(err) {
		m.addIssue(IssueWarn, "draft could not be cleared", err.Error(), true, nil)
	}
}

// loadRecipientDraft resets the composer and restores key's draft from disk,
// falling back to the in-memory copy if the file is missing or unreadable.
func (m *Model) loadRecipientDraft(key string) {
	key = normalRecipient(key)
	m.input.Reset()
	m.input.SetDraftKey(key)
	err := m.input.LoadDraft(key)
	if err != nil {
		m.addIssue(IssueWarn, "draft could not be restored", err.Error(), true, nil)
	}
	value := m.input.Value()
	if value == "" {
		if draft := m.drafts[key]; draft != "" {
			m.input.SetValue(draft)
			value = draft
		}
	}
	if m.drafts == nil {
		m.drafts = map[string]string{}
	}
	if value == "" {
		delete(m.drafts, key)
	} else {
		m.drafts[key] = value
	}
}
