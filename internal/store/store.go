package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

//go:embed migrations/*.sql
var migrations embed.FS

const maxOpenConns = 8

type Store struct {
	db *sql.DB
	q  *storedb.Queries
}

func Open(ctx context.Context, path string) (*Store, error) {
	query := url.Values{}
	for _, pragma := range []string{"busy_timeout(10000)", "journal_mode(wal)", "foreign_keys(1)", "synchronous(normal)"} {
		query.Add("_pragma", pragma)
	}
	query.Set("_txlock", "immediate")
	db, err := sql.Open("sqlite", "file:"+path+"?"+query.Encode())
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	db.SetMaxOpenConns(maxOpenConns)
	if err := migrate(ctx, db); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return &Store{db: db, q: storedb.New(db)}, nil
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
