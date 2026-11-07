package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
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
	Command string `json:"command" jsonschema:"Command to run with bash -c"`
	Timeout int    `json:"timeout,omitempty" jsonschema:"Timeout in seconds, default 120, max 600"`
}

func (bash) Spec() llm.ToolSpec {
	return spec[bashArgs]("bash", "Run a bash command in the working directory and return its combined stdout and stderr. "+
		"Each call starts a fresh shell, so cd and exported variables do not persist. "+
		"Stdin is empty, so interactive prompts fail. Long output is truncated and saved to a file named in the result.")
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
		return Failure("command required")
	}
	if args.Timeout <= 0 {
		args.Timeout = defaultBashTimeout
	}
	timeout := min(args.Timeout, maxBashTimeout)

	output := &capture{}
	cmd := exec.Command("/bin/bash", "-c", args.Command)
	cmd.Dir = t.ws.Cwd
	cmd.Env = toolEnvironment()
	cmd.Stdout, cmd.Stderr = output, output
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = pipeGrace
	if err := cmd.Start(); err != nil {
		return Failure("start bash: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	timer := time.NewTimer(time.Duration(timeout) * time.Second)
	defer timer.Stop()
	var stop interruption
	select {
	case err = <-done:
	case <-timer.C:
		stop = interruption{fmt.Sprintf("timed out after %ds", timeout), "timed out"}
		err = terminate(cmd.Process.Pid, done)
	case <-ctx.Done():
		stop = interruption{"cancelled", "cancelled"}
		err = terminate(cmd.Process.Pid, done)
	}
	if cmd.ProcessState == nil {
		return Failure("bash: %v", err)
	}
	return t.result(output, exitCode(cmd.ProcessState), stop)
}

type interruption struct{ text, summary string }

// toolEnvironment keeps the user's normal shell environment but removes every
// DOT_AGENTS_* entry. Those variables carry the kernel socket, member identity,
// lease epoch and root token; a tool subprocess must not be able to attach as
// root or impersonate another agent.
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
		parts = append(parts, fmt.Sprintf("[%d more bytes discarded]", output.dropped))
	}
	summary := "ok"
	switch {
	case stop.text != "":
		parts = append(parts, stop.text)
		summary = stop.summary
	case code != 0:
		parts = append(parts, fmt.Sprintf("exit code %d", code))
		summary = fmt.Sprintf("exit %d", code)
	}
	if len(parts) == 0 {
		parts = append(parts, "no output")
	}
	return Result{Text: strings.Join(parts, "\n\n"), Summary: summary, IsError: stop.text != "" || code != 0}
}

func terminate(pid int, done <-chan error) error {
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	grace := time.NewTimer(killGrace)
	defer grace.Stop()
	select {
	case err := <-done:
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		return err
	case <-grace.C:
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		return <-done
	}
}

func exitCode(state *os.ProcessState) int {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return state.ExitCode()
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
