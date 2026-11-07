package paths_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/paths"
)

func TestSocketStaysUnderHomeWhenShort(t *testing.T) {
	home := filepath.Join(t.TempDir(), "agent")
	socket := paths.Layout{Home: home}.Socket("team")
	require.Equal(t, filepath.Join(home, "run"), filepath.Dir(socket))
	require.True(t, strings.HasSuffix(socket, ".sock"))
}

func TestSocketFallsBackForLongHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows temp dir layout and AF_UNIX namespace differ")
	}
	home := filepath.Join(t.TempDir(), strings.Repeat("x", 120), "dot-agents")
	socket := paths.Layout{Home: home}.Socket("team-one")

	require.LessOrEqual(t, len(socket), 104, "unix socket paths are limited")
	require.NotContains(t, socket, home, "a long home must not leak into the socket path")
	require.Equal(t, os.TempDir(), filepath.Dir(filepath.Dir(socket)))
	require.True(t, strings.HasPrefix(filepath.Base(filepath.Dir(socket)), "dot-agents-"))

	info, err := os.Stat(filepath.Dir(socket))
	require.NoError(t, err, "Socket prepares the fallback directory")
	require.Equal(t, os.FileMode(0o700), info.Mode().Perm(), "the socket directory is private")

	// Two teams, and the same team under another home, must not share a socket.
	other := paths.Layout{Home: home}.Socket("team-two")
	require.NotEqual(t, socket, other)
	elsewhere := paths.Layout{Home: home + "-b"}.Socket("team-one")
	require.NotEqual(t, socket, elsewhere)
	require.Equal(t, socket, paths.Layout{Home: home}.Socket("team-one"), "paths are stable")
}
