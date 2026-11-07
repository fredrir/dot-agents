package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
)

func TestLoadAcceptsUTF8BOMAndCRLF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	body := "\xEF\xBB\xBF{\r\n" +
		`  "model": "p/m",` + "\r\n" +
		`  "providers": {` + "\r\n" +
		`    "p": {"api": "openai-responses", "baseUrl": "https://example.test", "models": [{"id": "m"}]}` + "\r\n" +
		"  }\r\n}\r\n"
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))

	file, err := config.Load(path)
	require.NoError(t, err)
	require.Equal(t, "p/m", file.Model)
	require.Contains(t, file.Providers, "p")
}
