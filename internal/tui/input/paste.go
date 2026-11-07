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
	m.area.SetHeight(m.area.Height())
	m.syncPrompt()
	m.pushUndo(before)
	m.redo = nil
	m.lastKind = editNone
	m.recall, m.draft = -1, ""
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
