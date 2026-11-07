package app

// Searchable prompt history (phase B1).
//
// The composer already stores submitted prompts oldest first. The picker shows
// them newest first, filters with find.FilterHistory and inserts the chosen
// prompt without sending it. Esc restores the draft that was in the composer
// when the picker opened.

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/find"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/palette"
)

const (
	b1HistoryInsertEvent = "b1-history-insert"
	b1HistoryCancelEvent = "b1-history-cancel"
	b1HistoryRows        = 8
	b1HistoryFilter      = "filter  "
)

// historyStash is the draft a prompt-history insertion replaced. It keeps the
// old draft recoverable after the picker closes, not just while esc can undo
// the insertion.
type historyStash struct {
	key   string
	text  string // the inserted prompt, unchanged since insertion
	saved string // the draft it replaced
}

// historyInserted puts a prompt from the picker in the composer while keeping
// the draft it replaces. The old draft is persisted right away (and the pending
// debounced write cancelled) so quitting with the inserted prompt unsent still
// leaves the previous draft recoverable on the next start.
func (m *Model) historyInserted(text string) {
	if current := m.input.Value(); current != text {
		m.historyDraft = &historyStash{key: m.Recipient(), text: text, saved: current}
	}
	m.invalidateDraftTick()
	m.input.SetValue(text)
	m.saveDraft()
}

// b1OpenHistory opens the prompt history picker above the composer.
func (m *Model) b1OpenHistory() tea.Cmd {
	if m.modal() != nil {
		return nil
	}
	modal := &b1HistoryModal{
		items: append([]string(nil), m.input.History()...),
		draft: m.input.Value(),
	}
	modal.b1Filter()
	return m.pushModal(modal)
}

// b1HistoryModal is the filtering list of submitted prompts.
type b1HistoryModal struct {
	items    []string // oldest first, as stored by the composer
	draft    string
	query    string
	matches  []int // indices into items, newest first
	selected int
	offset   int
}

func (h *b1HistoryModal) Kind() overlay.Kind { return overlay.Bottom }
func (h *b1HistoryModal) Title() string      { return "history" }

func (h *b1HistoryModal) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "ctrl+c":
			return overlay.Event{Kind: b1HistoryCancelEvent, Value: h.draft}, nil, true
		case "enter":
			item, ok := h.current()
			if !ok {
				return overlay.Event{}, nil, true
			}
			return overlay.Event{Kind: b1HistoryInsertEvent, Value: item}, nil, true
		case "up", "ctrl+p":
			h.move(-1)
			return overlay.Event{}, nil, true
		case "down", "ctrl+n":
			h.move(1)
			return overlay.Event{}, nil, true
		case "pgup":
			h.move(-b1HistoryRows)
			return overlay.Event{}, nil, true
		case "pgdown":
			h.move(b1HistoryRows)
			return overlay.Event{}, nil, true
		case "home":
			h.selected = 0
			return overlay.Event{}, nil, true
		case "end":
			h.selected = max(len(h.matches)-1, 0)
			return overlay.Event{}, nil, true
		case "backspace", "ctrl+h":
			runes := []rune(h.query)
			if len(runes) > 0 {
				h.query = string(runes[:len(runes)-1])
			}
			h.b1Filter()
			return overlay.Event{}, nil, true
		case "ctrl+u":
			h.query = ""
			h.b1Filter()
			return overlay.Event{}, nil, true
		case "left", "right", "tab", "shift+tab", "delete":
			return overlay.Event{}, nil, true
		default:
			if msg.Text != "" && msg.Mod&^tea.ModShift == 0 {
				h.query += msg.Text
				h.b1Filter()
				return overlay.Event{}, nil, true
			}
			if msg.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModMeta|tea.ModSuper) != 0 {
				return overlay.Event{}, nil, false
			}
			return overlay.Event{}, nil, true
		}
	case tea.PasteMsg:
		h.query += msg.Content
		h.b1Filter()
		return overlay.Event{}, nil, true
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			h.move(-1)
		case tea.MouseWheelDown:
			h.move(1)
		default:
		}
		return overlay.Event{}, nil, true
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft {
			return overlay.Event{}, nil, true
		}
		row := msg.Y
		if row <= 0 {
			return overlay.Event{}, nil, true
		}
		index := h.offset + row - 1
		if index < 0 || index >= len(h.matches) {
			return overlay.Event{}, nil, true
		}
		item := h.items[h.matches[index]]
		return overlay.Event{Kind: b1HistoryInsertEvent, Value: item}, nil, true
	}
	return overlay.Event{}, nil, false
}

