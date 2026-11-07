// Package overlay defines the contract between the TUI shell and every dialog it can show.
//
// The app owns one focused overlay at a time. It routes every message that arrives while the
// overlay is open (keys, paste, wheel and clicks) to that overlay, so typing, scrolling and
// pointer input always affect the active dialog and never the composer behind it.
package overlay

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// Kind says how the app places a modal.
type Kind int

const (
	// Center is a dialog box centered over the transcript.
	Center Kind = iota
	// Bottom is a sheet anchored above the composer, such as search or a command palette.
	Bottom
	// Full fills the transcript area and scrolls its own content.
	Full
)

// Env is the space a modal has this frame, after app padding and box chrome.
type Env struct {
	// Width and Height are the content dimensions available to Render.
	Width, Height int
	Theme         *theme.Theme
	Frame         int
	Now           time.Time
	Compact       bool
	// Accessible requests the linear screen-reader presentation (static
	// status, numbered choices, no animated glyphs).
	Accessible bool
}

// Cursor is a caret position relative to the first line and column of rendered content.
type Cursor struct {
	X, Y  int
	Shape tea.CursorShape
	// Color is a palette hex string, empty for the theme accent.
	Color string
}

// Event tells the app what a handled message means. Kind "close" dismisses the modal; every
// other kind is feature specific and documented by the modal package that emits it.
type Event struct {
	Kind   string
	Action string
	Value  string
	Index  int
	Data   any
}

// Close is the event every modal emits when it wants to be dismissed.
func Close() Event { return Event{Kind: "close"} }

// Modal is a focused dialog.
//
// Handle receives keys, tea.PasteMsg, tea.MouseWheelMsg and tea.MouseClickMsg. Click and wheel
// coordinates are already translated to be relative to the rendered content. Handle returns
// handled=false when a global key (such as ctrl+c for quit) should still reach the app.
type Modal interface {
	Kind() Kind
	Title() string
	Handle(msg tea.Msg) (event Event, cmd tea.Cmd, handled bool)
	// Render returns the inner content, one string per screen line, each at most Env.Width wide.
	Render(env Env) []string
	// Footer returns a hint line, or "" to hide it.
	Footer(env Env) string
	// Cursor reports the caret inside rendered content, if the modal has one.
	Cursor(env Env) (Cursor, bool)
}
