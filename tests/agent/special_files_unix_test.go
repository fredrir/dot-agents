//go:build unix

package agent_test

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
)

func TestSnapshotSkipsSpecialFiles(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "sub"), 0o755))

	var calls []llm.Part
	var wants []string
	if _, err := os.Stat("/dev/zero"); err == nil {
		calls = append(calls, call("c1", "edit", `{"path":"/dev/zero","old_string":"a","new_string":"b"}`))
		wants = append(wants, "character device")
		require.NoError(t, os.Symlink("/dev/zero", filepath.Join(dir, "zero-link")))
		calls = append(calls, call("c2", "edit", `{"path":"zero-link","old_string":"a","new_string":"b"}`))
		wants = append(wants, "character device")
	}
	calls = append(calls,
		call("c3", "edit", `{"path":"pipe","old_string":"a","new_string":"b"}`),
		call("c4", "edit", `{"path":"sub","old_string":"a","new_string":"b"}`),
	)
	wants = append(wants, "named pipe", "cannot snapshot directory")

	r := newSafety(t, safetyArgs{
		dir: dir, mode: agent.ModeAuto,
		steps: []step{{calls: calls}, {text: "done"}},
	})
	r.submit("touch special files")
	r.settled(t, 1)

	checkpoints := r.agent.Checkpoints()
	require.Len(t, checkpoints, len(calls))
	for i, cp := range checkpoints {
		require.True(t, cp.Unreversible, cp.Path)
		require.Contains(t, cp.Detail, wants[i], cp.Path)
		if wants[i] == "cannot snapshot directory" {
			continue
		}
		require.Contains(t, cp.Detail, "not a regular file", cp.Path)
		require.Contains(t, cp.Detail, "changes cannot be undone", cp.Path)
	}
	if len(checkpoints) > 2 {
		require.True(t, strings.HasSuffix(checkpoints[2].Path, "pipe"))
	}
}
