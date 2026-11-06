package models_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/models"
)

func file(key string) config.File {
	return config.File{
		Model: "p/m",
		Providers: map[string]config.Provider{
			"p": {API: config.APICompletions, BaseURL: "http://127.0.0.1:1", APIKey: key, Models: []config.Model{
				{ID: "m", Name: "Model M", ContextWindow: 100, Thinking: []string{"high"}},
			}},
		},
	}
}

func TestResolveFillsModelDetails(t *testing.T) {
	model, err := models.New(file("literal"), nil).Resolve("")
	require.NoError(t, err)
	require.Equal(t, "p/m", model.Ref)
	require.Equal(t, "Model M", model.Name)
	require.Equal(t, []string{"high"}, model.Thinking)
	require.NotNil(t, model.Provider)
}

func TestResolveRejectsUnknownModels(t *testing.T) {
	_, err := models.New(file("literal"), nil).Resolve("p/nope")
	require.ErrorContains(t, err, "unknown model")
}

func TestInitResolvesKeysForChildren(t *testing.T) {
	t.Setenv("TEST_KEY", "from-env")
	cases := map[string]string{"literal": "literal", "$TEST_KEY": "from-env", "${TEST_KEY}": "from-env", "!printf from-command": "from-command"}
	for spec, want := range cases {
		init, err := models.New(file(spec), nil).Init(context.Background(), "p/m")
		require.NoError(t, err, spec)
		require.Equal(t, want, init.Keys["p"], spec)
		require.Empty(t, init.File.Providers["p"].APIKey, "the child never sees the key spec")
	}
}

func TestKeyCommandRunsOncePerProvider(t *testing.T) {
	counter := filepath.Join(t.TempDir(), "runs")
	catalog := models.New(file("!echo x >> "+counter+"; echo key"), nil)
	for range 3 {
		_, err := catalog.Init(context.Background(), "p/m")
		require.NoError(t, err)
	}
	_, err := catalog.Resolve("p/m")
	require.NoError(t, err)
	runs, err := os.ReadFile(counter)
	require.NoError(t, err)
	require.Equal(t, "x\n", string(runs))
}

func TestFromInitUsesPassedKeysWithoutRunningCommands(t *testing.T) {
	init, err := models.New(file("literal"), nil).Init(context.Background(), "p/m")
	require.NoError(t, err)
	init.File.Providers["p"] = func(p config.Provider) config.Provider { p.APIKey = "!false"; return p }(init.File.Providers["p"])
	raw, err := json.Marshal(init)
	require.NoError(t, err)
	child, err := models.FromInit(raw)
	require.NoError(t, err)
	_, err = child.Resolve("p/m")
	require.NoError(t, err)
}

func TestFailingKeyCommandIsReported(t *testing.T) {
	_, err := models.New(file("!exit 3"), nil).Resolve("p/m")
	require.ErrorContains(t, err, "apiKey")
	_, err = models.New(file("$DOT_AGENTS_UNSET_KEY"), nil).Resolve("p/m")
	require.ErrorContains(t, err, "is empty")
}
