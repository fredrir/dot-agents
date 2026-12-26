package app

import (
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/configsource"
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
	registerCommand(palette.Item{Title: "/init", Value: "init"},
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
func (o *onboardingModal) Footer(overlay.Env) string       { return "" }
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
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			wrapped := make([]tea.Cmd, 0, len(batch))
			for _, inner := range batch {
				wrapped = append(wrapped, o.wrapCommand(inner))
			}
			return tea.BatchMsg(wrapped)
		}
		return b2OnboardingResult{modal: o, inner: msg}
	}
}

func (m *Model) onOnboardingResult(msg b2OnboardingResult) tea.Cmd {
	if msg.modal == nil || m.onboardingModalInStack() != msg.modal || msg.inner == nil {
		return nil
	}
	event, cmd, _ := msg.modal.Handle(msg.inner)
	cmd = tea.Batch(cmd, m.animate())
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
	if m.onboardingModalInStack() != nil {
		return nil
	}
	modal := &onboardingModal{wizard: onboarding.New(onboarding.OptionsFor(m.file(), m.deps.Layout))}
	m.pushModal(modal)
	return tea.Batch(modal.wrapCommand(modal.wizard.Init()), m.animate())
}

func (m *Model) onboardingBusy() bool {
	modal := m.onboardingModalInStack()
	return modal != nil && modal.wizard.Busy()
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
		return m.onboardingSaveFailed("unsupported configuration")
	}
	path, err := m.initPath()
	if err != nil {
		return m.onboardingSaveFailed(err.Error())
	}
	doc := luaconfig.Document{File: file}
	if m.configIsLua(path) {
		if existing, err := luaconfig.Load(path); err == nil {
			doc.Display, doc.Keys = existing.Display, existing.Keys
		}
	}
	backup, err := luaconfig.Write(path, doc)
	if err != nil {
		return m.onboardingSaveFailed(err.Error())
	}
	if modal := m.onboardingModalInStack(); modal != nil {
		modal.wizard.Close()
		m.popModal()
	}
	_ = os.Setenv(config.EnvConfig, path)
	m.deps.Catalog = models.New(file, nil)
	m.deps.Model = ""
	m.deps.ConfigPath = path
	m.deps.ConfigFormat = string(configsource.FormatLua)
	m.deps.ConfigDir = filepath.Dir(path)
	m.deps.ConfigErr = nil
	text := "wrote " + tildePath(path)
	if backup != "" {
		text += ", previous in " + filepath.Base(backup)
	}
	return tea.Batch(m.notify(text, toastInfo), m.open(m.currentTeam(), "", ""))
}

func (m *Model) initPath() (string, error) {
	if path := m.deps.ConfigPath; path != "" && m.configIsLua(path) {
		return path, nil
	}
	return configsource.DefaultInitPath()
}

func (m *Model) configIsLua(path string) bool {
	if path == m.deps.ConfigPath && strings.EqualFold(m.deps.ConfigFormat, string(configsource.FormatLua)) {
		return true
	}
	return luaconfig.IsLua(path)
}

func (m *Model) onboardingSaveFailed(detail string) tea.Cmd {
	if modal := m.onboardingModalInStack(); modal != nil {
		modal.wizard.Fail(detail)
	}
	m.addIssue(IssueError, "init.lua not written: "+detail, true, func() tea.Cmd {
		return m.openOnboardingModal()
	})
	return m.notify("init.lua not written: "+b3OneLine(detail), toastError)
}

func tildePath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if rel, err := filepath.Rel(home, path); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.Join("~", rel)
	}
	return path
}
