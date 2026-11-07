package input

import "strings"

func (m *Model) paste(content string) {
	text := normalizePaste(content)
	if text == "" {
		return
	}
	before := m.snapshot()
	hadSelection := m.area.HasSelection()
	if hadSelection {
		m.area.DeleteSelection()
	}
	m.area.InsertString(text)
	value := m.area.Value()
	if value == before.value {
		return
	}
	m.area.SetHeight(m.area.Height())
	m.syncPromptValue(value)
	m.pushUndo(before)
	m.redo = nil
	m.lastKind = editNone
	m.keepBrowsing()
	m.noteEditValue(value, before.row, hadSelection)
	m.refreshCompletion()
}

const (
	pasteMarkerPrefix = "\x1b[20"
	pasteMarkerLength = 6
)

func normalizePaste(text string) string {
	if strings.Contains(text, "\r") {
		text = strings.ReplaceAll(text, "\r\n", "\n")
		text = strings.ReplaceAll(text, "\r", "\n")
	}
	return stripPasteMarkers(text)
}

func stripPasteMarkers(text string) string {
	if !strings.Contains(text, pasteMarkerPrefix) {
		return text
	}
	out := make([]byte, 0, len(text))
	for i := 0; i < len(text); i++ {
		out = append(out, text[i])
		for len(out) >= pasteMarkerLength && out[len(out)-pasteMarkerLength] == '\x1b' &&
			out[len(out)-5] == '[' && out[len(out)-4] == '2' && out[len(out)-3] == '0' &&
			(out[len(out)-2] == '0' || out[len(out)-2] == '1') && out[len(out)-1] == '~' {
			out = out[:len(out)-pasteMarkerLength]
		}
	}
	return string(out)
}
