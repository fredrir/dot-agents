package app

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/palette"
)

// paletteModal wraps the existing palette as an overlay.Modal so command,
// model, thinking, agent and resume pickers share the dialog routing, focus
// and cursor path with every other feature dialog.
//
// The palette owns its window: every render tells it how many rows the dialog
// actually has, so the selection stays visible on short terminals instead of
// being drawn off-box while enter still runs it.
type paletteModal struct {
	list palette.Model
}

func newPaletteModal(kind, title string, items []palette.Item, current string) *paletteModal {
	modal := &paletteModal{}
	modal.list.Open(kind, title, items, true, current)
	return modal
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
			p.list.Move(-1)
		case "down", "ctrl+n", "tab":
			p.list.Move(1)
		case "backspace":
			p.list.Backspace()
		default:
			if msg.Text == "" || msg.Mod&^tea.ModShift != 0 {
				return overlay.Event{}, nil, false
			}
			p.list.Type(msg.Text)
		}
		return overlay.Event{}, nil, true
	case tea.PasteMsg:
		p.list.Type(msg.Content)
		return overlay.Event{}, nil, true
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			p.list.Move(-1)
		case tea.MouseWheelDown:
			p.list.Move(1)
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
		Kind: "pick", Action: p.list.Kind, Value: item.Value, Index: p.list.SelectedIndex(), Data: item,
	}
}

// click maps a content row to a match. Rows outside the drawn window (the
// overflow cue or unused space below a short list) never select anything.
func (p *paletteModal) click(row int) overlay.Event {
	if p.list.Picker {
		if row <= 0 {
			return overlay.Event{}
		}
		row--
	}
	if row < 0 || row >= p.list.ItemRows() {
		return overlay.Event{}
	}
	count := p.list.MatchCount()
	if count == 0 {
		return overlay.Event{}
	}
	index := p.list.Offset() + row
	if index < 0 || index >= count {
		return overlay.Event{}
	}
	previous := p.list.SelectedIndex()
	p.list.Move(index - previous)
	if previous == index {
		return p.pick()
	}
	return overlay.Event{}
}

// Render draws the palette in the rows the dialog actually has. When matches
// remain outside the window the last content row becomes a dim overflow cue, so
// hidden commands are never silent.
func (p *paletteModal) Render(env overlay.Env) []string {
	height := max(env.Height, 1)
	p.list.SetHeight(height)
	cue := ""
	if above, below := p.list.Hidden(); (above > 0 || below > 0) && p.list.ItemRows() > 1 {
		p.list.SetHeight(height - 1)
		above, below := p.list.Hidden()
		cue = fmt.Sprintf("… %d more, ↑↓ scroll", above+below)
	}
	lines := p.list.Render(env.Theme, max(env.Width, 1))
	if cue != "" {
		if env.Theme != nil {
			cue = env.Theme.Faint.Render(cue)
		}
		lines = append(lines, cue)
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}

func (p *paletteModal) Footer(env overlay.Env) string {
	_ = env
	return "enter choose, type to filter, esc close"
}

func (p *paletteModal) Cursor(env overlay.Env) (overlay.Cursor, bool) {
	_ = env
	if !p.list.Picker {
		return overlay.Cursor{}, false
	}
	return overlay.Cursor{X: p.list.CursorColumn(), Y: 0, Shape: tea.CursorBar}, true
}
