package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

//go:embed migrations/*.sql
var migrations embed.FS

const (
	maxOpenConns = 8
	// databaseMode keeps the state database and its WAL sidecars readable only
	// by the user. The database holds transcripts, prompts and tool output.
	databaseMode = 0o600
)

type Store struct {
	db *sql.DB
	q  *storedb.Queries
}

func Open(ctx context.Context, path string) (*Store, error) {
	created, err := prepareDatabase(path)
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	for _, pragma := range []string{"busy_timeout(10000)", "journal_mode(wal)", "foreign_keys(1)", "synchronous(normal)"} {
		query.Add("_pragma", pragma)
	}
	query.Set("_txlock", "immediate")
	db, err := sql.Open("sqlite", sqliteDSN(path, query))
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	db.SetMaxOpenConns(maxOpenConns)
	if err := migrate(ctx, db); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if err := secureDatabase(path, created); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return &Store{db: db, q: storedb.New(db)}, nil
}

// prepareDatabase creates a missing database with 0600 from the start. An
// existing database is tightened before SQLite opens it, so there is no window
// in which WAL mode or migrations write with the old mode.
func prepareDatabase(path string) (bool, error) {
	if virtualPath(path) {
		return false, nil
	}
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, databaseMode)
	switch {
	case err == nil:
		if err := file.Close(); err != nil {
			return false, fmt.Errorf("create %s: %w", path, err)
		}
		return true, nil
	case errors.Is(err, fs.ErrExist):
		// Best effort: an unusual filesystem may reject chmod, but the
		// database should still open read/write.
		_ = os.Chmod(path, databaseMode)
		return false, nil
	default:
		return false, fmt.Errorf("create %s: %w", path, err)
	}
}

// secureDatabase tightens the database and any SQLite sidecars after
// migrations. Sidecar chmod is best effort: SQLite may remove them at any
// point. A failure on a newly created database is fatal because startup should
// not silently leave a private file readable by other users.
func secureDatabase(path string, created bool) error {
	if virtualPath(path) {
		return nil
	}
	var errs []error
	if err := os.Chmod(path, databaseMode); err != nil && created {
		errs = append(errs, fmt.Errorf("secure %s: %w", path, err))
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Chmod(path+suffix, databaseMode)
	}
	return errors.Join(errs...)
}

// virtualPath reports SQLite's in-memory and URI forms, which have no file to
// create or chmod.
func virtualPath(path string) bool {
	return path == "" || strings.HasPrefix(path, ":") || strings.HasPrefix(path, "file:")
}

// sqliteDSN builds the modernc.org/sqlite connection string for path.
//
// A plain "file:"+path concatenation breaks as soon as the path contains a
// '?' (the driver splits the DSN there), a '#' or a '%' (SQLite's URI parser
// treats them specially). The path is therefore percent-escaped, and the
// query is appended separately. SQLite decodes the escapes when it opens the
// file, and the driver enables SQLITE_OPEN_URI.
func sqliteDSN(path string, query url.Values) string {
	switch {
	case strings.HasPrefix(path, "file:"):
		// The caller supplied a URI. Extend its query instead of restarting it.
		separator := "?"
		if strings.ContainsRune(path, '?') {
			separator = "&"
		}
		return path + separator + query.Encode()
	case path == "" || strings.HasPrefix(path, ":"):
		// SQLite's special names (":memory:", "") are not filesystem paths.
		return "file:" + path + "?" + query.Encode()
	}
	slashes := filepath.ToSlash(path)
	if filepath.IsAbs(path) && !strings.HasPrefix(slashes, "/") {
		// Windows: SQLite's documented absolute URI form is file:///C:/...
		slashes = "/" + slashes
	}
	return "file:" + (&url.URL{Path: slashes}).EscapedPath() + "?" + query.Encode()
}

func migrate(ctx context.Context, db *sql.DB) error {
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return fmt.Errorf("migrations: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, sub)
	if err != nil {
		return fmt.Errorf("migrations: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Q() *storedb.Queries { return s.q }

func (s *Store) Tx(ctx context.Context, fn func(q *storedb.Queries) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	if err := fn(s.q.WithTx(tx)); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// FencedTx runs fn only while the caller still holds the team's kernel lease.
func (s *Store) FencedTx(ctx context.Context, team string, epoch int64, fn func(q *storedb.Queries) error) error {
	return s.Tx(ctx, func(q *storedb.Queries) error {
		current, err := q.GetKernelEpoch(ctx, team)
		if err != nil {
			return fmt.Errorf("kernel epoch: %w", err)
		}
		if current != epoch {
			return domain.Errorf(domain.CodeFenced, "kernel lease for team %s moved to epoch %d", team, current)
		}
		return fn(q)
	})
}

func CheckLease(ctx context.Context, q *storedb.Queries, agentID string, epoch int64) error {
	current, err := q.GetAgentEpoch(ctx, agentID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Errorf(domain.CodeNotFound, "agent %s not found", agentID)
	}
	if err != nil {
		return fmt.Errorf("agent epoch: %w", err)
	}
	if current != epoch {
		return domain.Errorf(domain.CodeStaleLease, "agent %s lease moved to epoch %d", agentID, current)
	}
	return nil
}

func NotFound(err error) bool { return errors.Is(err, sql.ErrNoRows) }
