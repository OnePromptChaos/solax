package model

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// A migration runs sql, or run when SQL cannot do the change.
type migration struct {
	version int
	name    string
	sql     string
	run     func(context.Context, *sql.Tx) error
}

// goMigrations share the sequence of versions with the SQL files.
var goMigrations = []migration{
	{version: 21, name: "0021_acp_session_events", run: convertSessionEvents},
	{version: 22, name: "0022_message_updates", run: addMessageUpdates},
	// 23 converts the events that version 21 and the daemons after it wrote in
	// the layout of commit c41c0d5.
	{version: 23, name: "0023_reconvert_session_events", run: convertSessionEvents},
}

func migrations() ([]migration, error) {
	files, err := fs.Glob(migrationFS, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, f := range files {
		base := strings.TrimPrefix(f, "migrations/")
		num, _, ok := strings.Cut(base, "_")
		if !ok {
			return nil, fmt.Errorf("model: migration %q: want NNNN_name.sql", base)
		}
		v, err := strconv.Atoi(num)
		if err != nil {
			return nil, fmt.Errorf("model: migration %q: %w", base, err)
		}
		b, err := migrationFS.ReadFile(f)
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: v, name: base, sql: string(b)})
	}
	out = append(out, goMigrations...)
	slices.SortFunc(out, func(a, b migration) int { return a.version - b.version })
	for i, m := range out {
		if m.version != i+1 {
			return nil, fmt.Errorf("model: migration versions must be 1..n without gaps, got %d at %d", m.version, i+1)
		}
	}
	return out, nil
}

func migrate(ctx context.Context, w *sql.DB) error {
	ms, err := migrations()
	if err != nil {
		return err
	}
	return applyMigrations(ctx, w, ms)
}

// applyMigrations brings the schema of w to the last version in ms. It skips
// the migrations that w already has.
func applyMigrations(ctx context.Context, w *sql.DB, ms []migration) error {
	if _, err := w.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at INTEGER NOT NULL)`); err != nil {
		return fmt.Errorf("model: migrations table: %w", err)
	}
	var cur int
	if err := w.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&cur); err != nil {
		return err
	}
	if cur > len(ms) {
		return fmt.Errorf("model: database schema v%d is newer than this server (v%d)", cur, len(ms))
	}
	for _, m := range ms[cur:] {
		tx, err := w.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if m.run != nil {
			err = m.run(ctx, tx)
		} else {
			_, err = tx.ExecContext(ctx, m.sql)
		}
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("model: migration %s: %w", m.name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, name, applied_at) VALUES (?, ?, ?)`,
			m.version, m.name, time.Now().UnixMilli()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
