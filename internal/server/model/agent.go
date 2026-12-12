package model

import (
	"context"
	"encoding/json"
	"time"

	"github.com/austiecodes/solax/pkg/protocol"
)

type Agent struct {
	ID            string
	MachineID     string
	Name          string
	Description   string
	Instructions  string
	Runtime       protocol.Kind
	Role          AgentRole
	Model         string
	Effort        string
	Options       map[string]any
	MaxConcurrent int
	Deleted       bool
	CreatedAt     time.Time
}

type AgentRole string

const (
	RoleWorker AgentRole = ""
	RoleSuper  AgentRole = "super"
)

const agentCols = `id, machine_id, name, description, instructions, runtime, role, model, effort, options, max_concurrent, deleted, created_at`

func GetAgent(ctx context.Context, db Querier, id string) (Agent, error) {
	return scanAgent(db.QueryRowContext(ctx, `SELECT `+agentCols+` FROM agents WHERE id = ?`, id))
}

func GetAgentByName(ctx context.Context, db Querier, name string) (Agent, error) {
	return scanAgent(db.QueryRowContext(ctx, `SELECT `+agentCols+` FROM agents WHERE name = ? AND deleted = 0`, name))
}

func SaveAgent(ctx context.Context, db Executor, a Agent) error {
	opts, err := jsonText(a.Options)
	if err != nil {
		return err
	}
	if a.Options == nil {
		opts = "{}"
	}
	_, err = exec(ctx, db, `INSERT INTO agents(`+agentCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET machine_id = excluded.machine_id, name = excluded.name,
			description = excluded.description, instructions = excluded.instructions, runtime = excluded.runtime, role = excluded.role,
			model = excluded.model, effort = excluded.effort, options = excluded.options, max_concurrent = excluded.max_concurrent, deleted = excluded.deleted`,
		a.ID, a.MachineID, a.Name, a.Description, a.Instructions, a.Runtime, a.Role, a.Model, a.Effort, opts, a.MaxConcurrent, b2i(a.Deleted), ms(a.CreatedAt))
	return err
}

func ListAgents(ctx context.Context, db Querier) ([]Agent, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+agentCols+` FROM agents WHERE deleted = 0 ORDER BY name`)
	return collect(rows, err, scanAgent)
}

func scanAgent(s scanner) (Agent, error) {
	var a Agent
	var runtime, role, opts string
	var deleted int
	var created int64
	if err := s.Scan(&a.ID, &a.MachineID, &a.Name, &a.Description, &a.Instructions, &runtime, &role, &a.Model, &a.Effort, &opts, &a.MaxConcurrent, &deleted, &created); err != nil {
		return a, mapErr(err)
	}
	a.Runtime, a.Role, a.Deleted, a.CreatedAt = protocol.Kind(runtime), AgentRole(role), deleted != 0, tm(created)
	if opts != "" && opts != "{}" {
		if err := json.Unmarshal([]byte(opts), &a.Options); err != nil {
			return a, err
		}
	}
	return a, nil
}
