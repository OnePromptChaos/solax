package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/protocol"
)

const DefaultMaxConcurrent = 4

type AgentSpec struct {
	Machine       string
	Name          string
	Description   string
	Instructions  string
	Runtime       protocol.Kind
	Model         string
	Effort        string
	Options       map[string]any
	MaxConcurrent int
	Super         bool
}

type AgentPatch struct {
	Description   *string
	Instructions  *string
	Model         *string
	Effort        *string
	Options       map[string]any
	MaxConcurrent *int
	Super         *bool
}

var runtimeName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

func CreateAgent(ctx context.Context, a model.Actor, spec AgentSpec) (model.Agent, error) {
	if err := requireCaller(a); err != nil {
		return model.Agent{}, err
	}
	if spec.Super && a.Kind != model.AuthorHuman {
		return model.Agent{}, fmt.Errorf("%w: only the user can set up the Super Agent", errs.ErrForbidden)
	}
	spec.Name = strings.TrimSpace(spec.Name)
	if spec.Name == "" {
		return model.Agent{}, fmt.Errorf("%w: agent name is required", errs.ErrInvalid)
	}
	if !utf8.ValidString(spec.Name) || strings.IndexFunc(spec.Name, unicode.IsControl) >= 0 {
		return model.Agent{}, fmt.Errorf("%w: agent name must be valid UTF-8 without control characters", errs.ErrInvalid)
	}
	if !runtimeName.MatchString(string(spec.Runtime)) {
		return model.Agent{}, fmt.Errorf("%w: runtime must be one of %s, or one that the machine reports", errs.ErrInvalid, kindList())
	}
	switch {
	case spec.MaxConcurrent == 0:
		spec.MaxConcurrent = DefaultMaxConcurrent
	case spec.MaxConcurrent < 0:
		return model.Agent{}, fmt.Errorf("%w: max_concurrent must be at least 1", errs.ErrInvalid)
	}
	var ag model.Agent
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		m, err := resolveMachine(ctx, tx, a, spec.Machine)
		if err != nil {
			return err
		}
		if !slices.Contains(protocol.BuiltinKinds, spec.Runtime) && !m.Reports(spec.Runtime) {
			return fmt.Errorf("%w: runtime %q: machine %s does not report it; the built-in runtimes are %s",
				errs.ErrInvalid, spec.Runtime, m.Name, kindList())
		}
		if _, err := tx.GetAgentByName(ctx, m.ID, spec.Name); err == nil {
			return fmt.Errorf("%w: agent %q already exists on machine %q", errs.ErrConflict, spec.Name, m.Name)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		now := clock()
		ag = model.Agent{
			ID: model.NewIDAt(model.PrefixAgent, now), MachineID: m.ID, Name: spec.Name, Description: strings.TrimSpace(spec.Description),
			Instructions: strings.TrimSpace(spec.Instructions), Runtime: spec.Runtime, Model: strings.TrimSpace(spec.Model),
			Effort: strings.TrimSpace(spec.Effort), Options: spec.Options,
			MaxConcurrent: spec.MaxConcurrent, CreatedAt: now,
		}
		if spec.Super {
			if err := tx.ClearSuper(ctx); err != nil {
				return err
			}
			ag.Role = model.RoleSuper
		}
		return tx.SaveAgent(ctx, model.SaveAgentParams(ag))
	})
	if err == nil {
		Publish(ctx, a.OwnerID, PushAgents, nil)
	}
	return ag, err
}

func UpdateAgent(ctx context.Context, a model.Actor, ref string, p AgentPatch) (model.Agent, error) {
	if err := requireHuman(a); err != nil {
		return model.Agent{}, err
	}
	if p.MaxConcurrent != nil && *p.MaxConcurrent < 1 {
		return model.Agent{}, fmt.Errorf("%w: max_concurrent must be at least 1", errs.ErrInvalid)
	}
	var ag model.Agent
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		var err error
		if ag, err = resolveAgentRef(ctx, tx, a, ref); err != nil {
			return err
		}
		if p.Description != nil {
			ag.Description = strings.TrimSpace(*p.Description)
		}
		if p.Instructions != nil {
			ag.Instructions = strings.TrimSpace(*p.Instructions)
		}
		if p.Model != nil {
			ag.Model = strings.TrimSpace(*p.Model)
		}
		if p.Effort != nil {
			ag.Effort = strings.TrimSpace(*p.Effort)
		}
		if p.Options != nil {
			ag.Options = p.Options
		}
		if p.MaxConcurrent != nil {
			ag.MaxConcurrent = *p.MaxConcurrent
		}
		if p.Super != nil {
			if *p.Super && ag.Role != model.RoleSuper {
				if err := tx.ClearSuper(ctx); err != nil {
					return err
				}
				ag.Role = model.RoleSuper
			} else if !*p.Super {
				ag.Role = model.RoleWorker
			}
		}
		return tx.SaveAgent(ctx, model.SaveAgentParams(ag))
	})
	if err == nil {
		Publish(ctx, a.OwnerID, PushAgents, nil)
	}
	return ag, err
}

