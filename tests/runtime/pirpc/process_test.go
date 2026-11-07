package pirpc_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/runtime/pirpc"
)

// fakePi raises one confirm dialog, records the response it gets, and exits when stdin closes.
const fakePi = `out="$1"
printf '%s\n' '{"type":"extension_ui_request","id":"ui-1","method":"confirm","title":"Run?","message":"rm it","timeout":3000}'
while IFS= read -r line; do
  case "$line" in *extension_ui_response*) printf '%s\n' "$line" > "$out" ;; esac
done
`

func start(t *testing.T, forward bool) (runtime.Process, string) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "pi.sh")
	require.NoError(t, os.WriteFile(script, []byte(fakePi), 0o600))
	out := filepath.Join(dir, "response.json")
	rt := pirpc.Runtime{Launcher: pirpc.Launcher{Command: "/bin/sh", Args: []string{script, out}}}
	proc, err := rt.Start(context.Background(), runtime.Spec{
		Cwd: dir, SessionDir: filepath.Join(dir, "sessions"), ForwardDialogs: forward,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = proc.Stop(context.Background()) })
	return proc, out
}

func nextDialog(t *testing.T, proc runtime.Process) *runtime.Dialog {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case event := <-proc.Events():
			if event.Kind == runtime.EventDialog {
				return event.Dialog
			}
		case <-timeout:
			t.Fatal("no dialog event")
		}
	}
}

func eventuallyResponse(t *testing.T, out string) string {
	t.Helper()
	var response []byte
	require.Eventually(t, func() bool {
		var err error
		response, err = os.ReadFile(out)
		return err == nil && len(response) > 0
	}, 5*time.Second, 10*time.Millisecond)
	return string(response)
}

func TestForwardsDialogAndWritesAnswer(t *testing.T) {
	proc, out := start(t, true)
	dialog := nextDialog(t, proc)
	require.Equal(t, runtime.Dialog{
		RequestID: "ui-1", Method: "confirm", Title: "Run?", Message: "rm it", TimeoutMS: 3000,
	}, *dialog)
	yes := true
	require.NoError(t, proc.AnswerDialog("ui-1", runtime.Answer{Confirmed: &yes}))
	require.JSONEq(t, `{"type":"extension_ui_response","id":"ui-1","confirmed":true}`, eventuallyResponse(t, out))
}

func TestCancelsDialogWhenNotForwarding(t *testing.T) {
	_, out := start(t, false)
	require.JSONEq(t, `{"type":"extension_ui_response","id":"ui-1","cancelled":true}`, eventuallyResponse(t, out))
}

// burstPi raises every dialog request at once, before it reads stdin, so the
// first requests are read while Start is still publishing the child process.
// The old code dereferenced a nil proc there; the deterministic proof lives in
// internal/runtime/pirpc/process_test.go, this keeps the real path covered.
const burstPi = `out="$1"
i=0
while [ "$i" -lt 32 ]; do
  printf '{"type":"extension_ui_request","id":"ui-%s","method":"confirm","title":"Run?","message":"rm it","timeout":3000}\n' "$i"
  i=$((i + 1))
done
while IFS= read -r line; do
  case "$line" in *extension_ui_response*) printf '%s\n' "$line" >> "$out" ;; esac
done
`

func TestCancelsDialogBurstDuringStartup(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "pi.sh")
	require.NoError(t, os.WriteFile(script, []byte(burstPi), 0o600))
	out := filepath.Join(dir, "response.json")
	rt := pirpc.Runtime{Launcher: pirpc.Launcher{Command: "/bin/sh", Args: []string{script, out}}}
	proc, err := rt.Start(context.Background(), runtime.Spec{
		Cwd: dir, SessionDir: filepath.Join(dir, "sessions"), ForwardDialogs: false,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = proc.Stop(context.Background()) })
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(out)
		return err == nil && len(strings.Split(strings.TrimSpace(string(data)), "\n")) == 32
	}, 5*time.Second, 10*time.Millisecond)
	data, err := os.ReadFile(out)
	require.NoError(t, err)
	for i, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var response struct {
			Type      string `json:"type"`
			ID        string `json:"id"`
			Cancelled bool   `json:"cancelled"`
		}
		require.NoError(t, json.Unmarshal([]byte(line), &response))
		require.Equal(t, "extension_ui_response", response.Type)
		require.Equal(t, fmt.Sprintf("ui-%d", i), response.ID)
		require.True(t, response.Cancelled)
	}
}
