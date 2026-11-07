package app

// Phase C: global prompt history.
//
// Submitted prompts are appended to input's in-memory history (which powers
// the history picker and search) and to a small JSON file under Layout.Home so
// they survive restarts. Writes happen once per successful submit, are atomic
// and 0600, and keep the newest entries only.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

const (
	promptHistoryFile  = "history.json"
	promptHistoryLimit = 1000
)

type promptHistorySavedMsg struct {
	err error
}

func init() {
	registerMessage(func(m *Model, msg promptHistorySavedMsg) tea.Cmd {
		if msg.err != nil {
			m.addIssue(IssueWarn, "prompt history could not be saved", msg.err.Error(), true, nil)
		}
		return nil
	})
}

func (m *Model) historyPath() string {
	if home := m.layoutPaths().Home; home != "" {
		return filepath.Join(home, promptHistoryFile)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "dot-agents", promptHistoryFile)
}

// loadPromptHistory replaces the composer history with the persisted list.
// Missing or malformed files fall back to the current in-memory history.
func (m *Model) loadPromptHistory() {
	path := m.historyPath()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			m.addIssue(IssueWarn, "prompt history could not be loaded", err.Error(), true, nil)
		}
		return
	}
	var items []string
	if err := json.Unmarshal(data, &items); err != nil {
		m.addIssue(IssueWarn, "prompt history could not be loaded", err.Error(), true, nil)
		return
	}
	m.input.SetHistory(items)
}

// hydrateHistory adds a transcript prompt without duplicating an entry that is
// already in persisted history.
func (m *Model) hydrateHistory(text string) {
	text = strings.TrimSpace(text)
	if text == "" || slices.Contains(m.input.History(), text) {
		return
	}
	m.input.Remember(text)
}

// PromptHistory returns the composer's submitted prompts, oldest first.
func (m *Model) PromptHistory() []string { return m.input.History() }

// rememberPrompt records a successfully submitted prompt and schedules the
// history file write. Shell commands deliberately do not reach this path.
func (m *Model) rememberPrompt(text string) tea.Cmd {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	m.input.Remember(text)
	state := cStateFor(m)
	state.historySeq.Add(1)
	return m.savePromptHistory()
}

func (m *Model) savePromptHistory() tea.Cmd {
	path := m.historyPath()
	if path == "" {
		return nil
	}
	items := m.input.History()
	if len(items) > promptHistoryLimit {
		items = items[len(items)-promptHistoryLimit:]
	}
	items = append([]string(nil), items...)
	state := cStateFor(m)
	seq := state.historySeq.Load()
	return func() tea.Msg {
		if state.historySeq.Load() != seq {
			return nil
		}
		return promptHistorySavedMsg{err: writePromptHistory(path, items)}
	}
}

// writePromptHistory writes data atomically with 0600 permissions, creating
// the parent directory when it is missing.
func writePromptHistory(path string, items []string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(items)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".history-*")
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
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
