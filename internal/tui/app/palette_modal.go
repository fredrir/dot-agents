package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/sahilm/fuzzy"

	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/palette"
)

// paletteVisibleRows mirrors palette.visibleItems, which the palette package
// keeps private. Clicks need the same window the palette draws.
const paletteVisibleRows = 10

// paletteModal wraps the existing palette as an overlay.Modal so command,
// model, thinking, agent and resume pickers share the dialog routing, focus
// and cursor path with every other feature dialog.
type paletteModal struct {
	list     palette.Model
	items    []palette.Item
	query    string
	selected int
	offset   int
}

func newPaletteModal(kind, title string, items []palette.Item, current string) *paletteModal {
	modal := &paletteModal{items: append([]palette.Item(nil), items...)}
	modal.list.Open(kind, title, modal.items, true, current)
	modal.selected = indexOfValue(modal.items, current)
	modal.scrollMirror(len(modal.items))
	return modal
}

func indexOfValue(items []palette.Item, value string) int {
	for i, item := range items {
		if item.Value == value {
			return i
		}
	}
	return 0
}

func (p *paletteModal) Kind() overlay.Kind { return overlay.Bottom }

func (p *paletteModal) Title() string {
	if p.list.Title == "" {
		return "commands"
	}
	return p.list.Title
}

func (p *paletteModal) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "ctrl+c":
			return overlay.Close(), nil, true
		case "enter":
			return p.pick(), nil, true
		case "up", "ctrl+p":
			p.move(-1)
		case "down", "ctrl+n", "tab":
			p.move(1)
		case "backspace":
			p.backspace()
		default:
			if msg.Text == "" || msg.Mod&^tea.ModShift != 0 {
				return overlay.Event{}, nil, false
			}
			p.typeText(msg.Text)
		}
		return overlay.Event{}, nil, true
	case tea.PasteMsg:
		p.typeText(msg.Content)
		return overlay.Event{}, nil, true
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			p.move(-1)
		case tea.MouseWheelDown:
			p.move(1)
		default:
			return overlay.Event{}, nil, true
		}
		return overlay.Event{}, nil, true
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft {
			return overlay.Event{}, nil, true
		}
		return p.click(msg.Y), nil, true
	}
	return overlay.Event{}, nil, false
}

func (p *paletteModal) pick() overlay.Event {
	item, ok := p.list.Selected()
	if !ok {
		return overlay.Event{}
	}
	return overlay.Event{
		Kind: "pick", Action: p.list.Kind, Value: item.Value, Index: p.selected, Data: item,
	}
}

func (p *paletteModal) click(row int) overlay.Event {
	if p.list.Picker {
		if row <= 0 {
			return overlay.Event{}
		}
		row--
	}
	count := p.count()
	if count == 0 {
		return overlay.Event{}
	}
	index := p.offset + row
	if index < 0 || index >= count {
		return overlay.Event{}
	}
	previous := p.selected
	p.selectTo(index)
	if previous == index {
		return p.pick()
	}
	return overlay.Event{}
}

func (p *paletteModal) Render(env overlay.Env) []string {
	lines := p.list.Render(env.Theme, max(env.Width, 1))
	if len(lines) > env.Height {
		lines = lines[:env.Height]
	}
	return lines
}

func (p *paletteModal) Footer(env overlay.Env) string {
	_ = env
	return "enter choose · type to filter · esc close"
}

func (p *paletteModal) Cursor(env overlay.Env) (overlay.Cursor, bool) {
	_ = env
	if !p.list.Picker {
		return overlay.Cursor{}, false
	}
	return overlay.Cursor{X: p.list.CursorColumn(), Y: 0, Shape: tea.CursorBar}, true
}

// move walks the selection, keeping the mirrored click window in sync.
func (p *paletteModal) move(delta int) {
	count := p.count()
	if count == 0 {
		return
	}
	p.list.Move(delta)
	p.selected = (p.selected + delta + count) % count
	p.scrollMirror(count)
}

func (p *paletteModal) selectTo(index int) {
	count := p.count()
	if count == 0 {
		return
	}
	delta := index - p.selected
	p.list.Move(delta)
	p.selected = index
	p.scrollMirror(count)
}

func (p *paletteModal) scrollMirror(count int) {
	switch {
	case p.selected < p.offset:
		p.offset = p.selected
	case p.selected >= p.offset+paletteVisibleRows:
		p.offset = p.selected - paletteVisibleRows + 1
	}
	p.offset = clamp(p.offset, 0, max(count-paletteVisibleRows, 0))
	p.selected = clamp(p.selected, 0, max(count-1, 0))
}

func (p *paletteModal) typeText(text string) {
	p.list.Type(text)
	p.query += text
	p.selected, p.offset = 0, 0
}

func (p *paletteModal) backspace() {
	if p.query == "" {
		return
	}
	runes := []rune(p.query)
	p.query = string(runes[:len(runes)-1])
	p.list.Backspace()
	p.selected, p.offset = 0, 0
}

// count mirrors the palette's fuzzy filtering for click hit testing.
func (p *paletteModal) count() int {
	if strings.TrimSpace(p.query) == "" {
		return len(p.items)
	}
	titles := make([]string, len(p.items))
	for i, item := range p.items {
		titles[i] = item.Title + " " + item.Hint
	}
	return len(fuzzy.Find(p.query, titles))
}
