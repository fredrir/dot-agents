package api_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/api"
)

// Listen must tighten an existing socket directory: os.MkdirAll leaves the
// mode of a pre-existing "run" directory alone, and the socket is only as
// private as that directory.
func TestListenTightensSocketDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows mode bits are advisory")
	}
	dir := filepath.Join(t.TempDir(), "run")
	require.NoError(t, os.Mkdir(dir, 0o755))
	require.NoError(t, os.Chmod(dir, 0o755))

	server, err := api.Listen(filepath.Join(dir, "kernel.sock"), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = server.Close(context.Background()) })

	info, err := os.Stat(dir)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
}
