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

func TestLoadReportsMissingFile(t *testing.T) {
	_, err := config.Load(filepath.Join(t.TempDir(), "absent.json"))
	require.ErrorContains(t, err, "config not found")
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
