package input

// StartEdit pulls a queued message back into the composer. The composer's
// previous contents are set aside and restored by FinishEdit. Starting an edit
// is undoable, and repeated calls replace the edited text without losing the
// original backup.
func (m *Model) StartEdit(text string) {
	if !m.editing {
		m.editBackup = m.area.Value()
		m.editing = true
	}
	before := m.snapshot()
	m.setAreaValue(text)
	m.area.MoveToEnd()
	m.pushUndo(before)
	m.redo = nil
	m.lastKind = editNone
	m.resetBrowsing()
	m.comp = completionState{}
}

// Editing reports whether a queued message is being edited.
func (m *Model) Editing() bool { return m.editing }

// FinishEdit returns the edited text, ends editing mode, and restores the
// composer contents that were present before StartEdit. The app decides
// whether to send/re-queue the returned text or drop it. Undo/redo history is
// reset so an Undo or Redo can never resurrect the queued text; the edited
// value is returned exactly once to the caller.
//
// When no edit is active FinishEdit is a no-op that returns the current
// composer value (the historical behavior app code relies on); use Editing to
// tell the two cases apart.
func (m *Model) FinishEdit() string {
	if !m.editing {
		return m.area.Value()
	}
	edited := m.area.Value()
	m.editing = false
	m.setAreaValue(m.editBackup)
	m.area.MoveToEnd()
	m.editBackup = ""
	m.resetBrowsing()
	m.resetUndo()
	m.comp = completionState{}
	return edited
}

// EditBackup returns the composer value set aside by StartEdit.
func (m *Model) EditBackup() string { return m.editBackup }
