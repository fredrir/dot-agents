package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/alecthomas/kong"

	"github.com/fredrir/dot-agents/internal/paths"
)

type cli struct {
	Chat    chatCmd    `cmd:"" default:"withargs" help:"Open dot-agents."`
	Config  configCmd  `cmd:"" help:"Inspect or create configuration."`
	Agent   agentCmd   `cmd:"" hidden:"" help:"Run one native subagent for the kernel."`
	Kernel  kernelCmd  `cmd:"" hidden:"" help:"Run the kernel for one root pi session."`
	Ls      lsCmd      `cmd:"" help:"List teams and agents."`
	Context contextCmd `cmd:"" help:"Show what an agent's model receives."`
	Pin     pinCmd     `cmd:"" help:"Pin text into an agent's context."`
	Unpin   unpinCmd   `cmd:"" help:"Remove a pin."`
	Pins    pinsCmd    `cmd:"" help:"List an agent's pins."`
}

type env struct {
	ctx    context.Context
	layout paths.Layout
}

func main() {
	var app cli
	parsed := kong.Parse(&app, kong.Name("dot-agents"), kong.UsageOnError())
	if err := run(parsed); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(parsed *kong.Context) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	layout, err := paths.Default()
	if err != nil {
		return err
	}
	return parsed.Run(env{ctx: ctx, layout: layout})
}
