package model

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"strings"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/austiecodes/solax/internal/errs"
)

const schemaVersion = 1

//go:embed schema.sql
var schemaSQL string

type Store struct {
	readDB, writeDB *sql.DB
	Read, Write     *Queries
}

func Open(ctx context.Context, path string) (*Store, error) {
	if path == "" || path == ":memory:" || strings.HasPrefix(path, "file::memory:") {
		return nil, fmt.Errorf("model: a file path is required: %w", errs.ErrInvalid)
	}
	w, err := sql.Open("sqlite", dsn(path, "immediate", false))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)
	if err := initSchema(ctx, w); err != nil {
		w.Close()
		return nil, err
	}

	r, err := sql.Open("sqlite", dsn(path, "deferred", true))
	if err != nil {
		w.Close()
		return nil, err
	}
	n := max(4, runtime.GOMAXPROCS(0))
	r.SetMaxOpenConns(n)
	r.SetMaxIdleConns(n)
	return &Store{
		readDB:  r,
		writeDB: w,
		Read:    New(r),
		Write:   New(w),
	}, nil
}

func initSchema(ctx context.Context, w *sql.DB) error {
	var ver int
	if err := w.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&ver); err != nil {
		return fmt.Errorf("model: read schema version: %w", err)
	}
	if ver == schemaVersion {
		return nil
	}
	if ver != 0 {
		return fmt.Errorf("model: incompatible database schema v%d (want v%d); remove the database file and reinitialize", ver, schemaVersion)
	}
	var tables int
	if err := w.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`).Scan(&tables); err != nil {
		return fmt.Errorf("model: inspect database tables: %w", err)
	}
	if tables > 0 {
		return fmt.Errorf("model: incompatible legacy database schema (want v%d); remove the database file and reinitialize", schemaVersion)
	}
	tx, err := w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, schemaSQL); err != nil {
		return fmt.Errorf("model: apply schema: %w", err)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		return fmt.Errorf("model: set schema version: %w", err)
	}
	return tx.Commit()
}

func dsn(path, txlock string, readOnly bool) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "synchronous(NORMAL)")
	if readOnly {
		q.Add("_pragma", "query_only(1)")
	} else {
		q.Add("_pragma", "journal_mode(WAL)")
	}
	q.Set("_txlock", txlock)
	q.Set("_time_format", "sqlite")
	q.Set("_timezone", "UTC")
	return "file:" + path + "?" + q.Encode()
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	var err error
	if s.readDB != nil {
		err = s.readDB.Close()
	}
	if s.writeDB != nil {
		err = errors.Join(err, s.writeDB.Close())
	}
	return err
}

func (s *Store) Atomic(ctx context.Context, fn func(*Queries) error) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return DBError(err)
	}
	defer tx.Rollback()
	if err := fn(New(tx)); err != nil {
		return DBError(err)
	}
	return DBError(tx.Commit())
}

func (s *Store) Snapshot(ctx context.Context, fn func(*Queries) error) error {
	tx, err := s.readDB.BeginTx(ctx, nil)
	if err != nil {
		return DBError(err)
	}
	defer tx.Rollback()
	return DBError(fn(New(tx)))
}

func DBError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return errs.ErrNotFound
	}
	if se, ok := errors.AsType[*sqlite.Error](err); ok {
		switch se.Code() & 0xff {
		case sqlite3.SQLITE_CONSTRAINT:
			return fmt.Errorf("%w: %v", errs.ErrConflict, err)
		case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
			return fmt.Errorf("%w: %v", errs.ErrUnavailable, err)
		}
	}
	return err
}

func Limit(n int) int64 {
	if n <= 0 {
		return 500
	}
	return int64(min(n, 5000))
}
