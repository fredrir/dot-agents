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
	hadSelection := m.area.HasSelection()
	if hadSelection {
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
	m.noteEditValue(value, before.row, hadSelection)
	m.refreshCompletion()
}

// Bracketed-paste markers are stripped from pasted text. They arrive when a
// terminal leaks the paste delimiters into the content.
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

// stripPasteMarkers removes "\x1b[200~" and "\x1b[201~" in one left-to-right
// pass. Deleting a marker can join its neighbours into a new one, so the tail
// is re-checked after every deletion. The result contains neither marker and
// equals the fixed point of repeated ReplaceAll removal, but stays linear even
// for adversarially nested input.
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
