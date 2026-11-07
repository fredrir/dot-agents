package input_test

// Large-draft load tests. LoadDraft restores value, cursor and height for
// multi-hundred-kilobyte drafts in time linear in the value. The old restore
// walked textarea rows one CursorUp at a time, and every step re-wrapped and
// hashed all preceding lines: 100 KiB took 2.15 s and 35.9M allocations.
// The allocation bounds below are far above the linear path but far below the
// quadratic one, so a regression of the old kind fails loudly.

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/input"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// largeDraftLine is long enough that a 1 MiB draft has fewer than the
// textarea's 10k logical line cap (values past it are truncated, which is a
// separate code path) and short enough that a 100 KiB draft is thousands of
// lines, which is what made the old row-by-row restore quadratic.
const largeDraftLine = "draft prose line with enough words to look like real composer input from a user who is writing a long message\n"

// largeDraftValue returns a draft of about size bytes made of whole lines.
func largeDraftValue(size int) string {
	var b strings.Builder
	b.Grow(size + len(largeDraftLine))
	for b.Len() < size {
		b.WriteString(largeDraftLine)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// saveDraft writes value and the saved cursor for key into a fresh directory.
func saveDraft(t *testing.T, value string, row, col int) string {
	t.Helper()
	dir := t.TempDir()
	m := newModel(t)
	m.SetDraftDir(dir)
	if err := m.SaveDraftValue("lead", value, row, col); err != nil {
		t.Fatalf("SaveDraftValue: %v", err)
	}
	return dir
}

// loadDraft loads key from dir into a fresh composer of the given width.
func loadDraft(t *testing.T, dir string, width int) *input.Model {
	t.Helper()
	m := input.New(theme.New(true))
	m.SetWidth(width)
	m.SetDraftDir(dir)
	if err := m.LoadDraft("lead"); err != nil {
		t.Fatalf("LoadDraft: %v", err)
	}
	return &m
}

func TestLoadDraftLargeRoundTrip(t *testing.T) {
	const width = 120
	cases := []struct {
		name string
		size int
	}{
		{name: "100KB", size: 100 * 1024},
		{name: "1MB", size: 1024 * 1024},
	}
	for _, tc := range cases {
		value := largeDraftValue(tc.size)
		lines := strings.Count(value, "\n") + 1
		if lines > 10000 {
			t.Fatalf("%s case has %d lines: past the textarea cap, the value is truncated", tc.name, lines)
		}
		lastLine := value[strings.LastIndexByte(value, '\n')+1:]
		positions := []struct {
			name     string
			row, col int
		}{
			{name: "Start", row: 0, col: 0},
			{name: "Middle", row: lines / 2, col: 7},
			{name: "LastLine", row: lines - 1, col: 3},
			{name: "ColumnPastEnd", row: 5, col: 500},
			{name: "RowPastEnd", row: 99999, col: 2},
		}
		for _, pos := range positions {
			t.Run(tc.name+"/"+pos.name, func(t *testing.T) {
				dir := saveDraft(t, value, pos.row, pos.col)
				m := loadDraft(t, dir, width)

				if got := m.Value(); got != value {
					t.Fatalf("value mismatch: got %d bytes, want %d", len(got), len(value))
				}
				wantRow := min(max(pos.row, 0), lines-1)
				line := value
				if wantRow > 0 {
					line = value[strings.IndexByte(value, '\n')+1:]
					for i := 1; i < wantRow; i++ {
						line = line[strings.IndexByte(line, '\n')+1:]
					}
				}
				if idx := strings.IndexByte(line, '\n'); idx >= 0 {
					line = line[:idx]
				}
				wantCol := min(max(pos.col, 0), utf8.RuneCountInString(line))
				if row, col := areaLineCol(m); row != wantRow || col != wantCol {
					t.Fatalf("cursor = %d,%d, want %d,%d", row, col, wantRow, wantCol)
				}
				// maxRows is 10, so a long draft clamps the textarea height.
				if got := m.Height(); got != min(lines, 10) {
					t.Fatalf("height = %d, want %d", got, min(lines, 10))
				}
				if m.Cursor() == nil {
					t.Fatal("cursor should be visible")
				}
				if m.CanUndo() || m.CanRedo() {
					t.Fatalf("undo/redo restored by load: %v/%v", m.CanUndo(), m.CanRedo())
				}
				if got := m.Value()[strings.LastIndexByte(m.Value(), '\n')+1:]; got != lastLine {
					t.Fatalf("last line = %q", got)
				}
			})
		}
	}
}

// TestLoadDraftLargeWrappedCursor checks the restore when the saved row wraps
// into several visual rows: the logical cursor must be exact, not merely
// "somewhere on the right line".
func TestLoadDraftLargeWrappedCursor(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 4000; i++ {
		if i == 2000 {
			b.WriteString(strings.Repeat("wrapped cursor target line ", 6))
		} else {
			b.WriteString(strings.Repeat("x", 300))
		}
		b.WriteByte('\n')
	}
	value := strings.TrimSuffix(b.String(), "\n")
	dir := saveDraft(t, value, 2000, 100)

	m := loadDraft(t, dir, 60)
	if m.Value() != value {
		t.Fatal("value mismatch")
	}
	if row, col := areaLineCol(m); row != 2000 || col != 100 {
		t.Fatalf("cursor = %d,%d, want 2000,100", row, col)
	}
	if got := m.Height(); got != 10 {
		t.Fatalf("height = %d, want 10", got)
	}
}

// TestLoadDraftLargeUnicode checks that columns count runes, not bytes, on both
// sides of the inserted value.
func TestLoadDraftLargeUnicode(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 2000; i++ {
		b.WriteString("línea con acentos y 日本語のテキスト 🙂🙂\n")
	}
	value := strings.TrimSuffix(b.String(), "\n")
	dir := saveDraft(t, value, 1000, 25)

	m := loadDraft(t, dir, 120)
	if m.Value() != value {
		t.Fatal("value mismatch")
	}
	if row, col := areaLineCol(m); row != 1000 || col != 25 {
		t.Fatalf("cursor = %d,%d, want 1000,25", row, col)
	}
}

// TestLoadDraftKeepsShellModeAndPrompt checks the composer decorations after a
// large restore: a leading '!' still selects shell mode and adds its header
// row.
func TestLoadDraftKeepsShellModeAndPrompt(t *testing.T) {
	value := "!" + largeDraftValue(100*1024)
	dir := saveDraft(t, value, 3, 0)

	m := loadDraft(t, dir, 120)
	if got := m.Mode(); got != input.ModeShell {
		t.Fatalf("mode = %v, want shell", got)
	}
	// Ten textarea rows plus the shell header row.
	if got := m.Height(); got != 11 {
		t.Fatalf("height = %d, want 11", got)
	}
}

// TestLoadDraftLargeNormalizesCRLF checks that a legacy CRLF draft is still
// normalized before the cursor is restored.
func TestLoadDraftLargeNormalizesCRLF(t *testing.T) {
	value := largeDraftValue(100 * 1024)
	lines := strings.Count(value, "\n") + 1
	crlf := strings.ReplaceAll(value, "\n", "\r\n")
	dir := saveDraft(t, crlf, 200, 4)

	m := loadDraft(t, dir, 120)
	if got := m.Value(); got != value {
		t.Fatalf("CRLF draft not normalized: %d bytes, want %d", len(got), len(value))
	}
	if row, col := areaLineCol(m); row != 200 || col != 4 {
		t.Fatalf("cursor = %d,%d, want 200,4", row, col)
	}
	if got := m.Height(); got != min(lines, 10) {
		t.Fatalf("height = %d, want %d", got, min(lines, 10))
	}
}

// TestLoadDraftLargeSanitizedValues covers the fallback path: tabs and control
// characters are rewritten by the textarea, so the cursor offsets computed from
// the file no longer line up. The value and the clamped cursor must still match
// what a plain SetValue would produce.
func TestLoadDraftLargeSanitizedValues(t *testing.T) {
	t.Run("Tab", func(t *testing.T) {
		dir := saveDraft(t, "a\tb\nc", 0, 3)
		m := loadDraft(t, dir, 60)
		if got := m.Value(); got != "a    b\nc" {
			t.Fatalf("value = %q", got)
		}
		if row, col := areaLineCol(m); row != 0 || col != 3 {
			t.Fatalf("cursor = %d,%d, want 0,3", row, col)
		}
	})

	t.Run("Control", func(t *testing.T) {
		dir := saveDraft(t, "a\x01b\uFFFdc\nd", 0, 2)
		m := loadDraft(t, dir, 60)
		if got := m.Value(); got != "abc\nd" {
			t.Fatalf("value = %q", got)
		}
		if row, col := areaLineCol(m); row != 0 || col != 2 {
			t.Fatalf("cursor = %d,%d, want 0,2", row, col)
		}
	})
}

// TestLoadDraftLargeBeyondLineCap pins the behavior for drafts past the
// textarea's 10k logical line cap: the first 10k lines survive (exactly as a
// plain SetValue keeps them) and the cursor is clamped into that range.
func TestLoadDraftLargeBeyondLineCap(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 12000; i++ {
		b.WriteString("line\n")
	}
	value := strings.TrimSuffix(b.String(), "\n")
	dir := saveDraft(t, value, 11000, 2)

	m := loadDraft(t, dir, 60)
	want := strings.Join(strings.Split(value, "\n")[:10000], "\n")
	if got := m.Value(); got != want {
		t.Fatalf("value has %d lines, want 10000", strings.Count(got, "\n")+1)
	}
	if row, col := areaLineCol(m); row != 9999 || col != 2 {
		t.Fatalf("cursor = %d,%d, want 9999,2", row, col)
	}
}

// TestLoadDraftLargeAllocations bounds the work done per load. The quadratic
// restore allocated ~36M objects for 100 KiB; the linear one (including the
// one-time view refresh that scrolls the caret into sight) allocates a few
// hundred thousand.
func TestLoadDraftLargeAllocations(t *testing.T) {
	cases := []struct {
		name  string
		size  int
		limit float64
	}{
		// The bounds are dominated by one styled render of the value: the
		// textarea only scrolls its view after its viewport content matches the
		// buffer, so restoring a cursor that is off-screen refreshes it once.
		// The quadratic restore allocated ~36M objects for 100 KiB, so the
		// linear path plus that render stays orders of magnitude below it.
		{name: "100KB", size: 100 * 1024, limit: 500_000},
		{name: "1MB", size: 1024 * 1024, limit: 5_000_000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			value := largeDraftValue(tc.size)
			dir := saveDraft(t, value, 200, 4)

			// A fresh composer per run keeps the cold path measured: the first
			// load into a small composer has to refresh the textarea viewport,
			// later loads of large values reuse it.
			allocs := testing.AllocsPerRun(3, func() {
				m := loadDraft(t, dir, 120)
				if m.Value() != value {
					t.Fatalf("draft did not round-trip")
				}
			})
			if allocs > tc.limit {
				t.Fatalf("%s load allocated %.0f objects, want <= %.0f", tc.name, allocs, tc.limit)
			}
			t.Logf("%s load: %.0f allocs", tc.name, allocs)
		})
	}
}

// TestLoadDraftLargeLatency guards the budget from the load profile: a draft
// that is only a few hundred kilobytes must not stall the recipient switch.
func TestLoadDraftLargeLatency(t *testing.T) {
	if raceEnabled {
		t.Skip("timing assertion is not meaningful under the race detector")
	}
	if testing.Short() {
		t.Skip("timing test")
	}
	cases := []struct {
		name  string
		size  int
		limit time.Duration
	}{
		{name: "100KB", size: 100 * 1024, limit: 50 * time.Millisecond},
		{name: "1MB", size: 1024 * 1024, limit: 500 * time.Millisecond},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			value := largeDraftValue(tc.size)
			dir := saveDraft(t, value, 200, 4)

			// Fresh composers measure the cold path, where the composer was
			// small before the switch and the view has to scroll to the cursor.
			best := time.Duration(1<<63 - 1)
			for i := 0; i < 3; i++ {
				m := input.New(theme.New(true))
				m.SetWidth(120)
				m.SetDraftDir(dir)
				start := time.Now()
				if err := m.LoadDraft("lead"); err != nil {
					t.Fatalf("LoadDraft: %v", err)
				}
				best = min(best, time.Since(start))
			}
			if best > tc.limit {
				t.Fatalf("%s load took %v, want <= %v", tc.name, best, tc.limit)
			}
			t.Logf("%s load: %v", tc.name, best)
		})
	}
}

