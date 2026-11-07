package app_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

// b3NewModel builds a model without a session. Init runs so the welcome screen
// is no longer "opening"; an empty catalog makes open() return without a kernel.
func b3NewModel(t *testing.T, deps app.Deps) *app.Model {
	t.Helper()
	if deps.Cwd == "" {
		deps.Cwd = t.TempDir()
	}
	if deps.Catalog == nil {
		deps.Catalog = models.New(config.File{}, nil)
	}
	if deps.Layout.Home == "" {
		deps.Layout = paths.Layout{Home: t.TempDir()}
	}
	model := app.New(t.Context(), deps)
	model.Init()
	t.Cleanup(func() { model.Shutdown(t.Context()) })
	return model
}

func b3Size(t *testing.T, model *app.Model, width, height int) {
	t.Helper()
	_, _ = model.Update(tea.WindowSizeMsg{Width: width, Height: height})
}

func b3PlainView(model *app.Model) string {
	return xansi.Strip(model.View().Content)
}

func b3Press(model *app.Model, code rune, mod tea.KeyMod) tea.Cmd {
	_, cmd := model.Update(tea.KeyPressMsg{Code: code, Mod: mod})
	return cmd
}

func b3Key(model *app.Model, code rune, text string, mod tea.KeyMod) tea.Cmd {
	_, cmd := model.Update(tea.KeyPressMsg{Code: code, Text: text, Mod: mod})
	return cmd
}

func b3AgentView(name string, depth int32, status string) client.AgentView {
	return client.AgentView{
		ID: name + "-id", Name: name, Parent: "lead", Depth: depth,
		Status: status, Description: name + " task", Session: name + "-session",
	}
}

func b3TeamUpdate(views ...client.AgentView) []client.TeamUpdate {
	return []client.TeamUpdate{{Agents: views}}
}

func TestB3OverviewOpensReturnsAndTracksUnread(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 28)

	model.FeatureTeam(b3TeamUpdate(
		b3AgentView("lead", 0, "running"),
		b3AgentView("helper", 1, "running"),
	))
	model.FeatureTeam(b3TeamUpdate(
		b3AgentView("lead", 0, "idle"),
		b3AgentView("helper", 1, "idle"),
	))
	require.Equal(t, 1, model.Unread("helper"))
	require.Equal(t, 1, model.UnreadTotal())
	require.Contains(t, b3PlainView(model), "1 unread", "footer status shows unread results")

	_ = b3Press(model, 'g', tea.ModCtrl)
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "Agents", model.Snapshot().ModalTitle)
	overview := b3PlainView(model)
	require.Contains(t, overview, "helper")
	require.Contains(t, overview, "unread")

	_ = b3Press(model, 'j', 0)
	_ = b3Key(model, tea.KeyEnter, "", 0)
	require.Equal(t, 0, model.ModalDepth())
	require.Equal(t, "helper", model.ViewedAgent())
	require.Equal(t, 0, model.Unread("helper"), "opening an agent clears its unread counter")

	// ctrl+g still opens the roster while a child transcript is on screen.
	_ = b3Press(model, 'g', tea.ModCtrl)
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "Agents", model.Snapshot().ModalTitle)
	_ = b3Key(model, 'r', "r", 0)
	require.Equal(t, 0, model.ModalDepth())
	require.Equal(t, "", model.ViewedAgent())
	require.Equal(t, "lead", model.Recipient())
}

func TestB3UnreadSkipsViewedAgentsAndResyncs(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 24)
	model.FeatureTeam(b3TeamUpdate(b3AgentView("lead", 0, "running"), b3AgentView("helper", 1, "idle")))
	model.FeatureTeam(b3TeamUpdate(b3AgentView("helper", 1, "running")))

	// View the child, then let it finish: a visible settlement is not unread.
	_ = b3Press(model, 'g', tea.ModCtrl)
	_ = b3Press(model, 'j', 0)
	_ = b3Key(model, tea.KeyEnter, "", 0)
	require.Equal(t, "helper", model.ViewedAgent())
	model.FeatureTeam(b3TeamUpdate(b3AgentView("helper", 1, "idle")))
	require.Equal(t, 0, model.Unread("helper"))

	// Back on the lead, the next settlement counts.
	_ = b3Press(model, 'g', tea.ModCtrl)
	_ = b3Key(model, 'r', "r", 0)
	model.FeatureTeam(b3TeamUpdate(b3AgentView("helper", 1, "running")))
	model.FeatureTeam(b3TeamUpdate(b3AgentView("helper", 1, "idle")))
	require.Equal(t, 1, model.Unread("helper"))

	// A resync describing already idle agents is not a new settlement.
	model.FeatureTeam([]client.TeamUpdate{{
		Reset:  true,
		Agents: []client.AgentView{b3AgentView("lead", 0, "idle"), b3AgentView("helper", 1, "idle")},
	}})
	require.Equal(t, 1, model.Unread("helper"))
}

func TestB3FailedChildIsUnreadAndVisible(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 24)
	model.FeatureTeam(b3TeamUpdate(b3AgentView("helper", 1, "running")))
	failed := b3AgentView("helper", 1, "failed")
	failed.LastError = "build broke"
	model.FeatureTeam(b3TeamUpdate(failed))

	require.Equal(t, 1, model.Unread("helper"))
	_ = b3Press(model, 'g', tea.ModCtrl)
	view := b3PlainView(model)
	require.Contains(t, view, "failed")
	require.Contains(t, view, "build broke")
	require.True(t, strings.Contains(view, "helper"))
}

func TestB3OverviewEmptyState(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 80, 24)
	_ = b3Press(model, 'g', tea.ModCtrl)
	require.Equal(t, 1, model.ModalDepth())
	require.Contains(t, b3PlainView(model), "No subagents yet")
}
