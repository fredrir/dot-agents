package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

func requireDevice(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil || info.Mode()&os.ModeDevice == 0 {
		t.Skipf("%s is not available as a device", path)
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
