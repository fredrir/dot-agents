package paths_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/paths"
)

func TestExpandHome(t *testing.T) {
	home, err := os.UserHomeDir()
	require.NoError(t, err)

	cases := map[string]string{
		"~/docs":      filepath.Join(home, "docs"),
		"~":           home,
		"~\\docs":     filepath.Join(home, "docs"),
		"~\\a\\b.txt": filepath.Join(home, "a", "b.txt"),
		"relative/x":  "relative/x",
		"/absolute/x": "/absolute/x",
	}
	for input, want := range cases {
		got, err := paths.ExpandHome(input)
		require.NoError(t, err, input)
		require.Equal(t, want, got, input)
	}

	// An unknown user is left untouched so the caller reports the typed path.
	got, err := paths.ExpandHome("~no-such-user-xyz/file")
	require.NoError(t, err)
	require.Equal(t, "~no-such-user-xyz/file", got)
}
