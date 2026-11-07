package app

import (
	"context"
	"errors"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/luaconfig"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/onboarding"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/palette"
)

func init() {
	registerAction(keymap.Preferences, func(m *Model) tea.Cmd {
		return m.openPreferencesOrOnboarding()
	})
	registerCommand(palette.Item{Title: "/setup", Hint: "ctrl+,", Value: "setup"},
		func(m *Model) tea.Cmd { return m.openOnboardingModal() })
	registerOverlay("onboarding-save", func(m *Model, event overlay.Event) tea.Cmd {
		return m.onOnboardingSave(event)
	})
	registerMessage(func(m *Model, msg b2OnboardingResult) tea.Cmd {
		return m.onOnboardingResult(msg)
	})
}

type onboardingModal struct {
	wizard *onboarding.Model
}

var _ overlay.Modal = (*onboardingModal)(nil)

func (o *onboardingModal) Kind() overlay.Kind              { return o.wizard.Kind() }
func (o *onboardingModal) Title() string                   { return o.wizard.Title() }
func (o *onboardingModal) Render(env overlay.Env) []string { return o.wizard.Render(env) }
func (o *onboardingModal) Footer(env overlay.Env) string   { return o.wizard.Footer(env) }
func (o *onboardingModal) Cursor(env overlay.Env) (overlay.Cursor, bool) {
	return o.wizard.Cursor(env)
}

func (o *onboardingModal) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	event, cmd, handled := o.wizard.Handle(msg)
	switch event.Kind {
	case "close":
		o.wizard.Close()
	case "save":
		event.Kind = "onboarding-save"
	default:
	}
	return event, o.wrapCommand(cmd), handled
}

type b2OnboardingResult struct {
	modal *onboardingModal
	inner tea.Msg
}

func (o *onboardingModal) wrapCommand(cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		return b2OnboardingResult{modal: o, inner: cmd()}
	}
}

func (m *Model) onOnboardingResult(msg b2OnboardingResult) tea.Cmd {
	if msg.modal == nil || m.onboardingModalInStack() != msg.modal || msg.inner == nil {
		return nil
	}
	event, cmd, _ := msg.modal.wizard.Handle(msg.inner)
	cmd = msg.modal.wrapCommand(cmd)
	switch event.Kind {
	case "save":
		event.Kind = "onboarding-save"
	case "close":
		msg.modal.wizard.Close()
	}
	if event.Kind != "" {
		return tea.Batch(cmd, m.onOverlayEvent(event))
	}
	return cmd
}

func (m *Model) configNeeded() bool {
	if m.deps.Catalog == nil || len(m.deps.Catalog.Refs()) == 0 {
		return true
	}
	return !m.welcomeStatus().Configured
}

func (m *Model) openPreferencesOrOnboarding() tea.Cmd {
	if m.configNeeded() {
		return m.openOnboardingModal()
	}
	return m.openSettingsPanel(settingsRowTheme)
}

func (m *Model) openOnboardingModal() tea.Cmd {
	if _, ok := m.modal().(*onboardingModal); ok {
		return nil
	}
	file := config.File{}
	if catalog := m.catalog(); catalog != nil {
		file = catalog.File()
	}
	wizard := onboarding.New(onboarding.Options{
		Path: m.configPath(),
		File: file,
		Probe: func(ctx context.Context, provider config.Provider, key string) ([]string, error) {
			return models.Probe(ctx, provider, key, "")
		},
	})
	return m.pushModal(&onboardingModal{wizard: wizard})
}

func (m *Model) onboardingModalInStack() *onboardingModal {
	for i := len(m.modals) - 1; i >= 0; i-- {
		if wizard, ok := m.modals[i].(*onboardingModal); ok {
			return wizard
		}
	}
	return nil
}

func (m *Model) onOnboardingSave(event overlay.Event) tea.Cmd {
	file, ok := event.Data.(config.File)
	if !ok {
		return m.onboardingSaveFailed(nil, "the wizard returned an unsupported configuration")
	}
	if len(file.Refs()) == 0 {
		return m.onboardingSaveFailed(nil, "no model was configured")
	}
	path := m.configPath()
	if wizard := m.onboardingModalInStack(); wizard != nil {
		path = wizard.wizard.Path()
	}
	if strings.TrimSpace(path) == "" {
		return m.onboardingSaveFailed(nil, "no configuration path is available")
	}
	if m.configIsLua(path) {
		return m.luaConfigSaveRefused(path)
	}
	if err := config.Save(path, file); err != nil {
		return m.onboardingSaveFailed(err, err.Error())
	}
	if wizard := m.onboardingModalInStack(); wizard != nil {
		wizard.wizard.Close()
		m.popModal()
	}
	m.deps.Catalog = models.New(file, nil)
	m.deps.Model = ""
	m.deps.ConfigPath = path
	m.deps.ConfigErr = nil
	team := m.currentTeam()
	return tea.Batch(m.notify("model configured", toastInfo), m.open(team, "", ""))
}

func (m *Model) configIsLua(path string) bool {
	return strings.EqualFold(m.deps.ConfigFormat, "lua") || luaconfig.IsLua(path)
}

func (m *Model) luaConfigSaveRefused(path string) tea.Cmd {
	text := "configuration is Lua 5.5; edit " + path
	detail := "$EDITOR " + path + " the setup wizard only writes settings.json"
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		text = "configuration is Lua 5.5; create " + path
		detail = "run dot-agents config init, then edit " + path
	}
	m.addIssue(IssueError, text, detail, true, nil)
	return m.notify("Lua configuration: edit "+path, toastWarn)
}

func (m *Model) onboardingSaveFailed(err error, detail string) tea.Cmd {
	if err != nil {
		detail = err.Error()
	}
	m.addIssue(IssueError, "model setup could not be saved", detail, true, func() tea.Cmd {
		return m.openOnboardingModal()
	})
	return m.notify("model setup failed: "+b3OneLine(detail), toastError)
}
