package config_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
)

func saveable(model string) config.File {
	return config.File{
		Model: "p/" + model, Thinking: "high",
		Providers: map[string]config.Provider{
			"p": {
				API: config.APIResponses, BaseURL: "https://llm.example.test/v1", APIKey: "$P_KEY",
				Models: []config.Model{{ID: model, ContextWindow: 128000, MaxTokens: 4096}},
			},
		},
		Subagents: json.RawMessage(`{"maxDepth":2}`),
	}
}

func TestSaveWritesValidConfigAtomically(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "dot-agents")
	path := filepath.Join(dir, "settings.json")
	file := saveable("model-a")

	require.NoError(t, config.Save(path, file))

	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	dirInfo, err := os.Stat(dir)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm())

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.True(t, strings.HasSuffix(string(raw), "\n"))

	loaded, err := config.Load(path)
	require.NoError(t, err)
	require.Equal(t, "p/model-a", loaded.Model)
	require.Equal(t, "high", loaded.Thinking)
	require.Equal(t, "$P_KEY", loaded.Providers["p"].APIKey)
	require.Equal(t, file.Providers["p"].Models, loaded.Providers["p"].Models)
	require.JSONEq(t, `{"maxDepth":2}`, string(loaded.Subagents))

	temps, err := filepath.Glob(filepath.Join(dir, ".settings.json.*.tmp"))
	require.NoError(t, err)
	require.Empty(t, temps)
}

func TestSaveRejectsInvalidConfigWithoutTouchingTheFile(t *testing.T) {
	path := write(t, valid)
	before, err := os.ReadFile(path)
	require.NoError(t, err)

	err = config.Save(path, config.File{})
	require.ErrorContains(t, err, "providers")
	require.ErrorContains(t, err, "model")

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

func TestSaveReplacesAnExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	require.NoError(t, config.Save(path, saveable("model-a")))
	require.NoError(t, config.Save(path, saveable("model-b")))

	loaded, err := config.Load(path)
	require.NoError(t, err)
	require.Equal(t, "p/model-b", loaded.Model)

	temps, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".settings.json.*.tmp"))
	require.NoError(t, err)
	require.Empty(t, temps)
}

func TestSaveRejectsAnEmptyPath(t *testing.T) {
	for _, path := range []string{"", "."} {
		err := config.Save(path, saveable("model-a"))
		require.ErrorContains(t, err, "path", path)
	}
}

func TestSaveReportsDirectoryErrors(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("not a directory"), 0o600))
	err := config.Save(filepath.Join(blocker, "settings.json"), saveable("model-a"))
	require.ErrorContains(t, err, "create")
}
