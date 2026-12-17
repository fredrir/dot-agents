package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/internal/llm"
)

const (
	defaultBashTimeout = 120
	maxBashTimeout     = 600
	killGrace          = 2 * time.Second
	pipeGrace          = time.Second
	maxCaptureBytes    = 16 << 20
)

type bash struct{ ws Workspace }

type bashArgs struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
}

func (bash) Spec() llm.ToolSpec {
	return spec[bashArgs]("bash")
}

func (bash) Label(raw json.RawMessage) string {
	return label(raw, func(args bashArgs) string {
		first, _, _ := strings.Cut(strings.TrimSpace(args.Command), "\n")
		return strings.Join(strings.Fields(first), " ")
	})
}

func (t bash) Run(ctx context.Context, raw json.RawMessage) Result {
	args, err := decode[bashArgs](raw)
	if err != nil {
		return Failure("%v", err)
	}
	if strings.TrimSpace(args.Command) == "" {
		return renderFailure("tool.bash.command_required", nil)
	}
	if args.Timeout <= 0 {
		args.Timeout = defaultBashTimeout
	}
	timeout := min(args.Timeout, maxBashTimeout)

	shell, err := t.ws.shell()
	if err != nil {
		return Failure("%v", err)
	}
	output := &capture{}
	cmd := exec.Command(shell, "-c", args.Command)
	cmd.Dir = t.ws.Cwd
	cmd.Env = toolEnvironment()
	cmd.Stdout, cmd.Stderr = output, output
	configureCommand(cmd)
	cmd.WaitDelay = pipeGrace
	if err := cmd.Start(); err != nil {
		return renderFailure("tool.bash.start_failed", map[string]any{"Err": err})
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	timer := time.NewTimer(time.Duration(timeout) * time.Second)
	defer timer.Stop()
	var stop interruption
	select {
	case err = <-done:
	case <-timer.C:
		stop = interruption{render("tool.bash.timed_out", map[string]any{"Seconds": timeout}), "timed out"}
		err = terminate(cmd.Process.Pid, done)
	case <-ctx.Done():
		stop = interruption{text("tool.bash.cancelled"), "cancelled"}
		err = terminate(cmd.Process.Pid, done)
	}
	if cmd.ProcessState == nil {
		return renderFailure("tool.bash.failed", map[string]any{"Err": err})
	}
	return t.result(output, exitCode(cmd.ProcessState), stop)
}

type interruption struct{ text, summary string }

func toolEnvironment() []string {
	environ := os.Environ()
	env := make([]string, 0, len(environ)+1)
	for _, entry := range environ {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "DOT_AGENTS_") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "NO_COLOR=1")
}

func (t bash) result(output *capture, code int, stop interruption) Result {
	var parts []string
	if text := strings.TrimRight(output.buf.String(), "\n"); text != "" {
		parts = append(parts, t.ws.capOutput("bash", text))
	}
	if output.dropped > 0 {
		parts = append(parts, render("tool.bash.more_bytes_discarded", map[string]any{"Count": output.dropped}))
	}
	summary := "ok"
	switch {
	case stop.text != "":
		parts = append(parts, stop.text)
		summary = stop.summary
	case code != 0:
		parts = append(parts, render("tool.bash.exit_code", map[string]any{"Code": code}))
		summary = fmt.Sprintf("exit %d", code)
	}
	if len(parts) == 0 {
		parts = append(parts, text("tool.bash.no_output"))
	}
	return Result{Text: strings.Join(parts, "\n\n"), Summary: summary, IsError: stop.text != "" || code != 0}
}

type capture struct {
	buf     bytes.Buffer
	dropped int
}

func (c *capture) Write(p []byte) (int, error) {
	kept := min(len(p), max(maxCaptureBytes-c.buf.Len(), 0))
	c.buf.Write(p[:kept])
	c.dropped += len(p) - kept
	return len(p), nil
}
