// Command dot-agents is the kernel behind the pi extension, which starts and stops it.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/fredrir/dot-agents/config"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/server"
)

func main() {
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String("config", "", "path of dot-agents.json")
	sessionDir := flag.String("session-dir", "", "directory for the workers' sessions")
	flag.Usage = func() {
		_, _ = fmt.Fprintln(os.Stderr, "usage: dot-agents -config FILE -session-dir DIR -- PI [ARG...]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *configPath == "" || *sessionDir == "" || flag.NArg() == 0 {
		flag.Usage()
		return errors.New("missing arguments")
	}
	settings, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "dot-agents-") // only this user can open it
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	socket := filepath.Join(dir, "kernel.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}

	k := kernel.New(kernel.Options{
		Config: settings, Pi: flag.Args(), Cwd: cwd, SessionDir: *sessionDir, Socket: socket,
	})
	defer k.Close()
	failed := make(chan error, 1)
	go func() { failed <- http.Serve(listener, server.Handler(k)) }()
	if err := json.NewEncoder(os.Stdout).Encode(map[string]string{"socket": socket, "agent": k.LeadID()}); err != nil {
		return err
	}

	// The lead holds the other end of stdin, so it closes when the lead is gone.
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		failed <- nil
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	select {
	case err := <-failed:
		return err
	case <-stop:
		return nil
	}
}
