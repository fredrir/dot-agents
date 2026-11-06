package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
)

const valid = `{
  "model": "ntnu/deepseek-ai/DeepSeek-V4",
  "thinking": "high",
  "providers": {
    "ntnu": {
      "api": "openai-responses",
      "baseUrl": "https://llm.example.com/v1",
      "apiKey": "$NTNU_KEY",
      "models": [{ "id": "deepseek-ai/DeepSeek-V4", "contextWindow": 1000, "thinking": ["low", "high"] }]
    }
  },
  "subagents": { "maxDepth": 2 }
}`

func write(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

func TestLoadResolvesModelIDsContainingSlashes(t *testing.T) {
	file, err := config.Load(write(t, valid))
	require.NoError(t, err)
	provider, model, err := file.Lookup("ntnu/deepseek-ai/DeepSeek-V4")
	require.NoError(t, err)
	require.Equal(t, config.APIResponses, provider.API)
	require.Equal(t, int64(1000), model.ContextWindow)
	require.Equal(t, []string{"ntnu/deepseek-ai/DeepSeek-V4"}, file.Refs())
	require.JSONEq(t, `{"maxDepth": 2}`, string(file.Subagents))
}

func TestLoadUsesDefaultsWhenFileIsMissing(t *testing.T) {
	for _, name := range []string{"settings.json", "missing/settings.json"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			file, err := config.Load(path)
			require.NoError(t, err)
			settings, warnings := config.Parse(file.Subagents)
			require.Empty(t, warnings)
			require.Equal(t, config.Defaults(), settings)
			_, err = os.Stat(path)
			require.ErrorIs(t, err, os.ErrNotExist)
		})
	}
}

func TestLoadReportsReadErrors(t *testing.T) {
	_, err := config.Load(t.TempDir())
	require.ErrorContains(t, err, "read config")
}

func TestLoadRejectsMalformedJSON(t *testing.T) {
	path := write(t, `{"model":`)
	_, err := config.Load(path)
	require.ErrorContains(t, err, path)
}

func TestLoadRejectsUnknownFields(t *testing.T) {
	_, err := config.Load(write(t, `{"model":"a/b","providers":{},"colour":"blue"}`))
	require.ErrorContains(t, err, "colour")
}

func TestLoadListsEveryProblem(t *testing.T) {
	_, err := config.Load(write(t, `{
	  "model": "p/missing",
	  "thinking": "loud",
	  "providers": { "p": { "api": "grpc", "baseUrl": "", "models": [{ "id": "m", "thinking": ["off"] }, { "id": "m" }] } }
	}`))
	for _, want := range []string{"api: must be one of", "baseUrl: required", "duplicate m", "unknown level off", "unknown model p/missing", "thinking: must be one of"} {
		require.ErrorContains(t, err, want)
	}
}

func TestDefaultPathHonoursOverrides(t *testing.T) {
	t.Setenv(config.EnvConfig, "/custom/settings.json")
	path, err := config.DefaultPath()
	require.NoError(t, err)
	require.Equal(t, "/custom/settings.json", path)
	t.Setenv(config.EnvConfig, "")
	t.Setenv("XDG_CONFIG_HOME", "/xdg")
	path, err = config.DefaultPath()
	require.NoError(t, err)
	require.Equal(t, "/xdg/dot-agents/settings.json", path)
}
