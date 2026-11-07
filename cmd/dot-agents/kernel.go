package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/fredrir/dot-agents/internal/api"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/runtime/pirpc"
	"github.com/fredrir/dot-agents/internal/store"
)

type kernelCmd struct {
	Team string `required:"" help:"Root pi session id."`
	Cwd  string `required:"" help:"Root working directory."`
}

func kernelStartConfig() (token string, settingsJSON []byte, bridgeEntry string, launcher kernel.Launcher, err error) {
	token = os.Getenv(kernel.EnvRootToken)
	if token == "" {
		return "", nil, "", kernel.Launcher{}, fmt.Errorf("%s is required to start the kernel", kernel.EnvRootToken)
	}
	settingsJSON = []byte(os.Getenv(kernel.EnvSettingsJSON))
	bridgeEntry = os.Getenv(kernel.EnvBridgeEntry)
	if raw := os.Getenv(kernel.EnvLauncherJSON); raw != "" {
		if err := json.Unmarshal([]byte(raw), &launcher); err != nil {
			return "", nil, "", kernel.Launcher{}, fmt.Errorf("parse %s: %w", kernel.EnvLauncherJSON, err)
		}
	}
	// Children inherit the kernel's environment. Clear root-only configuration
	// before any child process starts so a subagent cannot read the token.
	for _, key := range []string{kernel.EnvRootToken, kernel.EnvSettingsJSON, kernel.EnvBridgeEntry, kernel.EnvLauncherJSON} {
		if err := os.Unsetenv(key); err != nil {
			return "", nil, "", kernel.Launcher{}, fmt.Errorf("clear %s: %w", key, err)
		}
	}
	return token, settingsJSON, bridgeEntry, launcher, nil
}

func (c *kernelCmd) Run(e env) (err error) {
	if err := paths.Ensure(e.layout.Home, e.layout.Logs()); err != nil {
		return err
	}
	rootToken, settingsJSON, bridgeEntry, launcher, err := kernelStartConfig()
	if err != nil {
		return err
	}
	logFile, err := os.OpenFile(filepath.Join(e.layout.Logs(), "kernel.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open log: %w", err)
	}
	defer func() { err = errors.Join(err, logFile.Close()) }()
	logger := slog.New(slog.NewJSONHandler(logFile, nil)).With("team", c.Team)

	db, err := store.Open(e.ctx, e.layout.Database())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()

	socket := e.layout.Socket(c.Team)
	k := kernel.New(kernel.Options{
		Team: c.Team, Cwd: c.Cwd, Socket: socket, Store: db, Layout: e.layout, Logger: logger,
		RootToken: rootToken, SettingsJSON: settingsJSON, BridgeEntry: bridgeEntry, Launcher: launcher,
		NewRuntime: func(l kernel.Launcher) runtime.Runtime {
			return pirpc.Runtime{Launcher: pirpc.Launcher{Command: l.Command, Args: l.Args}}
		},
	})
	if err := k.Start(e.ctx); err != nil {
		return err
	}

	var once sync.Once
	shutdown := func() { once.Do(func() { k.Shutdown(context.WithoutCancel(e.ctx)) }) }
	server, err := api.Listen(socket, api.NewHandler(k, shutdown))
	if err != nil {
		shutdown()
		return err
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve() }()
	if err := json.NewEncoder(os.Stdout).Encode(map[string]string{"socket": socket}); err != nil {
		shutdown()
		return fmt.Errorf("announce socket: %w", err)
	}
	logger.Info("kernel listening", "socket", socket)

	// The root pi process holds our stdin; EOF means it is gone.
	parentGone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(parentGone)
	}()

	var serveErr error
	select {
	case <-e.ctx.Done():
	case <-parentGone:
	case <-k.Done():
	case serveErr = <-served:
	}
	shutdown()
	closeErr := server.Close(context.WithoutCancel(e.ctx))
	logger.Info("kernel stopped")
	return errors.Join(serveErr, closeErr)
}