func DeleteAgent(ctx context.Context, a model.Actor, ref string) error {
	if err := requireHuman(a); err != nil {
		return err
	}
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		ag, err := resolveAgentRef(ctx, tx, a, ref)
		if err != nil {
			return err
		}
		ag.Deleted = true
		return tx.SaveAgent(ctx, model.SaveAgentParams(ag))
	})
	if err == nil {
		Publish(ctx, a.OwnerID, PushAgents, nil)
	}
	return err
}

func kindList() string {
	names := make([]string, len(protocol.BuiltinKinds))
	for i, k := range protocol.BuiltinKinds {
		names[i] = string(k)
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

func resolveMachine(ctx context.Context, db *model.Queries, a model.Actor, ref string) (model.Machine, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return model.Machine{}, fmt.Errorf("%w: machine is required", errs.ErrInvalid)
	}
	found, err := db.FindMachines(ctx, a.OwnerID, ref)
	if err != nil {
		return model.Machine{}, err
	}
	switch len(found) {
	case 0:
		return model.Machine{}, fmt.Errorf("machine %q: %w", ref, errs.ErrNotFound)
	case 1:
		return found[0], nil
	}
	return model.Machine{}, fmt.Errorf("%w: machine name %q is not unique; use its ID", errs.ErrInvalid, ref)
}

func resolveAgentRef(ctx context.Context, db *model.Queries, a model.Actor, ref string) (model.Agent, error) {
	ref = strings.TrimSpace(ref)
	matches, err := db.FindAgents(ctx, a.OwnerID, ref)
	if err == nil && len(matches) == 0 && strings.HasPrefix(ref, "@") {
		ref = strings.TrimPrefix(ref, "@")
		matches, err = db.FindAgents(ctx, a.OwnerID, ref)
	}
	if err != nil {
		return model.Agent{}, err
	}
	switch len(matches) {
	case 0:
		return model.Agent{}, fmt.Errorf("agent %q: %w", ref, errs.ErrNotFound)
	case 1:
		return matches[0].Agent, nil
	}
	choices := make([]string, 0, len(matches))
	for _, match := range matches {
		choices = append(choices, fmt.Sprintf("%q (%s)", match.MachineName, match.Agent.ID))
	}
	return model.Agent{}, fmt.Errorf("%w: agent %q exists on multiple machines. Use an agent ID from %s",
		errs.ErrInvalid, ref, strings.Join(choices, ", "))
}

type AgentView struct {
	model.Agent
	MachineName string
	Online      bool
	SessionID   string
}

func Agents(ctx context.Context, a model.Actor) ([]AgentView, error) {
	var out []AgentView
	err := model.Snapshot(ctx, func(tx *model.Queries) error {
		machines, err := tx.ListMachines(ctx, a.OwnerID)
		if err != nil {
			return err
		}
		byID := map[string]model.Machine{}
		for _, m := range machines {
			byID[m.ID] = m
		}
		all, err := tx.ListAgents(ctx)
		if err != nil {
			return err
		}
		defaultChat, err := tx.DefaultChat(ctx, a.OwnerID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		for _, ag := range all {
			m, ok := byID[ag.MachineID]
			if !ok {
				continue
			}
			v := AgentView{Agent: ag, MachineName: m.Name, Online: m.Online && m.HasRuntime(ag.Runtime)}
			if ag.Role == model.RoleSuper {
				v.SessionID = defaultChat.SessionID
			}
			out = append(out, v)
		}
		return nil
	})
	return out, err
}
