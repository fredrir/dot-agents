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

type snapshot struct {
	value string
	row   int
	col   int
}

func (s snapshot) size() int { return len(s.value) + 16 }

func (s snapshot) budgetSize() int {
	if s.size() > maxUndoBytes {
		return 0
	}
	return s.size()
}

func (m *Model) snapshot() snapshot {
	return snapshot{value: m.area.Value(), row: m.area.Line(), col: m.area.Column()}
}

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
	case "alt+c", "alt+l", "alt+u", "ctrl+t":
		return kindExternal
	}
	if press.Text != "" && press.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper|tea.ModHyper|tea.ModMeta) == 0 {
		if utf8.RuneCountInString(press.Text) > 8 || strings.Contains(press.Text, "\n") {
			return kindPaste
		}
		return kindTyping
	}
	return editNone
}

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

func (m *Model) pushUndo(s snapshot) {
	size := s.budgetSize()
	if s.size() > maxUndoBytes {
		kept := m.undo[:0]
		for _, old := range m.undo {
			if old.size() > maxUndoBytes {
				m.undoBytes -= old.budgetSize()
				continue
			}
			kept = append(kept, old)
		}
		m.undo = kept
	}
	m.undo = append(m.undo, s)
	m.undoBytes += size
	for len(m.undo) > 1 && (len(m.undo) > maxUndoEntries || m.undoBytes > maxUndoBytes) {
		m.undoBytes -= m.undo[0].budgetSize()
		m.undo = m.undo[1:]
	}
}

func (m *Model) Undo() bool {
	if len(m.undo) == 0 {
		return false
	}
	last := len(m.undo) - 1
	s := m.undo[last]
	m.undo = m.undo[:last]
	m.undoBytes -= s.budgetSize()
	m.redo = append(m.redo, m.snapshot())
	m.applySnapshot(s)
	return true
}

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

func (m *Model) CanUndo() bool { return len(m.undo) > 0 }
func (m *Model) CanRedo() bool { return len(m.redo) > 0 }

func (m *Model) applySnapshot(s snapshot) {
	m.setAreaValueCursor(s.value, s.row, s.col)
	m.area.ClearSelection()
	m.keepBrowsing()
	m.comp = completionState{}
	m.invalidateLine()
	m.lastKind = editNone
}

func (m *Model) resetUndo() {
	m.undo, m.redo = nil, nil
	m.undoBytes = 0
	m.lastKind = editNone
}

func (m *Model) setCursor(row, col int) {
	lines := strings.Split(m.area.Value(), "\n")
	if len(lines) == 0 {
		return
	}
	row = clamp(row, 0, len(lines)-1)
	col = clamp(col, 0, utf8.RuneCountInString(lines[row]))
	m.setCursorRowColumn(row, col)
}

func (m *Model) setCursorRowColumn(row, col int) {
	for m.area.Line() < row {
		m.area.CursorDown()
	}
	for m.area.Line() > row {
		m.area.CursorUp()
	}
	m.area.SetCursorColumn(col)
	m.area.SetHeight(m.area.Height())
}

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

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
