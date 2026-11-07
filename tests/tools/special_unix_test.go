//go:build unix

package tools_test

import (
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tools"
)

// Unix special files (FIFOs, sockets, device nodes) are rejected by the file
// tools instead of being opened, so a read or edit cannot block forever. These
// tests need mkfifo and /dev; Windows has no equivalent and compiles only the
// regular-file tests.

func makeFIFO(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, syscall.Mkfifo(path, 0o600))
}

func TestReadRejectsNonRegularFiles(t *testing.T) {
	dir := t.TempDir()
	makeFIFO(t, filepath.Join(dir, "pipe"))

	socket := filepath.Join(dir, "sock")
	listener, err := net.Listen("unix", socket)
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	requireDevice(t, "/dev/zero")
	requireDevice(t, "/dev/null")

	cases := []struct {
		path string
		want string
	}{
		{"pipe", "not a regular file: pipe (named pipe)"},
		{"sock", "not a regular file: sock (socket)"},
		{"/dev/zero", "not a regular file: /dev/zero (character device)"},
		{"/dev/null", "not a regular file: /dev/null (character device)"},
	}
	ws := tools.Workspace{Cwd: dir}
	for _, c := range cases {
		result := runWithin(t, ws, "read", map[string]any{"path": c.path}, 2*time.Second)
		require.True(t, result.IsError, c.path)
		require.Equal(t, c.want, result.Text, c.path)
	}
}

func TestEditRejectsNonRegularFiles(t *testing.T) {
	dir := t.TempDir()
	makeFIFO(t, filepath.Join(dir, "pipe"))
	files(t, dir, map[string]string{"sub/x.txt": "x"})
	requireDevice(t, "/dev/null")
	require.NoError(t, os.Symlink("/dev/null", filepath.Join(dir, "null-link")))

	cases := []struct {
		path string
		want string
	}{
		{"pipe", "not a regular file: pipe (named pipe)"},
		{"sub", "is a directory: sub"},
		{"/dev/null", "not a regular file: /dev/null (character device)"},
		{"null-link", "not a regular file: null-link (character device)"},
	}
	ws := tools.Workspace{Cwd: dir}
	for _, c := range cases {
		result := runWithin(t, ws, "edit", map[string]any{
			"path": c.path, "old_string": "x", "new_string": "y",
		}, 2*time.Second)
		require.Equal(t, tools.Result{Text: c.want, IsError: true}, result, c.path)
	}
}

func TestWriteRejectsNonRegularTargets(t *testing.T) {
	dir := t.TempDir()
	makeFIFO(t, filepath.Join(dir, "pipe"))
	requireDevice(t, "/dev/null")
	requireDevice(t, "/dev/zero")
	require.NoError(t, os.Symlink("/dev/null", filepath.Join(dir, "null-link")))

	cases := []struct {
		path string
		want string
	}{
		{"pipe", "not a regular file: pipe (named pipe)"},
		{"/dev/null", "not a regular file: /dev/null (character device)"},
		{"/dev/zero", "not a regular file: /dev/zero (character device)"},
		{"null-link", "not a regular file: null-link (character device)"},
	}
	ws := tools.Workspace{Cwd: dir}
	for _, c := range cases {
		result := runWithin(t, ws, "write", map[string]any{"path": c.path, "content": "boom"}, 2*time.Second)
		require.Equal(t, tools.Result{Text: c.want, IsError: true}, result, c.path)
	}
}
