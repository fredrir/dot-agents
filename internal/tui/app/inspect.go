package app

import (
	"github.com/fredrir/dot-agents/internal/tui/transcript"
	"github.com/fredrir/dot-agents/internal/tui/ui"
	"github.com/fredrir/dot-agents/internal/tui/welcome"
)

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

func (m *Model) AppendBlock(block transcript.Block) { m.feed.Append(block) }

func (m *Model) Feed() *transcript.Feed { return m.feed }

func (m *Model) Remember(text string) { m.input.Remember(text) }

func (m *Model) Viewport() *transcript.Viewport { return m.viewport() }

func (m *Model) WelcomeStatus() welcome.Status { return m.welcomeStatus() }

func (m *Model) LastLayout() Layout { return m.screen }
