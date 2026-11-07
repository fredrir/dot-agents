package native_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/runtime/native"
)

// fakeAgent records its args and stdin, then speaks the wire protocol for one turn.
const fakeAgent = `out="$1"; shift
printf '%s\n' "$*" > "$out.args"
while IFS= read -r line; do
  printf '%s\n' "$line" >> "$out.stdin"
  case "$line" in
    *'"prompt"'*)
      printf '%s\n' '{"type":"session","session":"s-1"}'
      printf '%s\n' '{"type":"run_started"}'
      printf '%s\n' '{"type":"tool_started","toolCallId":"c1","toolName":"read","toolLabel":"internal/very/long/path/that/keeps/going/and/going/main.go"}'
      printf '%s\n' '{"type":"tool_ended","toolCallId":"c1","toolName":"read"}'
      printf '%s\n' '{"type":"assistant","text":"done","stopReason":"stop"}'
      printf '%s\n' '{"type":"settled"}' ;;
    *'"abort"'*) printf '%s\n' '{"type":"settled","aborted":true}' ;;
  esac
done
`

func start(t *testing.T) (runtime.Process, string) {
	t.Helper()
	return startSpec(t, runtime.Spec{SessionID: "agent-1", Model: "p/m", Thinking: "high", Prompt: "do it"})
}

func startSpec(t *testing.T, spec runtime.Spec) (runtime.Process, string) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "agent.sh")
	require.NoError(t, os.WriteFile(script, []byte(fakeAgent), 0o600))
	out := filepath.Join(dir, "out")
	rt := native.Runtime{
		Command: "/bin/sh", Args: []string{script, out},
		Init: func(context.Context, runtime.Spec) (json.RawMessage, error) {
			return json.RawMessage(`{"keys":{"p":"secret"}}`), nil
		},
	}
	spec.Cwd = dir
	proc, err := rt.Start(context.Background(), spec)
	require.NoError(t, err)
	t.Cleanup(func() { _ = proc.Stop(context.Background()) })
	return proc, out
}

func next(t *testing.T, proc runtime.Process) runtime.Event {
	t.Helper()
	select {
	case event := <-proc.Events():
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		return runtime.Event{}
	}
}

func TestRelaysOneTurnAsRuntimeEvents(t *testing.T) {
	proc, out := start(t)
	session := next(t, proc)
	require.Equal(t, runtime.EventSession, session.Kind)
	require.Equal(t, "s-1", session.SessionFile)
	require.Equal(t, runtime.EventRunStarted, next(t, proc).Kind)
	tool := next(t, proc)
	require.Equal(t, runtime.EventToolStarted, tool.Kind)
	require.True(t, strings.HasPrefix(tool.ToolLabel, "read: internal/"))
	require.LessOrEqual(t, len([]rune(tool.ToolLabel)), 60)
	require.Equal(t, runtime.EventToolEnded, next(t, proc).Kind)
	reply := next(t, proc)
	require.Equal(t, runtime.EventAssistant, reply.Kind)
	require.Equal(t, "done", reply.Text)
	require.Equal(t, runtime.EventSettled, next(t, proc).Kind)

	args, err := os.ReadFile(out + ".args")
	require.NoError(t, err)
	require.Equal(t, "--session-id agent-1 --model p/m --thinking high", strings.TrimSpace(string(args)))
	stdin, err := os.ReadFile(out + ".stdin")
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(stdin)), "\n")
	require.JSONEq(t, `{"type":"init","init":{"keys":{"p":"secret"}}}`, lines[0], "credentials travel first, over stdin")
	require.JSONEq(t, `{"type":"prompt","text":"do it"}`, lines[1])
}

func TestAbortAndStop(t *testing.T) {
	proc, _ := start(t)
	for next(t, proc).Kind != runtime.EventSettled {
	}
	require.NoError(t, proc.Abort())
	settled := next(t, proc)
	require.True(t, settled.Aborted)
	require.NoError(t, proc.Stop(context.Background()))
	require.Equal(t, runtime.EventExited, next(t, proc).Kind)
}

func TestModeFlagAtSpawnAndModeCommandOnChange(t *testing.T) {
	proc, out := startSpec(t, runtime.Spec{SessionID: "agent-1", Mode: "plan", Prompt: "do it"})
	require.Eventually(t, func() bool {
		args, err := os.ReadFile(out + ".args")
		return err == nil && strings.TrimSpace(string(args)) == "--session-id agent-1 --mode plan"
	}, 5*time.Second, 10*time.Millisecond)

	setter, ok := proc.(runtime.ModeSetter)
	require.True(t, ok, "native processes accept live mode changes")
	require.NoError(t, setter.SetMode("auto"))
	require.Eventually(t, func() bool {
		stdin, err := os.ReadFile(out + ".stdin")
		return err == nil && strings.Contains(string(stdin), `{"type":"mode","mode":"auto"}`)
	}, 5*time.Second, 10*time.Millisecond)
}
