package input

import (
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

const (
	maxUndoEntries = 200
	maxUndoBytes   = 256 * 1024
	coalesceWindow = 750 * time.Millisecond
)

type editKind int

const (
	editNone editKind = iota
	kindTyping
	kindDelete
	kindNewline
	kindPaste
	kindRecall
	kindExternal
)

// snapshot is one undo step: the full value plus the logical cursor position.
// Values are immutable Go strings, so keeping a reference is cheap; the byte
// budget still bounds memory because every distinct edit creates a new value.
type snapshot struct {
	value string
	row   int
	col   int
}

func (s snapshot) size() int { return len(s.value) + 16 }

func (m *Model) snapshot() snapshot {
	return snapshot{value: m.area.Value(), row: m.area.Line(), col: m.area.Column()}
}

// editKindFor classifies a message for undo coalescing.
func editKindFor(msg tea.Msg) editKind {
	press, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return editNone
	}
	switch press.Keystroke() {
	case "shift+enter", "alt+enter", "ctrl+j":
		return kindNewline
	case "backspace", "ctrl+h", "delete", "ctrl+w", "alt+backspace", "ctrl+backspace",
		"alt+delete", "alt+d", "ctrl+delete", "ctrl+u", "ctrl+k":
		return kindDelete
	}
	// Plain printable input (shift is allowed; the others are commands).
	if press.Text != "" && press.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper|tea.ModHyper|tea.ModMeta) == 0 {
		// A paste that arrives as one key message is still a single edit.
		if utf8.RuneCountInString(press.Text) > 8 || strings.Contains(press.Text, "\n") {
			return kindPaste
		}
		return kindTyping
	}
	return editNone
}

// recordEdit pushes before onto the undo stack unless the edit should coalesce
// with the previous typing/deletion run.
func (m *Model) recordEdit(before snapshot, kind editKind) {
	now := time.Now()
	coalesce := (kind == kindTyping || kind == kindDelete) &&
		kind == m.lastKind && now.Sub(m.lastEdit) < coalesceWindow
	if !coalesce {
		m.pushUndo(before)
	}
	m.lastKind, m.lastEdit = kind, now
	m.redo = nil
}

// pushUndo adds a step, dropping the oldest entries past the count/byte cap.
func (m *Model) pushUndo(s snapshot) {
	size := s.size()
	if size > maxUndoBytes {
		// A single edit larger than the entire budget is not retained. Earlier
		// steps stay available; a huge paste is the only realistic case.
		return
	}
	m.undo = append(m.undo, s)
	m.undoBytes += size
	for len(m.undo) > 1 && (len(m.undo) > maxUndoEntries || m.undoBytes > maxUndoBytes) {
		m.undoBytes -= m.undo[0].size()
		m.undo = m.undo[1:]
	}
}

// Undo restores the previous snapshot. It reports whether anything changed.
func (m *Model) Undo() bool {
	if len(m.undo) == 0 {
		return false
	}
	last := len(m.undo) - 1
	s := m.undo[last]
	m.undo = m.undo[:last]
	m.undoBytes -= s.size()
	m.redo = append(m.redo, m.snapshot())
	m.applySnapshot(s)
	return true
}

// Redo reapplies a snapshot undone by Undo.
func (m *Model) Redo() bool {
	if len(m.redo) == 0 {
		return false
	}
	last := len(m.redo) - 1
	s := m.redo[last]
	m.redo = m.redo[:last]
	m.pushUndo(m.snapshot())
	m.applySnapshot(s)
	return true
}

// CanUndo and CanRedo let the app render undo affordances.
func (m *Model) CanUndo() bool { return len(m.undo) > 0 }
func (m *Model) CanRedo() bool { return len(m.redo) > 0 }

func (m *Model) applySnapshot(s snapshot) {
	m.area.SetValue(s.value)
	m.area.MoveToEnd()
	m.syncPrompt()
	m.setCursor(s.row, s.col)
	m.area.ClearSelection()
	m.recall, m.draft = -1, ""
	m.comp = completionState{}
	m.lastKind = editNone
}

func (m *Model) resetUndo() {
	m.undo, m.redo = nil, nil
	m.undoBytes = 0
	m.lastKind = editNone
}

// setCursor restores a logical (row, col) position. The textarea has no public
// setter, so we briefly widen it to one visual row per logical line and use
// its PositionAt-based selection API to reach the row, then set the column.
func (m *Model) setCursor(row, col int) {
	lines := strings.Split(m.area.Value(), "\n")
	if len(lines) == 0 {
		return
	}
	row = clamp(row, 0, len(lines)-1)
	col = clamp(col, 0, utf8.RuneCountInString(lines[row]))

	m.area.MoveToBegin()
	maxWidth := m.area.MaxWidth
	m.area.MaxWidth = 0
	m.area.SetWidth(1 << 20)
	m.area.BeginSelection(0, row)
	m.area.EndSelection()
	m.area.SetCursorColumn(col)
	m.area.MaxWidth = maxWidth
	m.SetWidth(m.width)
	m.area.SetHeight(m.area.Height())
}

// setCursorOffset restores the cursor from a rune offset into the value.
func (m *Model) setCursorOffset(offset int) {
	offset = clamp(offset, 0, utf8.RuneCountInString(m.area.Value()))
	row, col := 0, 0
	for _, r := range m.area.Value() {
		if offset == 0 {
			break
		}
		if r == '\n' {
			row, col = row+1, 0
		} else {
			col++
		}
		offset--
	}
	m.setCursor(row, col)
}

func (m *Model) cursorOffset() int {
	row, col := m.area.Line(), m.area.Column()
	lines := strings.Split(m.area.Value(), "\n")
	offset := 0
	for i := 0; i < row && i < len(lines); i++ {
		offset += utf8.RuneCountInString(lines[i]) + 1
	}
	return offset + col
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