func (h *b1HistoryModal) b1Filter() {
	h.matches = find.FilterHistory(h.items, h.query, 0)
	h.selected, h.offset = 0, 0
}

func (h *b1HistoryModal) current() (string, bool) {
	if h.selected < 0 || h.selected >= len(h.matches) {
		return "", false
	}
	return h.items[h.matches[h.selected]], true
}

func (h *b1HistoryModal) move(delta int) {
	if len(h.matches) == 0 {
		h.selected = 0
		return
	}
	h.selected = (h.selected + delta + len(h.matches)) % len(h.matches)
}

// b1Window keeps the selected row inside the visible list.
func (h *b1HistoryModal) b1Window(rows int) {
	if rows <= 0 {
		return
	}
	switch {
	case h.selected < h.offset:
		h.offset = h.selected
	case h.selected >= h.offset+rows:
		h.offset = h.selected - rows + 1
	}
	h.offset = clamp(h.offset, 0, max(len(h.matches)-rows, 0))
}

func (h *b1HistoryModal) Render(env overlay.Env) []string {
	if env.Width <= 0 || env.Height <= 0 {
		return nil
	}
	width, height := max(env.Width, 1), max(env.Height, 1)
	t := b1Theme(env)
	caret := t.Accent.Render("▏")
	lines := []string{t.Accent.Render(b1HistoryFilter) + t.Text.Render(b3OneLine(h.query)) + caret}
	rows := min(max(height-1, 0), b1HistoryRows)
	switch {
	case len(h.items) == 0:
		lines = append(lines, t.Faint.Render(xansi.Truncate("no prompt history yet", width, "…")))
	case len(h.matches) == 0:
		lines = append(lines, t.Warning.Render(xansi.Truncate("no matching prompts", width, "…")))
	default:
		h.b1Window(rows)
		for i := h.offset; i < len(h.matches) && i < h.offset+rows; i++ {
			text := b3OneLine(h.items[h.matches[i]])
			text = xansi.Truncate(text, max(width-2, 1), "…")
			if i == h.selected {
				lines = append(lines, t.Selected.Render("▸ "+fitWidth(text, max(width-2, 1))))
				continue
			}
			lines = append(lines, t.Muted.Render("  ")+t.Text.Render(text))
		}
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}

func (h *b1HistoryModal) Footer(env overlay.Env) string {
	_ = env
	if len(h.items) == 0 {
		return "esc close"
	}
	current, total := 0, len(h.matches)
	if len(h.matches) > 0 {
		current = h.selected + 1
	}
	return fmt.Sprintf("%d/%d, enter insert, esc restore draft", current, total)
}

func (h *b1HistoryModal) Cursor(env overlay.Env) (overlay.Cursor, bool) {
	x := xansi.StringWidth(b1HistoryFilter + b3OneLine(h.query))
	x = min(max(x, 0), max(env.Width-1, 0))
	return overlay.Cursor{X: x, Y: 0, Shape: tea.CursorBar}, true
}

func init() {
	registerAction(keymap.History, func(m *Model) tea.Cmd { return m.b1OpenHistory() })
	registerCommand(palette.Item{Title: "/history", Hint: "prompts", Value: "history"}, func(m *Model) tea.Cmd {
		return m.b1OpenHistory()
	})

	registerOverlay(b1HistoryInsertEvent, func(m *Model, event overlay.Event) tea.Cmd {
		m.historyInserted(event.Value)
		return m.popModal()
	})
	registerOverlay(b1HistoryCancelEvent, func(m *Model, event overlay.Event) tea.Cmd {
		m.input.SetValue(event.Value)
		return m.popModal()
	})
}
