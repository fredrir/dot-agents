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
	ErrDraftDir = errors.New("input: draft directory not set")
	ErrDraftKey = errors.New("input: draft key not set")
)

type draftFile struct {
	Value   string    `json:"value"`
	Row     int       `json:"row"`
	Col     int       `json:"col"`
	Updated time.Time `json:"updated"`
}

func (m *Model) SetDraftDir(dir string) {
	if dir == "" {
		m.draftDir = ""
		return
	}
	m.draftDir = filepath.Clean(dir)
}

func (m *Model) DraftDir() string { return m.draftDir }

func (m *Model) SetDraftKey(key string) { m.draftKey = key }

func (m *Model) DraftKey() string { return m.draftKey }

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
	m.setAreaValueCursor(draft.Value, draft.Row, draft.Col)
	m.resetUndo()
	m.resetBrowsing()
	m.comp = completionState{}
	return nil
}

func (m *Model) SaveDraft(key string) error {
	if key != "" {
		m.draftKey = key
	}
	return m.SaveDraftValue(m.draftKey, m.area.Value(), m.area.Line(), m.area.Column())
}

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
	draftPrefixRunes = 32
	draftHashBytes = 6
)

func draftName(key string) string {
	sum := sha256.Sum256([]byte(key))
	hash := hex.EncodeToString(sum[:draftHashBytes])
	prefix := draftPrefix(key)
	if prefix == "" {
		prefix = "draft"
	}
	return prefix + "-" + hash + ".json"
}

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
