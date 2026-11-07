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

// budgetSize is the amount an entry counts against maxUndoBytes. Oversized
// snapshots are retained outside the budget (at most one of them).
func (s snapshot) budgetSize() int {
	if s.size() > maxUndoBytes {
		return 0
	}
	return s.size()
}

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
		// alt+enter is queue in the app; it still classifies as a newline here
		// so undo coalescing matches the composer's InsertNewline fallback.
		return kindNewline
	case "backspace", "ctrl+h", "delete", "ctrl+w", "alt+backspace", "ctrl+backspace",
		"alt+delete", "alt+d", "ctrl+delete", "ctrl+u", "ctrl+k":
		return kindDelete
	case "alt+c", "alt+l", "alt+u", "ctrl+t":
		// Word case changes and transposition replace text in place; they
		// are discrete edits, not part of a typing run.
		return kindExternal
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
//
// A snapshot larger than the whole budget (a paste over 256 KiB is the
// realistic case) is still kept as the newest step but does not count against
// the byte budget, and older oversized steps are dropped. Without this, typing
// after a huge paste would have no undo step (it would be skipped), so Undo
// would jump straight back to the empty pre-paste value and the paste could
// never be recovered.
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

// Undo restores the previous snapshot. It reports whether anything changed.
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
	// setAreaValueCursor restores value and cursor in one pass; the previous
	// SetValue + MoveToEnd + setCursor sequence walked a row at a time, which
	// made undoing a large paste quadratic.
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

// setCursor restores a logical (row, col) position. The textarea has no
// public logical cursor setter, so the row is reached with its own CursorUp /
// CursorDown movement and the column with SetCursorColumn. Every movement
// step repositions the view, which re-counts every visual row before the
// cursor, so this is O(rows^2) in the worst case: callers restoring a whole
// value together with its cursor use setAreaValueCursor instead, which never
// walks rows.
//
// Earlier code briefly widened the textarea to 1<<20 cells and used
// PositionAt-based selection to jump rows. That made textarea.wrap call
// uniseg.StringWidth on a growing word for every rune of an unbroken line,
// which is quadratic: undoing a 300 KiB single-line paste took minutes. The
// movement loop is linear in visual rows and, crucially, is skipped entirely
// when the target row is already current (the common same-line undo case).
func (m *Model) setCursor(row, col int) {
	lines := strings.Split(m.area.Value(), "\n")
	if len(lines) == 0 {
		return
	}
	row = clamp(row, 0, len(lines)-1)
	col = clamp(col, 0, utf8.RuneCountInString(lines[row]))
	m.setCursorRowColumn(row, col)
}

// setCursorRowColumn places the cursor at a logical position the caller has
// already validated, without splitting the value first. Completion uses it
// after replacing a token on a known line.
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

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
