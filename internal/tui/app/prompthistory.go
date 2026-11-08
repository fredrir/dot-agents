package app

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
			m.addIssue(IssueWarn, "prompt history could not be saved: "+msg.err.Error(), true, nil)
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

func (m *Model) loadPromptHistory() {
	path := m.historyPath()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			m.addIssue(IssueWarn, "prompt history could not be loaded: "+err.Error(), true, nil)
		}
		return
	}
	var items []string
	if err := json.Unmarshal(data, &items); err != nil {
		m.addIssue(IssueWarn, "prompt history could not be loaded: "+err.Error(), true, nil)
		return
	}
	m.input.SetHistory(items)
}

func (m *Model) hydrateHistory(text string) {
	text = strings.TrimSpace(text)
	if text == "" || slices.Contains(m.input.History(), text) {
		return
	}
	m.input.Remember(text)
}

func (m *Model) PromptHistory() []string { return m.input.History() }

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
