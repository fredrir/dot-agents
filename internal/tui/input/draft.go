package input

import (
	"crypto/sha256"
	"encoding/hex"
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

// draftFile is the on-disk JSON shape. One file per key, named by draftName:
// a readable sanitized prefix plus a hash of the full key.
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
// A missing draft is not an error and leaves the composer untouched. Line
// endings are normalized and the stored cursor is always restored, including
// (0, 0).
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
	// setAreaValueCursor normalizes CRLF/CR so a hand-written or legacy draft
	// cannot smuggle carriage returns into the textarea, and restores the
	// saved cursor in one pass instead of walking the value row by row.
	m.setAreaValueCursor(draft.Value, draft.Row, draft.Col)
	m.resetUndo()
	m.resetBrowsing()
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
	return m.SaveDraftValue(m.draftKey, m.area.Value(), m.area.Line(), m.area.Column())
}

// SaveDraftValue persists value and its cursor for key without reading or
// mutating the composer. key must be passed explicitly when saving a recipient
// other than the current one; an empty key falls back to the current draft
// key. The method is safe to call on a copied Model because it only reads the
// configured draft directory.
func (m *Model) SaveDraftValue(key, value string, row, col int) error {
	path, err := m.draftPathFor(key)
	if err != nil {
		return err
	}
	draft := draftFile{
		Value:   value,
		Row:     row,
		Col:     col,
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
	return m.draftPathFor(m.draftKey)
}

// draftPathFor resolves the file for key without changing the current key.
func (m *Model) draftPathFor(key string) (string, error) {
	if m.draftDir == "" {
		return "", ErrDraftDir
	}
	if key == "" {
		return "", ErrDraftKey
	}
	return filepath.Join(m.draftDir, draftName(key)), nil
}

const (
	// draftPrefixRunes bounds the readable part of a draft file name. Together
	// with the 12 hex hash characters and ".json" the name stays far below
	// common 255-byte file name limits, even for emoji-only keys.
	draftPrefixRunes = 32
	// draftHashBytes keeps the name short while making collisions between
	// distinct keys (for example "a/b", "a_b" and "a b") vanishingly rare.
	draftHashBytes = 6
)

// draftName turns a key into an injective, filesystem-safe file name: a
// readable sanitized prefix plus a hash of the FULL key. Sanitizing alone is
// not enough because "a/b", "a_b" and "a b" all become "a_b"; the hash keeps
// every key distinct. The result contains no path separators, cannot be "..",
// never starts with a dot and never ends with a dot or space, so it is safe on
// Windows as well as POSIX filesystems.
func draftName(key string) string {
	sum := sha256.Sum256([]byte(key))
	hash := hex.EncodeToString(sum[:draftHashBytes])
	prefix := draftPrefix(key)
	if prefix == "" {
		prefix = "draft"
	}
	return prefix + "-" + hash + ".json"
}

// draftPrefix reduces key to at most draftPrefixRunes readable characters.
// Anything outside the conservative ASCII set becomes '_' (including Unicode
// and path separators). Leading and trailing dots are trimmed so the file is
// visible and cannot be a dot entry.
func draftPrefix(key string) string {
	var b strings.Builder
	written := 0
	for _, r := range key {
		if written >= draftPrefixRunes {
			break
		}
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
		written++
	}
	return strings.Trim(b.String(), ".")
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
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
