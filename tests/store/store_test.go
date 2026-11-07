package store_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

func open(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "state.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db
}

func seed(t *testing.T, db *store.Store) int64 {
	t.Helper()
	ctx := context.Background()
	var epoch int64
	require.NoError(t, db.Tx(ctx, func(q *storedb.Queries) error {
		if err := q.UpsertTeam(ctx, storedb.UpsertTeamParams{ID: "team", Cwd: "/", Now: 1}); err != nil {
			return err
		}
		var err error
		epoch, err = q.BumpKernelEpoch(ctx, storedb.BumpKernelEpochParams{ID: "team", Now: 1})
		if err != nil {
			return err
		}
		return q.InsertAgent(ctx, storedb.InsertAgentParams{
			ID: "a1", TeamID: "team", Path: "", Description: "root", Mode: "root", Status: "idle", Cwd: "/", Now: 1,
		})
	}))
	return epoch
}

func TestMigrationsAreIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	for range 2 {
		db, err := store.Open(context.Background(), path)
		require.NoError(t, err)
		require.NoError(t, db.Close())
	}
}

func TestFencedTxRejectsStaleKernel(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	epoch := seed(t, db)
	require.NoError(t, db.FencedTx(ctx, "team", epoch, func(*storedb.Queries) error { return nil }))

	require.NoError(t, db.Tx(ctx, func(q *storedb.Queries) error {
		_, err := q.BumpKernelEpoch(ctx, storedb.BumpKernelEpochParams{ID: "team", Now: 2})
		return err
	}))
	err := db.FencedTx(ctx, "team", epoch, func(*storedb.Queries) error { return nil })
	require.Equal(t, domain.CodeFenced, domain.CodeOf(err))
}

func TestFencedTxRollsBackOnError(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	epoch := seed(t, db)
	err := db.FencedTx(ctx, "team", epoch, func(q *storedb.Queries) error {
		if _, err := q.InsertPin(ctx, storedb.InsertPinParams{AgentID: "a1", Author: "user", Body: "x", Now: 1}); err != nil {
			return err
		}
		return domain.Errorf(domain.CodeInvalidArgument, "abort")
	})
	require.Error(t, err)
	pins, err := db.Q().ListPins(ctx, "a1")
	require.NoError(t, err)
	require.Empty(t, pins)
}

func TestCheckLease(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	seed(t, db)
	q := db.Q()
	epoch, err := q.BumpAgentEpoch(ctx, storedb.BumpAgentEpochParams{ID: "a1", Now: 2})
	require.NoError(t, err)
	require.NoError(t, store.CheckLease(ctx, q, "a1", epoch))
	require.Equal(t, domain.CodeStaleLease, domain.CodeOf(store.CheckLease(ctx, q, "a1", epoch-1)))
	require.Equal(t, domain.CodeNotFound, domain.CodeOf(store.CheckLease(ctx, q, "missing", 1)))
}

func TestTaskColumnsRoundTrip(t *testing.T) {
	task := domain.Task{
		ID: "task-1", Number: 1, Revision: 3, Subject: "s", Description: "d", Status: domain.TaskInProgress,
		Owner: &domain.Member{ID: "a1", Name: "agent-1"}, BlockedBy: []string{"task-0"}, WriteScopes: []string{"src"},
	}
	columns, err := store.ColumnsOf(task)
	require.NoError(t, err)
	back, err := store.TaskFromRow(storedb.Task{
		ID: task.ID, Number: task.Number, Revision: task.Revision, Subject: task.Subject, Description: task.Description,
		Status: string(task.Status), OwnerID: columns.OwnerID, OwnerName: columns.OwnerName,
		BlockedBy: columns.BlockedBy, WriteScopes: columns.WriteScopes,
	})
	require.NoError(t, err)
	require.Equal(t, task, back)
}

// requirePrivate asserts that path exists and is readable only by its owner.
func requirePrivate(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "%s mode", path)
}

func TestOpenCreatesPrivateDatabaseAndSidecars(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file modes")
	}
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := store.Open(context.Background(), path)
	require.NoError(t, err)
	requirePrivate(t, path)
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(path + suffix); err == nil {
			requirePrivate(t, path+suffix)
		}
	}
	require.NoError(t, db.Close())
}

func TestOpenTightensExistingDatabase(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file modes")
	}
	path := filepath.Join(t.TempDir(), "state.db")
	require.NoError(t, os.WriteFile(path, nil, 0o644))
	require.NoError(t, os.Chmod(path, 0o644))

	db, err := store.Open(context.Background(), path)
	require.NoError(t, err)
	// The database must be tightened before migrations run, not just at close.
	requirePrivate(t, path)
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(path + suffix); err == nil {
			requirePrivate(t, path+suffix)
		}
	}
	require.NoError(t, db.Close())
}
