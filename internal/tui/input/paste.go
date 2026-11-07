package input

import "strings"

// paste inserts pasted text at the cursor as a single undoable edit. Newlines
// never submit; CRLF/CR are normalized so terminals cannot double-space pasted
// lines, and bracketed-paste escapes are stripped if a terminal leaks them.
func (m *Model) paste(content string) {
	text := normalizePaste(content)
	if text == "" {
		return
	}
	before := m.snapshot()
	if m.area.HasSelection() {
		m.area.DeleteSelection()
	}
	m.area.InsertString(text)
	value := m.area.Value()
	if value == before.value {
		// A control-only paste (escape sequences, NULs) is filtered by the
		// textarea. It is not an edit: keep redo intact and do not add an
		// undo step that would restore the same text.
		return
	}
	m.area.SetHeight(m.area.Height())
	m.syncPromptValue(value)
	m.pushUndo(before)
	m.redo = nil
	m.lastKind = editNone
	m.keepBrowsing()
	m.refreshCompletion()
}

func normalizePaste(text string) string {
	if strings.Contains(text, "\r") {
		text = strings.ReplaceAll(text, "\r\n", "\n")
		text = strings.ReplaceAll(text, "\r", "\n")
	}
	text = strings.ReplaceAll(text, "\x1b[200~", "")
	text = strings.ReplaceAll(text, "\x1b[201~", "")
	return text
}
