package input

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	// ErrDraftDir is returned by SaveDraft when SetDraftDir was not called.
	ErrDraftDir = errors.New("input: draft directory not set")
	// ErrDraftKey is returned when no draft key is available.
	ErrDraftKey = errors.New("input: draft key not set")
)

// draftFile is the on-disk JSON shape. One file per key:
//
//	<dir>/<key>.json
//
// Files are written atomically (temp file + rename) with mode 0600.
type draftFile struct {
	Value   string    `json:"value"`
	Row     int       `json:"row"`
	Col     int       `json:"col"`
	Updated time.Time `json:"updated"`
}

// SetDraftDir enables per-key draft persistence under dir. An empty dir
// disables persistence.
func (m *Model) SetDraftDir(dir string) {
	if dir == "" {
		m.draftDir = ""
		return
	}
	m.draftDir = filepath.Clean(dir)
}

// DraftDir reports the configured draft directory.
func (m *Model) DraftDir() string { return m.draftDir }

// SetDraftKey selects the current draft slot (normally the recipient/agent
// name). Switching keys alone does not read or write files; the app calls
// LoadDraft/SaveDraft around recipient switches.
func (m *Model) SetDraftKey(key string) { m.draftKey = key }

// DraftKey reports the current draft slot.
func (m *Model) DraftKey() string { return m.draftKey }

// LoadDraft restores the draft for key (or the current key when key is empty).
// A missing draft is not an error and leaves the composer untouched.
func (m *Model) LoadDraft(key string) error {
	if key != "" {
		m.draftKey = key
	}
	path, err := m.draftPath()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var draft draftFile
	if err := json.Unmarshal(data, &draft); err != nil {
		return err
	}
	m.area.SetValue(draft.Value)
	m.area.MoveToEnd()
	m.syncPrompt()
	if draft.Row != 0 || draft.Col != 0 {
		m.setCursor(draft.Row, draft.Col)
	}
	m.resetUndo()
	m.recall, m.draft = -1, ""
	m.comp = completionState{}
	return nil
}

// SaveDraft atomically persists the current value and cursor for key (or the
// current key when key is empty). The app may call this on switches and/or on
// a debounce while typing.
func (m *Model) SaveDraft(key string) error {
	if key != "" {
		m.draftKey = key
	}
	path, err := m.draftPath()
	if err != nil {
		return err
	}
	draft := draftFile{
		Value:   m.area.Value(),
		Row:     m.area.Line(),
		Col:     m.area.Column(),
		Updated: time.Now().UTC(),
	}
	data, err := json.Marshal(draft)
	if err != nil {
		return err
	}
	return writeDraft(path, data)
}

// ClearDraft removes the persisted draft for key (or the current key). Reset
// never calls this: a draft is only lost when ClearDraft is explicit.
func (m *Model) ClearDraft(key string) error {
	if key != "" {
		m.draftKey = key
	}
	path, err := m.draftPath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (m *Model) draftPath() (string, error) {
	if m.draftDir == "" {
		return "", ErrDraftDir
	}
	if m.draftKey == "" {
		return "", ErrDraftKey
	}
	return filepath.Join(m.draftDir, draftName(m.draftKey)), nil
}

// draftName turns a key into a safe file name while keeping common agent names
// readable. Path separators and other unsafe runes become underscores.
func draftName(key string) string {
	var b strings.Builder
	for _, r := range key {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	name := strings.Trim(b.String(), ".")
	if name == "" || name == "_" {
		name = "default"
	}
	return name + ".json"
}

// writeDraft writes data atomically with 0600 permissions.
func writeDraft(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".draft-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
