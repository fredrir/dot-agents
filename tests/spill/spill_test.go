package spill_test

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/spill"
)

func TestShortTextPassesThrough(t *testing.T) {
	s := spill.New(t.TempDir(), 100, 10)
	result, err := s.Cap("agent", "hello")
	require.NoError(t, err)
	require.Equal(t, spill.Result{Text: "hello"}, result)
}

func TestLineLimitSpillsFullText(t *testing.T) {
	dir := t.TempDir()
	s := spill.New(dir, 1000, 3)
	text := "a\nb\nc\nd\ne"
	result, err := s.Cap("agent/one", text)
	require.NoError(t, err)
	require.True(t, result.Truncated)
	require.True(t, strings.HasPrefix(result.Text, "a\nb\nc\n\n[truncated: 3 of 5 lines"))
	require.Contains(t, result.Text, result.Path)
	saved, err := os.ReadFile(result.Path)
	require.NoError(t, err)
	require.Equal(t, text, string(saved))
}

func TestByteLimitKeepsRuneBoundaries(t *testing.T) {
	s := spill.New(t.TempDir(), 5, 100)
	result, err := s.Cap("agent", "ééééé")
	require.NoError(t, err)
	require.True(t, result.Truncated)
	require.True(t, strings.HasPrefix(result.Text, "éé\n\n[truncated:"))
}

func TestSpillFilesAreUnique(t *testing.T) {
	s := spill.New(t.TempDir(), 1, 1)
	first, err := s.Cap("x", "first\nline")
	require.NoError(t, err)
	second, err := s.Cap("x", "second\nline")
	require.NoError(t, err)
	require.NotEqual(t, first.Path, second.Path)
}
