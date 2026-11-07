package tools_test

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tools"
)

// runWithin fails the test instead of hanging forever when a tool touches a
// FIFO or device without checking its type first.
func runWithin(t *testing.T, ws tools.Workspace, name string, args any, timeout time.Duration) tools.Result {
	t.Helper()
	raw, err := json.Marshal(args)
	require.NoError(t, err)
	tool := find(t, ws, name)
	done := make(chan tools.Result, 1)
	go func() { done <- tool.Run(context.Background(), raw) }()
	select {
	case result := <-done:
		return result
	case <-time.After(timeout):
		t.Fatalf("%s did not return within %s", name, timeout)
		return tools.Result{}
	}
}

func makeFIFO(t *testing.T, path string) string {
	t.Helper()
	require.NoError(t, syscall.Mkfifo(path, 0o600))
	return path
}

func requireDevice(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil || info.Mode()&os.ModeDevice == 0 {
		t.Skipf("%s is not available as a device", path)
	}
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

func TestReadTruncatesHugeSingleLine(t *testing.T) {
	dir := t.TempDir()
	huge := strings.Repeat("x", 2<<20)
	files(t, dir, map[string]string{"huge.txt": huge + "\ntail\n"})
	result := runWithin(t, tools.Workspace{Cwd: dir}, "read", map[string]any{"path": "huge.txt"}, 5*time.Second)
	require.False(t, result.IsError)
	require.Equal(t, "2 lines", result.Summary)
	require.Less(t, len(result.Text), 10_000, "the 2 MiB line must not be returned whole")
	require.Contains(t, result.Text, "     1\t"+strings.Repeat("x", 2000)+"...\n")
	require.Contains(t, result.Text, "     2\ttail")
}

func TestReadStopsAtByteLimit(t *testing.T) {
	dir := t.TempDir()
	line := strings.Repeat("x", 1<<20)
	content := strings.Repeat(line+"\n", 17)
	files(t, dir, map[string]string{"big.txt": content})
	result := runWithin(t, tools.Workspace{Cwd: dir}, "read", map[string]any{"path": "big.txt"}, 10*time.Second)
	require.False(t, result.IsError)
	require.Contains(t, result.Text, "stopped at the 16 MiB read limit")
	require.Contains(t, result.Text, "file continues")
}

// countingContext reports cancellation after a fixed number of Err calls, so
// a test can exercise a cancellation check inside the read loop deterministically.
type countingContext struct {
	context.Context
	mu    sync.Mutex
	calls int
	allow int
}

func (c *countingContext) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	if c.calls > c.allow {
		return context.Canceled
	}
	return nil
}

func TestReadHonorsContextCancellation(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"a.txt": numberedLines(100)})
	ctx := &countingContext{Context: context.Background(), allow: 3}
	result := runContext(ctx, t, tools.Workspace{Cwd: dir}, "read", map[string]any{"path": "a.txt"})
	require.True(t, result.IsError)
	require.Contains(t, result.Text, "read cancelled")
	require.Contains(t, result.Text, "context canceled")
}

func TestReadFollowsSymlinkToRegularAndRejectsDeviceLink(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"target.txt": "hello\n"})
	require.NoError(t, os.Symlink("target.txt", filepath.Join(dir, "link.txt")))
	requireDevice(t, "/dev/null")
	require.NoError(t, os.Symlink("/dev/null", filepath.Join(dir, "null-link")))

	ws := tools.Workspace{Cwd: dir}
	result := runWithin(t, ws, "read", map[string]any{"path": "link.txt"}, 2*time.Second)
	require.False(t, result.IsError)
	require.Equal(t, "     1\thello", result.Text)

	result = runWithin(t, ws, "read", map[string]any{"path": "null-link"}, 2*time.Second)
	require.Equal(t, tools.Result{Text: "not a regular file: null-link (character device)", IsError: true}, result)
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

func TestEditRejectsHugeRegularFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "big.txt")
	require.NoError(t, os.WriteFile(path, []byte("x"), 0o644))
	require.NoError(t, os.Truncate(path, 16<<20+1))
	result := run(t, tools.Workspace{Cwd: dir}, "edit", map[string]any{
		"path": "big.txt", "old_string": "x", "new_string": "y",
	})
	require.Equal(t, tools.Result{
		Text:    "file too large: big.txt (16777217 bytes; limit 16777216 bytes)",
		IsError: true,
	}, result)
}

func TestEditFollowsSymlinkToRegularFile(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"target.txt": "hello\n"})
	link := filepath.Join(dir, "link.txt")
	require.NoError(t, os.Symlink("target.txt", link))
	result := run(t, tools.Workspace{Cwd: dir}, "edit", map[string]any{
		"path": "link.txt", "old_string": "hello", "new_string": "bye",
	})
	require.False(t, result.IsError)
	saved, err := os.ReadFile(filepath.Join(dir, "target.txt"))
	require.NoError(t, err)
	require.Equal(t, "bye\n", string(saved))
	info, err := os.Lstat(link)
	require.NoError(t, err)
	require.NotZero(t, info.Mode()&os.ModeSymlink, "the link itself stays in place")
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

func TestWriteFollowsSymlinkToRegularFile(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"target.txt": "old"})
	link := filepath.Join(dir, "link.txt")
	require.NoError(t, os.Symlink("target.txt", link))
	result := run(t, tools.Workspace{Cwd: dir}, "write", map[string]any{"path": "link.txt", "content": "new"})
	require.False(t, result.IsError)
	saved, err := os.ReadFile(filepath.Join(dir, "target.txt"))
	require.NoError(t, err)
	require.Equal(t, "new", string(saved))
	info, err := os.Lstat(link)
	require.NoError(t, err)
	require.NotZero(t, info.Mode()&os.ModeSymlink, "the link itself stays in place")
}
