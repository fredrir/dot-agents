package main

import (
	"cmp"
	"crypto/sha256"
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
	"strings"
	"syscall"
	"time"

	"github.com/fredrir/dot-agents/config"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/mcp"
	"github.com/fredrir/dot-agents/internal/server"
)

func main() {
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	args := os.Args[1:]
	mode := ""
	if len(args) > 0 && (args[0] == "mcp" || args[0] == "channel") {
		mode, args = args[0], args[1:]
	}
	home := agentDir()
	configPath := flag.String("config", filepath.Join(home, "dot-agents.json"), "settings")
	sessionDir := flag.String("session-dir", filepath.Join(home, "dot-agents"), "directory for the workers of all projects")
	flag.Usage = func() {
		_, _ = fmt.Fprintln(os.Stderr, "usage: dot-agents [mcp | channel] [-config FILE] [-session-dir DIR] [-- PI [ARG...]]")
		flag.PrintDefaults()
	}
	_ = flag.CommandLine.Parse(args)
	pi := flag.Args()
	if len(pi) == 0 {
		pi = []string{"pi"}
	}
	cwd, err := syscall.Getwd()
	if err != nil {
		return err
	}
	project := filepath.Join(*sessionDir, fmt.Sprintf("%s-%.4x", filepath.Base(cwd), sha256.Sum256([]byte(cwd))))
	lead := owner()
	if mode == "channel" {
		if lead == "" {
			return errors.New("dot-agents channel only works as an MCP server of Claude Code")
		}
		unread := func(since time.Time) []kernel.Message { return kernel.Unread(project, lead, since) }
		return mcp.Channel(unread, os.Stdin, os.Stdout)
	}
	settings, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "dot-agents-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	socket := filepath.Join(dir, "kernel.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}

	k, err := kernel.New(kernel.Options{
		Config: settings, Pi: pi, Cwd: cwd, Owner: lead,
		SessionDir: project, Socket: socket,
	})
	if err != nil {
		return err
	}
	defer k.Close()
	failed := make(chan error, 1)
	go func() { failed <- http.Serve(listener, server.Handler(k)) }()
	if mode == "mcp" {
		go func() { failed <- mcp.Serve(k, os.Stdin, os.Stdout) }()
	} else {
		hello := map[string]string{"socket": socket, "agent": k.LeadID()}
		if err := json.NewEncoder(os.Stdout).Encode(hello); err != nil {
			return err
		}
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			failed <- nil
		}()
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	select {
	case err := <-failed:
		return err
	case <-stop:
		return nil
	}
}

// owner also removes the id from the environment, because a lead that a worker starts is another session.
func owner() string {
	id := os.Getenv(kernel.EnvOwner)
	if os.Getenv("CLAUDE_PROJECT_DIR") != "" { // Set for the servers of Claude Code, not for what its shell runs.
		id = cmp.Or(id, os.Getenv("CLAUDE_CODE_SESSION_ID"))
	}
	_, _ = os.Unsetenv(kernel.EnvOwner), os.Unsetenv("CLAUDE_CODE_SESSION_ID")
	return id
}

func agentDir() string {
	dir := cmp.Or(os.Getenv("PI_CODING_AGENT_DIR"), "~/.pi/agent")
	if rest, ok := strings.CutPrefix(dir, "~/"); ok {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, rest)
	}
	return dir
}