// TestLoadDraftLargeUndoReset checks that loading a large draft still discards
// the undo history of the replaced value.
func TestLoadDraftLargeUndoReset(t *testing.T) {
	dir := saveDraft(t, largeDraftValue(100*1024), 200, 4)
	m := newModel(t)
	m.SetDraftDir(dir)
	typeText(t, m, "pending edit")
	if !m.CanUndo() {
		t.Fatal("typing should be undoable")
	}
	if err := m.LoadDraft("lead"); err != nil {
		t.Fatalf("LoadDraft: %v", err)
	}
	if m.CanUndo() || m.CanRedo() {
		t.Fatalf("undo/redo survived load: %v/%v", m.CanUndo(), m.CanRedo())
	}
}

// TestUndoLargeSnapshotRestoresCursor covers the same linear restore on the
// undo path: undoing a large edit used to walk rows exactly like LoadDraft.
func TestUndoLargeSnapshotRestoresCursor(t *testing.T) {
	m := newModel(t)
	m.SetWidth(120)
	value := largeDraftValue(100 * 1024)
	m.SetValue(value)
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"}) // one typed rune: the undo snapshot holds the value
	if !m.CanUndo() {
		t.Fatal("typing should be undoable")
	}
	if m.Value() == value {
		t.Fatal("typing did not change the value")
	}
	start := time.Now()
	if !m.Undo() {
		t.Fatal("Undo reported no change")
	}
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("undo of a 100 KiB value took %v", elapsed)
	}
	if got := m.Value(); got != value {
		t.Fatal("undo did not restore the value")
	}
	lines := strings.Count(value, "\n")
	if row, col := areaLineCol(m); row != lines || col != utf8.RuneCountInString(value[strings.LastIndexByte(value, '\n')+1:]) {
		t.Fatalf("cursor = %d,%d, want %d,%d", row, col, lines, utf8.RuneCountInString(value[strings.LastIndexByte(value, '\n')+1:]))
	}
}

