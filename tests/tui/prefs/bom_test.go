package prefs_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

func TestLoadAcceptsUTF8BOMAndCRLF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "display.json")
	body := "\xEF\xBB\xBF{\r\n  \"theme\": \"Dark\",\r\n  \"width\": 120\r\n}\r\n"
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	got, err := prefs.Load(path)
	require.NoError(t, err)
	require.Equal(t, prefs.ThemeDark, got.Theme)
	require.Equal(t, 120, got.Width)
	require.True(t, got.Notifications, "absent fields keep their defaults")
}
