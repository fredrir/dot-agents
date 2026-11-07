package input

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

func (m *Model) Editing() bool { return m.editing }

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

func (m *Model) EditBackup() string { return m.editBackup }