// TestLoadDraftLongLastLineKeepsCursorVisible covers the last-line shortcut: a
// saved draft usually has its cursor near the end, so the restore inserts the
// value and only sets the column. When that last line wraps past the composer
// height, the view (scrolled to the end of the value by the insert) has to be
// repositioned or the cursor is drawn above the visible rows.
func TestLoadDraftLongLastLineKeepsCursorVisible(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 5; i++ {
		b.WriteString("short lead line\n")
	}
	lastLine := strings.Repeat("long wrapping tail text ", 400)
	b.WriteString(lastLine)
	value := b.String()
	// Cursor at the start of the long last line: far above the bottom of the
	// value, and above the viewport until it is repositioned.
	dir := saveDraft(t, value, 5, 0)

	m := loadDraft(t, dir, 60)
	if m.Value() != value {
		t.Fatal("value mismatch")
	}
	if row, col := areaLineCol(m); row != 5 || col != 0 {
		t.Fatalf("cursor = %d,%d, want 5,0", row, col)
	}
	cursor := m.Cursor()
	if cursor == nil {
		t.Fatal("cursor should be visible")
	}
	if cursor.Y < 0 || cursor.Y >= m.Height() {
		t.Fatalf("cursor row %d outside the %d visible rows", cursor.Y, m.Height())
	}
}

// TestLoadDraftCursorAlwaysOnScreen checks the restored cursor is inside the
// rendered composer for every saved position, including wrapped and clamped
// ones.
func TestLoadDraftCursorAlwaysOnScreen(t *testing.T) {
	value := largeDraftValue(100 * 1024)
	lines := strings.Count(value, "\n") + 1
	for _, row := range []int{0, 1, 200, lines / 2, lines - 2, lines - 1, lines + 50} {
		dir := saveDraft(t, value, row, 12)
		m := loadDraft(t, dir, 60)
		cursor := m.Cursor()
		if cursor == nil {
			t.Fatalf("row %d: no cursor", row)
		}
		if cursor.Y < 0 || cursor.Y >= m.Height() {
			t.Fatalf("row %d: cursor row %d outside %d visible rows", row, cursor.Y, m.Height())
		}
	}
}
