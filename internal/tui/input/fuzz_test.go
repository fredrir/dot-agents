package input

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func fuzzDraftSeeds() []string {
	return []string{
		"",
		"lead",
		"agent-1",
		"a/b",
		"a b",
		"a_b",
		"..",
		".",
		"../etc/passwd",
		`..\..\windows\system32`,
		"/absolute/path",
		" name with spaces ",
		".hidden",
		"trailing.",
		"a..b",
		"café 世界 🚀",
		"👩\u200d💻",
		"\x00\x01\x1b[31m",
		strings.Repeat("x", 128),
		strings.Repeat("é", 128),
	}
}

func FuzzDraftName(f *testing.F) {
	for _, seed := range fuzzDraftSeeds() {
		f.Add(seed, "other")
	}
	f.Fuzz(func(t *testing.T, key, other string) {
		name := draftName(key)
		if name == "" {
			t.Fatalf("draftName(%q) is empty", key)
		}
		if !strings.HasSuffix(name, ".json") {
			t.Fatalf("draftName(%q) = %q, want .json suffix", key, name)
		}
		if filepath.Base(name) != name || filepath.Clean(name) != name {
			t.Fatalf("draftName(%q) = %q is not a clean base name", key, name)
		}
		if strings.ContainsAny(name, `/\`) {
			t.Fatalf("draftName(%q) = %q contains a path separator", key, name)
		}
		if strings.ContainsRune(name, 0) {
			t.Fatalf("draftName(%q) = %q contains NUL", key, name)
		}
		if name == "." || name == ".." || strings.HasPrefix(name, ".") {
			t.Fatalf("draftName(%q) = %q is a dot entry", key, name)
		}
		if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
			t.Fatalf("draftName(%q) = %q ends with a dot or space", key, name)
		}
		if strings.ContainsAny(name, " \t\r\n") {
			t.Fatalf("draftName(%q) = %q contains whitespace", key, name)
		}
		if !utf8.ValidString(name) {
			t.Fatalf("draftName(%q) is not valid UTF-8: %q", key, name)
		}
		limit := draftPrefixRunes + 1 + 2*draftHashBytes + len(".json")
		if len(name) > limit {
			t.Fatalf("draftName(%q) is %d bytes, want at most %d", key, len(name), limit)
		}
		for i := 0; i < len(name); i++ {
			if name[i] < 0x20 || name[i] >= 0x7f {
				t.Fatalf("draftName(%q) = %q has a non-ASCII or control byte", key, name)
			}
		}

		// The readable prefix is conservative and cannot be a dot entry.
		prefix := draftPrefix(key)
		if len([]rune(prefix)) > draftPrefixRunes {
			t.Fatalf("draftPrefix(%q) = %q is too long", key, prefix)
		}
		if strings.HasPrefix(prefix, ".") || strings.HasSuffix(prefix, ".") {
			t.Fatalf("draftPrefix(%q) = %q has an edge dot", key, prefix)
		}
		if strings.ContainsAny(prefix, `/\`) {
			t.Fatalf("draftPrefix(%q) = %q contains a separator", key, prefix)
		}
		for _, r := range prefix {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
			default:
				t.Fatalf("draftPrefix(%q) = %q contains %q", key, prefix, r)
			}
		}

		// The hash covers the full key, so distinct keys must not collide.
		if name == draftName(other) && key != other {
			t.Fatalf("draftName collision between %q and %q: %q", key, other, name)
		}
		if again := draftName(key); again != name {
			t.Fatalf("draftName is not deterministic for %q", key)
		}
	})
}

func FuzzNormalizePaste(f *testing.F) {
	seeds := []string{
		"",
		"hello",
		"line one\nline two",
		"line one\r\nline two",
		"line one\rline two",
		"\r\n\r",
		"\x1b[200~pasted\ncontent\x1b[201~",
		"\x1b[200~\x1b[201~",
		"\x1b[200~unterminated",
		"\x1b[201~stray end",
		"a\r\nb\rc\nd",
		"café 世界 🚀",
		"\x00\x01\x1b[31m",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		out := normalizePaste(text)
		if strings.ContainsRune(out, '\r') {
			t.Fatalf("normalizePaste kept CR: %q -> %q", text, out)
		}
		if strings.Contains(out, "\x1b[200~") || strings.Contains(out, "\x1b[201~") {
			t.Fatalf("normalizePaste kept bracketed-paste markers: %q -> %q", text, out)
		}
		if again := normalizePaste(out); again != out {
			t.Fatalf("normalizePaste is not idempotent: %q -> %q -> %q", text, out, again)
		}

		// The transformation is exactly CRLF/CR -> LF plus removal of every
		// bracketed-paste marker. Removing one marker can join the surrounding
		// text into another marker, so the expected value is the fixed point.
		want := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
		for {
			next := strings.ReplaceAll(strings.ReplaceAll(want, "\x1b[200~", ""), "\x1b[201~", "")
			if next == want {
				break
			}
			want = next
		}
		if out != want {
			t.Fatalf("normalizePaste(%q) = %q, want %q", text, out, want)
		}

		// Only carriage returns may create newlines; markers contain none.
		crlf := strings.Count(text, "\r\n")
		cr := strings.Count(text, "\r") - crlf
		if got, want := strings.Count(out, "\n"), strings.Count(text, "\n")+cr; got != want {
			t.Fatalf("normalizePaste(%q) has %d newlines, want %d", text, got, want)
		}
	})
}

func FuzzPasteUndo(f *testing.F) {
	seeds := []string{
		"",
		"hello",
		"line one\r\nline two",
		"\x1b[200~pasted\ncontent\x1b[201~",
		"\x1b[200~\x1b[201~",
		"\x01\x02\x00\x1b",
		"x\n\ny\n",
		strings.Repeat("ab\n", 32),
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		m := New(theme.New(true))
		m.SetWidth(60)
		if m.Value() != "" || m.CanUndo() || m.CanRedo() {
			t.Fatalf("new model has state: value=%q undo=%v redo=%v", m.Value(), m.CanUndo(), m.CanRedo())
		}

		m.paste(text)
		after := m.Value()
		if strings.ContainsRune(after, '\r') {
			t.Fatalf("paste kept CR: %q", after)
		}
		if strings.Contains(after, "\x1b[200~") || strings.Contains(after, "\x1b[201~") {
			t.Fatalf("paste kept bracketed-paste markers: %q", after)
		}
		fuzzCheckComposerCursor(t, &m, after)

		if after == "" {
			// Empty, control-only and marker-only pastes are not edits: they
			// must not push an undo step or clear redo.
			if m.CanUndo() || m.CanRedo() {
				t.Fatalf("no-op paste changed undo/redo: undo=%v redo=%v", m.CanUndo(), m.CanRedo())
			}
			if m.Undo() {
				t.Fatal("no-op paste produced an undo step")
			}
			return
		}

		if !m.CanUndo() {
			t.Fatalf("paste %q did not push undo", text)
		}
		if m.CanRedo() {
			t.Fatalf("paste %q left a redo entry", text)
		}
		if !m.Undo() {
			t.Fatal("undo after paste failed")
		}
		if m.Value() != "" {
			t.Fatalf("undo = %q, want the empty pre-paste value", m.Value())
		}
		fuzzCheckComposerCursor(t, &m, m.Value())
		if m.CanUndo() {
			t.Fatal("undo stack is not empty after undoing the only edit")
		}
		if !m.CanRedo() {
			t.Fatal("redo stack is empty after undo")
		}

		if !m.Redo() {
			t.Fatal("redo after undo failed")
		}
		if m.Value() != after {
			t.Fatalf("redo = %q, want %q", m.Value(), after)
		}
		if !m.CanUndo() || m.CanRedo() {
			t.Fatalf("redo left unbalanced stacks: undo=%v redo=%v", m.CanUndo(), m.CanRedo())
		}
		fuzzCheckComposerCursor(t, &m, after)

		if !m.Undo() || m.Value() != "" {
			t.Fatalf("second undo = %q, want empty", m.Value())
		}
		if m.CanUndo() || !m.CanRedo() {
			t.Fatalf("second undo left unbalanced stacks: undo=%v redo=%v", m.CanUndo(), m.CanRedo())
		}
	})
}

func fuzzCheckComposerCursor(t *testing.T, m *Model, value string) {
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
