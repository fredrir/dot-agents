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
	Kernel kernelCmd `cmd:"" help:"Run the kernel for one root pi session."`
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
