package config_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
)

func TestDefaultsWhenEmpty(t *testing.T) {
	settings, warnings := config.Parse(nil)
	require.Empty(t, warnings)
	require.Equal(t, config.Defaults(), settings)
	require.Equal(t, 1, settings.MaxDepth)
}

func TestParsesKnownFields(t *testing.T) {
	settings, warnings := config.Parse([]byte(`{
		"concurrency": 20, "maxDepth": 2, "defaultModel": "p/m", "defaultThinking": "max",
		"defaultExtensions": ["~/ext.ts", ""], "piBinary": null
	}`))
	require.Empty(t, warnings)
	require.Equal(t, 20, settings.Concurrency)
	require.Equal(t, 2, settings.MaxDepth)
	require.Equal(t, "p/m", settings.DefaultModel)
	require.Equal(t, "max", settings.DefaultThinking)
	require.Equal(t, []string{"~/ext.ts"}, settings.DefaultExtensions)
	require.True(t, settings.HasExtensions)
}

func TestWarnsAndKeepsDefaultsOnBadValues(t *testing.T) {
	settings, warnings := config.Parse([]byte(`{"concurrency": 0, "defaultThinking": "huge", "agentOverrides": {}, "mystery": 1}`))
	require.Equal(t, config.Defaults().Concurrency, settings.Concurrency)
	require.Empty(t, settings.DefaultThinking)
	require.Equal(t, []string{
		"subagents/agentOverrides ignored: roles were removed",
		"subagents/concurrency must be from 1 through 64",
		"subagents/defaultThinking must be one of off, minimal, low, medium, high, xhigh, max",
		"subagents/mystery unknown",
	}, warnings)
}
