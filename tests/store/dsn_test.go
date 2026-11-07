package store_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/store"
)

func TestOpenHandlesDSNSpecialCharacters(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip(`"?" and ":" cannot appear in Windows file names`)
	}
	// ?, #, % and a space all mean something to a SQLite URI or to the driver's
	// DSN split; a plain "file:"+path concatenation would open the wrong file.
	path := filepath.Join(t.TempDir(), "dir with space", "a?b#c%d", "état.db")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))

	db, err := store.Open(context.Background(), path)
	require.NoError(t, err)
	require.NoError(t, db.Close())
	require.FileExists(t, path)
}
