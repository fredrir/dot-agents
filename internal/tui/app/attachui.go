package app

// Phase C: attach picker. There is no portable file dialog in a terminal, so
// alt+a (and /attach) opens a filterable list of workspace files. Selecting a
// file stages it; submit then converts it to text or an image part.

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/palette"
)

const (
	pickAttach     = "attach"
	attachFileScan = 500
)

type attachItemsMsg struct {
	items []palette.Item
	err   error
}

func init() {
	registerAction(keymap.Attach, func(m *Model) tea.Cmd { return m.openAttachPicker() })
	registerCommandHandler("attach", func(m *Model) tea.Cmd { return m.openAttachPicker() })
	registerCommandHandler("shell", func(m *Model) tea.Cmd {
		return m.notify("type !command to run a shell command locally", toastInfo)
	})
	registerPick(pickAttach, func(m *Model, item palette.Item) tea.Cmd {
		if item.Value == "" {
			return nil
		}
		if err := m.AddAttachment(item.Value); err != nil {
			m.addIssue(IssueWarn, "attachment could not be added", err.Error(), true, nil)
			return nil
		}
		return m.notify("attached "+filepath.Base(item.Value), toastInfo)
	})
	registerMessage(func(m *Model, msg attachItemsMsg) tea.Cmd {
		if msg.err != nil {
			m.addIssue(IssueWarn, "workspace files could not be listed", msg.err.Error(), true, nil)
			return nil
		}
		if len(msg.items) == 0 {
			return m.notify("no files in this workspace", toastInfo)
		}
		return m.openPicker(pickAttach, "attach file", msg.items, "")
	})
}

func (m *Model) openAttachPicker() tea.Cmd {
	cwd := m.cwd()
	return func() tea.Msg {
		items, err := attachCandidates(cwd)
		return attachItemsMsg{items: items, err: err}
	}
}

// attachCandidates lists regular files with their size, newest paths first.
// Scanning is bounded so huge workspaces never stall the picker.
func attachCandidates(root string) ([]palette.Item, error) {
	if root == "" {
		return nil, errors.New("no working directory")
	}
	var items []palette.Item
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			return nil
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "node_modules", ".cache", "dist", "build":
				if path != root {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			// A file that disappeared between listing and stat is skipped.
			return nil //nolint:nilerr // vanished entries are skipped
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			rel = path
		}
		kind := "file"
		if strings.HasPrefix(imageMIME(path), "image/") {
			kind = "image"
		}
		items = append(items, palette.Item{
			Title: filepath.ToSlash(rel),
			Hint:  kind + "  " + humanBytes(info.Size()),
			Value: path,
		})
		if len(items) >= attachFileScan {
			return filepath.SkipAll
		}
		return nil
	})
	return items, err
}
