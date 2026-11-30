package onboarding

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const (
	runWidth  = 72
	runHeight = 20
)

type tickMsg struct{}

type runner struct {
	wizard  *Model
	theme   *theme.Theme
	width   int
	height  int
	frame   int
	ticking bool
	done    bool
	file    config.File
	saved   bool
}

// Run shows the wizard in the terminal and returns the configuration the user confirmed.
func Run(ctx context.Context, opts Options) (config.File, bool, error) {
	r := &runner{wizard: New(opts), theme: theme.New(true), width: runWidth, height: runHeight}
	defer r.wizard.Close()
	if _, err := tea.NewProgram(r, tea.WithContext(ctx)).Run(); err != nil {
		return config.File{}, false, err
	}
	return r.file, r.saved, nil
}

func (r *runner) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, r.wizard.Init(), r.tick())
}

func (r *runner) tick() tea.Cmd {
	if r.ticking || !r.wizard.Busy() {
		return nil
	}
	r.ticking = true
	return tea.Tick(80*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (r *runner) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		r.width, r.height = min(msg.Width, runWidth), min(msg.Height-1, runHeight)
		return r, nil
	case tea.BackgroundColorMsg:
		r.theme = theme.New(msg.IsDark())
		return r, nil
	case tickMsg:
		r.ticking = false
		r.frame++
		return r, r.tick()
	}
	event, cmd, _ := r.wizard.Handle(msg)
	switch event.Kind {
	case "close":
		r.done = true
		return r, tea.Quit
	case "save":
		r.file, r.saved = event.Data.(config.File)
		r.done = true
		return r, tea.Quit
	}
	return r, tea.Batch(cmd, r.tick())
}

func (r *runner) View() tea.View {
	if r.done {
		return tea.NewView("")
	}
	env := overlay.Env{Width: max(r.width, 1), Height: max(r.height-2, 1), Theme: r.theme, Frame: r.frame}
	lines := append([]string{r.theme.Accent.Bold(true).Render(r.wizard.Title()), ""}, r.wizard.Render(env)...)
	view := tea.NewView(strings.Join(lines, "\n"))
	if c, ok := r.wizard.Cursor(env); ok {
		cursor := tea.NewCursor(c.X, c.Y+2)
		cursor.Shape = c.Shape
		view.Cursor = cursor
	}
	return view
}
