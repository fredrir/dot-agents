package main

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

type chatCmd struct {
	Continue bool   `short:"c" help:"Continue the latest conversation in this directory."`
	Resume   string `help:"Resume a conversation by id or prefix."`
	Model    string `help:"Model reference, provider/model."`
	Thinking string `help:"Thinking level."`
	Config   string `help:"Settings file." type:"path"`
}

func (c *chatCmd) Run(e env) (err error) {
	path, err := c.configPath()
	if err != nil {
		return err
	}
	file, err := config.Load(path)
	if err != nil {
		return err
	}
	if err := paths.Ensure(e.layout.Home, e.layout.Logs()); err != nil {
		return err
	}
	logFile, err := os.OpenFile(filepath.Join(e.layout.Logs(), "tui.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open log: %w", err)
	}
	defer func() { err = errors.Join(err, logFile.Close()) }()
	logger := slog.New(slog.NewJSONHandler(logFile, nil))
	slog.SetDefault(logger)

	db, err := store.Open(e.ctx, e.layout.Database())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	team, err := c.team(e, db, cwd)
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable: %w", err)
	}
	catalog := models.New(file, nil)
	// Resolve the default key before the TUI owns the terminal, since key commands may prompt.
	if c.Model != "" || file.Model != "" {
		if _, err := catalog.Resolve(c.Model); err != nil {
			return err
		}
	}
	return app.Run(e.ctx, app.Deps{
		Store: db, Catalog: catalog, Layout: e.layout, Cwd: cwd, ConfigDir: filepath.Dir(path),
		ConfigPath: path, Executable: executable, Logger: logger, Team: team, Model: c.Model,
		Thinking: cmp.Or(c.Thinking, file.Thinking),
	})
}

func (c *chatCmd) configPath() (string, error) {
	if c.Config != "" {
		if err := os.Setenv(config.EnvConfig, c.Config); err != nil {
			return "", err
		}
		return c.Config, nil
	}
	return config.DefaultPath()
}

func (c *chatCmd) team(e env, db *store.Store, cwd string) (string, error) {
	if c.Resume == "" && !c.Continue {
		return "", nil
	}
	rows, err := db.Q().ListConversations(e.ctx, 500)
	if err != nil {
		return "", err
	}
	for _, row := range rows {
		if (c.Resume != "" && strings.HasPrefix(row.ID, c.Resume)) || (c.Resume == "" && row.Cwd == cwd) {
			return row.ID, nil
		}
	}
	if c.Resume != "" {
		return "", fmt.Errorf("conversation not found: %s", c.Resume)
	}
	return "", nil
}
