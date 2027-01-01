package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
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

const version = "1.0.0"

func main() {
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	args := os.Args[1:]
	mode := ""
	if len(args) > 0 && isMode(args[0]) {
		mode, args = args[0], args[1:]
	}
	opts, specs := bindOptions(agentDir())
	flag.Usage = func() { usage(flag.CommandLine.Output(), specs) }
	_ = flag.CommandLine.Parse(args)
	if opts.help {
		flag.Usage()
		return nil
	}
	if opts.version {
		_, err := fmt.Fprintf(os.Stdout, "%s %s\n", programName, version)
		return err
	}
	if opts.completions != "" {
		return printCompletions(os.Stdout, opts.completions, specs)
	}
	if opts.status {
		return showStatus(os.Stdout, opts.sessionDir)
	}
	pi := flag.Args()
	if len(pi) == 0 {
		pi = []string{piCommand}
	}
	cwd, err := syscall.Getwd()
	if err != nil {
		return err
	}
	project := filepath.Join(opts.sessionDir, fmt.Sprintf("%s-%.4x", filepath.Base(cwd), sha256.Sum256([]byte(cwd))))
	lead := owner()
	if mode == modeChannel {
		if lead == "" {
			return fmt.Errorf("%s %s only works as an MCP server of Claude Code", programName, modeChannel)
		}
		unread := func(since time.Time) []kernel.Message { return kernel.Unread(project, lead, since) }
		return mcp.Channel(unread, os.Stdin, os.Stdout)
	}
	settings, err := config.Load(opts.config)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", programName+"-")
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
	if mode == modeMCP {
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
