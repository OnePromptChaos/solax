package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"strings"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model/migrations"
)

var (
	readDB, writeDB *sql.DB
	Read, Write     *Queries
)

func Open(ctx context.Context, path string) error {
	if path == "" || path == ":memory:" || strings.HasPrefix(path, "file::memory:") {
		return fmt.Errorf("model: a file path is required: %w", errs.ErrInvalid)
	}
	w, err := sql.Open("sqlite", dsn(path, "immediate", false))
	if err != nil {
		return err
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)
	if err := migrations.Apply(ctx, w, migrations.Latest); err != nil {
		w.Close()
		return err
	}

	r, err := sql.Open("sqlite", dsn(path, "deferred", true))
	if err != nil {
		w.Close()
		return err
	}
	n := max(4, runtime.GOMAXPROCS(0))
	r.SetMaxOpenConns(n)
	r.SetMaxIdleConns(n)
	readDB, writeDB = r, w
	Read, Write = New(r), New(w)
	return nil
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

func Close() error {
	var err error
	if readDB != nil {
		err = readDB.Close()
	}
	if writeDB != nil {
		err = errors.Join(err, writeDB.Close())
	}
	return err
}

func Atomic(ctx context.Context, fn func(*Queries) error) error {
	tx, err := writeDB.BeginTx(ctx, nil)
	if err != nil {
		return DBError(err)
	}
	defer tx.Rollback()
	if err := fn(New(tx)); err != nil {
		return DBError(err)
	}
	return DBError(tx.Commit())
}

func Snapshot(ctx context.Context, fn func(*Queries) error) error {
	tx, err := readDB.BeginTx(ctx, nil)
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
