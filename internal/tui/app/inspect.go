package app

import (
	"github.com/fredrir/dot-agents/internal/tui/transcript"
	"github.com/fredrir/dot-agents/internal/tui/ui"
	"github.com/fredrir/dot-agents/internal/tui/welcome"
)

// Snapshot is a read-only view of the shell state for tests, visual harnesses
// and feature dialogs that need to render the same facts.
type Snapshot struct {
	Width, Height int
	Layout        Layout
	ColumnWidth   int

	Compact       bool
	ReducedMotion bool
	Frame         int
	ThemeDark     bool

	Model     string
	Thinking  string
	Mode      Mode
	Recipient string
	Composer  string

	Drafts map[string]string
	Queue  []string
	Issues []IssueView

	Modals       int
	ModalTitle   string
	ModalBox     ui.Rect
	ModalContent ui.Rect

	Welcome welcome.Status
	Context transcript.Context
}

// Snapshot captures the current shell state.
func (m *Model) Snapshot() Snapshot {
	area := m.layout()
	model, thinking := m.modelLabel()
	return Snapshot{
		Width: m.width, Height: m.height,
		Layout: area, ColumnWidth: area.Column.Dx(),
		Compact: m.display.Compact, ReducedMotion: m.display.ReducedMotion,
		Frame: m.spinnerFrame(), ThemeDark: m.theme.Dark,
		Model: model, Thinking: thinking, Mode: m.Mode(), Recipient: m.Recipient(),
		Composer: m.input.Value(),
		Drafts:   m.Drafts(), Queue: m.Queue(), Issues: m.Issues(),
		Modals: m.ModalDepth(), ModalTitle: m.modalTitle(),
		ModalBox: m.modalBox, ModalContent: m.modalContent,
		Welcome: m.welcomeStatus(),
		Context: m.renderContext(area.Body.Dx()),
	}
}

// AppendBlock injects a deterministic block into the root feed. Tests use it
// to render transcripts without a kernel; it does not touch the session.
func (m *Model) AppendBlock(block transcript.Block) { m.feed.Append(block) }

// Feed exposes the root feed for test and feature block injection.
func (m *Model) Feed() *transcript.Feed { return m.feed }

// Remember adds text to the composer history, for tests and feature dialogs.
func (m *Model) Remember(text string) { m.input.Remember(text) }

// Viewport exposes the visible transcript viewport (root or child view).
func (m *Model) Viewport() *transcript.Viewport { return m.viewport() }

// WelcomeStatus returns the empty-screen facts. The welcome itself draws only
// the version, model, thinking, cwd, configured and working fields; the rest
// feed the first-run setup and issue banner.
func (m *Model) WelcomeStatus() welcome.Status { return m.welcomeStatus() }

// LastLayout returns the geometry of the last rendered frame.
func (m *Model) LastLayout() Layout { return m.screen }
