package spill_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/spill"
)

func TestSpillFileNameIsPortable(t *testing.T) {
	dir := t.TempDir()
	s := spill.New(dir, 1, 1)
	label := "weird:*?\"<>|name\nwith\tcontrols/and\\slashes"
	result, err := s.Cap(label, "a\nb")
	require.NoError(t, err)
	require.True(t, result.Truncated)

	name := filepath.Base(result.Path)
	require.NotContains(t, name, ":")
	require.NotContains(t, name, "*")
	require.NotContains(t, name, "?")
	require.NotContains(t, name, `"`)
	require.NotContains(t, name, "<")
	require.NotContains(t, name, ">")
	require.NotContains(t, name, "|")
	require.NotContains(t, name, "\n")
	require.NotContains(t, name, "\t")
	require.NotContains(t, name, "/")
	require.NotContains(t, name, `\`)
	require.True(t, strings.HasPrefix(name, "weird_"), name)
	require.True(t, strings.HasSuffix(name, ".md"), name)
	require.Equal(t, dir, filepath.Dir(result.Path))

	saved, err := os.ReadFile(result.Path)
	require.NoError(t, err)
	require.Equal(t, "a\nb", string(saved))
}

func TestSpillEmptyLabelStillWrites(t *testing.T) {
	s := spill.New(t.TempDir(), 1, 1)
	result, err := s.Cap("/*?*\\", "a\nb")
	require.NoError(t, err)
	require.FileExists(t, result.Path)
}
