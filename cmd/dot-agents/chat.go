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
	"github.com/fredrir/dot-agents/internal/configsource"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

type chatCmd struct {
	Continue bool   `short:"c" help:"Continue the latest conversation in this directory."`
	Resume   string `help:"Resume a conversation by id or prefix."`
	Model    string `help:"Model reference, provider/model."`
	Thinking string `help:"Thinking level."`
	Config   string `help:"Settings file." type:"path"`
}

func (c *chatCmd) Run(e env) (err error) {
	source, configErr := configsource.Load(c.Config)
	if configErr != nil {
		// Keep the TUI alive so the welcome screen and issue banner can explain
		// the problem, offer setup, and let the user edit the file.
		fmt.Fprintf(os.Stderr, "dot-agents: configuration error: %s\n", oneLine(configErr.Error()))
	}
	if source.Path != "" {
		// Native children inherit this, so they find AGENTS.md/CLAUDE.md beside
		// the same configuration. Only the path is exported, never provider keys.
		if err := os.Setenv(config.EnvConfig, source.Path); err != nil {
			return err
		}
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
	if configErr != nil {
		logger.Error("configuration", "path", source.Path, "error", configErr)
	}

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
	display, displayWarnings := loadDisplay(configsource.DisplayPath(e.layout))
	merged, mergeErr := configsource.MergeDisplayChecked(prefs.Defaults(), source.Display, display, source.Keys)
	if mergeErr != nil {
		displayWarnings = append(displayWarnings, "display: "+mergeErr.Error())
		merged = configsource.MergeDisplay(prefs.Defaults(), nil, nil, nil)
	}
	catalog := models.New(source.File, nil)
	if configErr != nil {
		catalog = models.New(config.File{}, nil)
	} else if c.Model != "" || source.File.Model != "" {
		// Resolve the default key before the TUI owns the terminal, since key
		// commands may prompt. A broken config is reported inside the TUI instead.
		if _, err := catalog.Resolve(c.Model); err != nil {
			return err
		}
	}
	configDir := ""
	if source.Path != "" {
		configDir = filepath.Dir(source.Path)
	}
	warnings := append(append([]string(nil), source.Warnings...), displayWarnings...)
	if len(warnings) > 0 {
		logger.Warn("configuration warnings", "warnings", warnings)
	}
	return app.Run(e.ctx, app.Deps{
		Store: db, Catalog: catalog, Layout: e.layout, Cwd: cwd, ConfigDir: configDir,
		ConfigPath: source.Path, ConfigFormat: string(source.Format), ConfigWarnings: warnings,
		ConfigErr: configErr, Prefs: &merged, Executable: executable, Logger: logger, Team: team,
		Model: c.Model, Thinking: cmp.Or(c.Thinking, source.File.Thinking),
	})
}

// loadDisplay reads display.json when it exists. A missing file is normal; a
// malformed one becomes a configuration warning and is ignored, matching the
// app's previous behavior of falling back to defaults.
func loadDisplay(path string) (*prefs.Display, []string) {
	if path == "" {
		return nil, nil
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, []string{"display: " + err.Error()}
	}
	display, err := prefs.Load(path)
	if err != nil {
		return nil, []string{err.Error()}
	}
	return &display, nil
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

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
