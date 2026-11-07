package overlay

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

type Kind int

const (
	Center Kind = iota
	Bottom
	Full
)

type Env struct {
	Width, Height int
	Theme         *theme.Theme
	Frame         int
	Now           time.Time
	Compact       bool
	Accessible bool
}

type Cursor struct {
	X, Y  int
	Shape tea.CursorShape
	Color string
}

type Event struct {
	Kind   string
	Action string
	Value  string
	Index  int
	Data   any
}

func Close() Event { return Event{Kind: "close"} }

type Modal interface {
	Kind() Kind
	Title() string
	Handle(msg tea.Msg) (event Event, cmd tea.Cmd, handled bool)
	Render(env Env) []string
	Footer(env Env) string
	Cursor(env Env) (Cursor, bool)
}
