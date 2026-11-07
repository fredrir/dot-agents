package input_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/fredrir/dot-agents/internal/tui/input"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func FuzzSetValue(f *testing.F) {
	seeds := []string{
		"",
		"hello",
		"line one\nline two",
		"line one\r\nline two",
		"line one\rline two",
		"\x1b[200~pasted\ncontent\x1b[201~",
		// A single removal pass turns the inner marker removal into a fresh
		// marker; normalization must iterate to the fixed point.
		"\x1b[20\x1b[200~0~",
		"a\x1b[20\x1b[200~0~b",
		"\x1b[2\x1b[201~01~",
		"\x1b[20\x1b[20\x1b[200~0~0~",
		"\x1b[20\x1b[200~0~\n\x1b[2\x1b[201~01~",
		"\x1b[31mred\x1b[0m",
		"café 世界 🚀",
		"👩\u200d💻",
		"a\u202eb\u200bc",
		"\x00\x01\x1b",
		strings.Repeat("x\n", 40),
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		m := input.New(theme.New(true))
		m.SetWidth(60)
		m.SetValue(text)

		value := m.Value()
		if strings.ContainsRune(value, '\r') {
			t.Fatalf("SetValue kept CR: %q -> %q", text, value)
		}
		if strings.Contains(value, "\x1b[200~") || strings.Contains(value, "\x1b[201~") {
			t.Fatalf("SetValue kept bracketed-paste markers: %q -> %q", text, value)
		}
		if m.CanUndo() || m.CanRedo() {
			t.Fatalf("SetValue left undo/redo state: undo=%v redo=%v", m.CanUndo(), m.CanRedo())
		}
		// The textarea is capped at 10 rows, plus an optional shell/queued
		// header line. Only the lower bound is a real contract here.
		if height := m.Height(); height < 1 {
			t.Fatalf("height %d is not positive for %q", height, value)
		}
		if cursor := m.Cursor(); cursor == nil {
			t.Fatalf("SetValue(%q) left the composer without a cursor", text)
		}
		fuzzInputCursor(t, &m, value)

		// SetValue is idempotent on the value it produced and always resets
		// undo for programmatic replacement.
		m.SetValue(value)
		if m.Value() != value {
			t.Fatalf("SetValue is not idempotent: %q -> %q", value, m.Value())
		}
		if m.CanUndo() || m.CanRedo() {
			t.Fatalf("second SetValue left undo/redo state: undo=%v redo=%v", m.CanUndo(), m.CanRedo())
		}
		fuzzInputCursor(t, &m, m.Value())
		if view := m.View(); view == "" && value != "" {
			t.Fatalf("View is empty for a non-empty value %q", value)
		}
	})
}

func fuzzInputCursor(t *testing.T, m *input.Model, value string) {
	t.Helper()
	lines := strings.Split(value, "\n")
	row, col := m.Line(), m.Column()
	if row < 0 || row >= len(lines) {
		t.Fatalf("cursor row %d outside %d lines for %q", row, len(lines), value)
	}
	if col < 0 || col > utf8.RuneCountInString(lines[row]) {
		t.Fatalf("cursor column %d outside line %q", col, lines[row])
	}
}

// FuzzLoadDraft checks that restoring a saved value and cursor can never leave
// the composer out of bounds, whatever the draft file holds. The cursor is
// clamped, not trusted: drafts are plain JSON on disk and may be hand-written.
func FuzzLoadDraft(f *testing.F) {
	type seed struct {
		text     string
		row, col int
	}
	seeds := []seed{
		{text: "", row: 0, col: 0},
		{text: "hello", row: 0, col: 0},
		{text: "hello", row: 0, col: 99},
		{text: "one\ntwo\nthree", row: 1, col: 2},
		{text: "one\n", row: 1, col: 0},
		{text: "one\r\ntwo", row: 1, col: 1},
		{text: "one\r\n\r\ntwo\r", row: 2, col: 0},
		{text: "a\tb\nc", row: 0, col: 2},
		{text: "a\x01b\ufffdc", row: 0, col: 1},
		{text: "café 世界 🚀\n🙂", row: 1, col: 2},
		{text: strings.Repeat("line\n", 40), row: 40, col: 0},
		{text: "x", row: 99999, col: 99999},
		{text: "x", row: -5, col: -5},
	}
	for _, s := range seeds {
		f.Add(s.text, s.row, s.col)
	}
	f.Fuzz(func(t *testing.T, text string, row, col int) {
		dir := t.TempDir()
		writer := input.New(theme.New(true))
		writer.SetDraftDir(dir)
		if err := writer.SaveDraftValue("lead", text, row, col); err != nil {
			t.Skipf("draft not writable: %v", err)
		}

		m := input.New(theme.New(true))
		m.SetWidth(60)
		m.SetDraftDir(dir)
		if err := m.LoadDraft("lead"); err != nil {
			t.Skipf("draft not readable: %v", err)
		}

		value := m.Value()
		if strings.ContainsRune(value, '\r') {
			t.Fatalf("LoadDraft kept CR: %q -> %q", text, value)
		}
		if height := m.Height(); height < 1 {
			t.Fatalf("height %d is not positive for %q", height, value)
		}
		if m.Cursor() == nil {
			t.Fatalf("LoadDraft(%q) left the composer without a cursor", text)
		}
		if m.CanUndo() || m.CanRedo() {
			t.Fatalf("LoadDraft left undo/redo state: undo=%v redo=%v", m.CanUndo(), m.CanRedo())
		}
		fuzzInputCursor(t, &m, value)
	})
}
