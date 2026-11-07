package session_test

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/session"
	"github.com/fredrir/dot-agents/internal/store"
)

func open(t *testing.T) *session.Session {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "state.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	file := config.File{
		Model: "fake/model",
		Providers: map[string]config.Provider{
			"fake": {API: config.APIResponses, BaseURL: "http://127.0.0.1:1", Models: []config.Model{{ID: "model"}}},
		},
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	opened, err := session.Open(context.Background(), session.Options{
		Team: "mode-team", Cwd: dir, Model: "fake/model", Layout: paths.Layout{Home: dir},
		Store: db, Catalog: models.New(file, map[string]string{"fake": "test"}), Logger: logger,
	})
	require.NoError(t, err)
	t.Cleanup(func() { opened.Close(context.Background()) })
	return opened
}

func TestSetModeUpdatesRootAndTeam(t *testing.T) {
	s := open(t)
	require.Equal(t, agent.ModeSmart, s.Agent.Mode())
	require.Equal(t, "smart", s.Mode(), "the session and kernel default to smart")

	require.NoError(t, s.SetMode("plan"))
	require.Equal(t, agent.ModePlan, s.Agent.Mode())
	require.Equal(t, "plan", s.Mode())

	require.NoError(t, s.SetMode("auto"))
	require.Equal(t, agent.ModeAuto, s.Agent.Mode())
	require.Equal(t, "auto", s.Mode())

	require.NoError(t, s.SetMode("smart"))
	require.Equal(t, agent.ModeSmart, s.Agent.Mode())
	require.Equal(t, "smart", s.Mode())
}

func TestSetModeRejectsInvalidMode(t *testing.T) {
	s := open(t)
	require.NoError(t, s.SetMode("plan"))

	require.Error(t, s.SetMode("bogus"))
	require.Equal(t, agent.ModePlan, s.Agent.Mode())
	require.Equal(t, "plan", s.Mode())
}
