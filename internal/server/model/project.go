package model

import (
	"context"
	"time"
)

type Project struct {
	ID          string
	OwnerID     string
	Name        string
	Description string
	Source      ProjectSource
	Deleted     bool
	CreatedAt   time.Time
}

type ProjectSource struct {
	Kind      SourceKind
	MachineID string
	Path      string
}

type SourceKind string

const (
	SourceLocal   SourceKind = "local"
	SourceManaged SourceKind = "managed"
)

const projectCols = `id, owner_id, name, description, kind, machine_id, path, deleted, created_at`

func GetProject(ctx context.Context, db Querier, id string) (Project, error) {
	return scanProject(db.QueryRowContext(ctx, `SELECT `+projectCols+` FROM projects WHERE id = ?`, id))
}

func GetProjectByName(ctx context.Context, db Querier, ownerID, name string) (Project, error) {
	return scanProject(db.QueryRowContext(ctx, `SELECT `+projectCols+` FROM projects WHERE owner_id = ? AND name = ? AND deleted = 0`, ownerID, name))
}

func SaveProject(ctx context.Context, db Executor, p Project) error {
	_, err := exec(ctx, db, `INSERT INTO projects(`+projectCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, description = excluded.description, kind = excluded.kind,
			machine_id = excluded.machine_id, path = excluded.path, deleted = excluded.deleted`,
		p.ID, p.OwnerID, p.Name, p.Description, p.Source.Kind, p.Source.MachineID, p.Source.Path, b2i(p.Deleted), ms(p.CreatedAt))
	return err
}

func ListProjects(ctx context.Context, db Querier, ownerID string, all bool) ([]Project, error) {
	q := `SELECT ` + projectCols + ` FROM projects WHERE owner_id = ?`
	if !all {
		q += ` AND deleted = 0`
	}
	rows, err := db.QueryContext(ctx, q+` ORDER BY name, id`, ownerID)
	return collect(rows, err, scanProject)
}

func scanProject(s scanner) (Project, error) {
	var p Project
	var kind string
	var deleted int
	var created int64
	if err := s.Scan(&p.ID, &p.OwnerID, &p.Name, &p.Description, &kind, &p.Source.MachineID, &p.Source.Path, &deleted, &created); err != nil {
		return p, mapErr(err)
	}
	p.Source.Kind, p.Deleted, p.CreatedAt = SourceKind(kind), deleted != 0, tm(created)
	return p, nil
}
