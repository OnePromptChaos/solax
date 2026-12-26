package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/protocol"
)

func projectWorkspace(p model.Project) (protocol.Workspace, error) {
	switch p.Kind {
	case model.SourceLocal:
		return protocol.Workspace{Kind: protocol.WorkspaceLocal, Path: p.Path}, nil
	case model.SourceManaged:
		return protocol.Workspace{Kind: protocol.WorkspaceManaged, Name: p.Path}, nil
	}
	return protocol.Workspace{}, fmt.Errorf("%w: project source %q", errs.ErrInvalid, p.Kind)
}

type ProjectSpec struct {
	Name        string
	Description string
	Kind        model.SourceKind
	Machine     string
	Path        string
}

type ProjectPatch struct {
	Name        *string
	Description *string
	Path        *string
}

type ProjectView struct {
	model.Project
	MachineName string
	Online      bool
}

var projectName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func (s *Service) CreateProject(ctx context.Context, a model.Actor, spec ProjectSpec) (model.Project, error) {
	if err := requireHuman(a); err != nil {
		return model.Project{}, err
	}
	name := strings.TrimSpace(spec.Name)
	if !projectName.MatchString(name) {
		return model.Project{}, fmt.Errorf("%w: project name must match %s", errs.ErrInvalid, projectName)
	}
	var p model.Project
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		if spec.Kind != "" && spec.Kind != model.SourceLocal {
			return fmt.Errorf("%w: project kind %q: want %q", errs.ErrInvalid, spec.Kind, model.SourceLocal)
		}
		m, err := resolveMachine(ctx, tx, a, spec.Machine)
		if err != nil {
			return err
		}
		path, err := folderPath(spec.Path)
		if err != nil {
			return err
		}
		if err := freeProjectName(ctx, tx, a.OwnerID, m.ID, m.Name, name, ""); err != nil {
			return err
		}
		now := s.clock()
		p = model.Project{ID: model.NewIDAt(model.PrefixProject, now), OwnerID: a.OwnerID, Name: name,
			Description: strings.TrimSpace(spec.Description), Kind: model.SourceLocal, MachineID: m.ID, Path: path, CreatedAt: now}
		return tx.SaveProject(ctx, model.SaveProjectParams(p))
	})
	if err == nil {
		s.publish(ctx, a.OwnerID, Event{Name: PushProjects})
	}
	return p, err
}

func folderPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p != "/" {
		p = strings.TrimRight(p, "/")
	}
	if p == "~" || strings.HasPrefix(p, "~/") || filepath.IsAbs(p) {
		return p, nil
	}
	return "", fmt.Errorf("%w: project folder %q: want an absolute path or one that starts with ~/", errs.ErrInvalid, p)
}

func freeProjectName(ctx context.Context, db *model.Queries, owner, machineID, machineName, name, self string) error {
	p, err := db.GetProjectByName(ctx, owner, machineID, name)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return err
	case p.ID != self:
		if machineName != "" {
			return fmt.Errorf("%w: project %q already exists on machine %q", errs.ErrConflict, name, machineName)
		}
		return fmt.Errorf("%w: project %q exists", errs.ErrConflict, name)
	}
	return nil
}

func (s *Service) UpdateProject(ctx context.Context, a model.Actor, ref string, patch ProjectPatch) (model.Project, error) {
	if err := requireHuman(a); err != nil {
		return model.Project{}, err
	}
	var p model.Project
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		var err error
		if p, err = resolveProjectRef(ctx, tx, a, ref); err != nil {
			return err
		}
		if patch.Name != nil {
			name := strings.TrimSpace(*patch.Name)
			if !projectName.MatchString(name) {
				return fmt.Errorf("%w: project name must match %s", errs.ErrInvalid, projectName)
			}
			machineName := ""
			if p.MachineID != "" {
				if m, err := tx.GetMachine(ctx, p.MachineID); err == nil {
					machineName = m.Name
				}
			}
			if err := freeProjectName(ctx, tx, a.OwnerID, p.MachineID, machineName, name, p.ID); err != nil {
				return err
			}
			p.Name = name
		}
		if patch.Description != nil {
			p.Description = strings.TrimSpace(*patch.Description)
		}
		if patch.Path != nil {
			if p.Kind != model.SourceLocal {
				return fmt.Errorf("%w: the folder of a %s project does not change", errs.ErrInvalid, p.Kind)
			}
			if p.Path, err = folderPath(*patch.Path); err != nil {
				return err
			}
		}
		return tx.SaveProject(ctx, model.SaveProjectParams(p))
	})
	if err == nil {
		s.publish(ctx, a.OwnerID, Event{Name: PushProjects})
	}
	return p, err
}

func (s *Service) DeleteProject(ctx context.Context, a model.Actor, ref string) error {
	if err := requireHuman(a); err != nil {
		return err
	}
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		p, err := resolveProjectRef(ctx, tx, a, ref)
		if err != nil {
			return err
		}
		p.Deleted = true
		return tx.SaveProject(ctx, model.SaveProjectParams(p))
	})
	if err == nil {
		s.publish(ctx, a.OwnerID, Event{Name: PushProjects})
	}
	return err
}

func (s *Service) Projects(ctx context.Context, a model.Actor) ([]ProjectView, error) {
	if err := requireManager(a); err != nil {
		return nil, err
	}
	var out []ProjectView
	err := s.store.Snapshot(ctx, func(tx *model.Queries) error {
		machines, err := tx.ListMachines(ctx, a.OwnerID)
		if err != nil {
			return err
		}
		byID := map[string]model.Machine{}
		for _, m := range machines {
			byID[m.ID] = m
		}
		all, err := tx.ListProjects(ctx, a.OwnerID)
		if err != nil {
			return err
		}
		for _, p := range all {
			v := ProjectView{Project: p}
			if id := p.MachineID; id != "" {
				m := byID[id]
				v.MachineName, v.Online = m.Name, m.Online && m.State == model.MachineApproved
			} else {
				v.Online = true
			}
			out = append(out, v)
		}
		return nil
	})
	return out, err
}

func (s *Service) ProjectNames(ctx context.Context, a model.Actor) (map[string]string, error) {
	if err := requireManager(a); err != nil {
		return nil, err
	}
	all, err := s.store.Read.ListAllProjects(ctx, a.OwnerID)
	out := make(map[string]string, len(all))
	for _, p := range all {
		out[p.ID] = p.Name
	}
	return out, err
}

func resolveProjectRef(ctx context.Context, db *model.Queries, a model.Actor, ref string) (model.Project, error) {
	return resolveProjectRefOnMachine(ctx, db, a, ref, "")
}

func resolveProjectRefOnMachine(ctx context.Context, db *model.Queries, a model.Actor, ref, machineID string) (model.Project, error) {
	ref = strings.TrimSpace(ref)
	matches, err := db.FindProjects(ctx, a.OwnerID, ref)
	if err != nil {
		return model.Project{}, err
	}
	switch len(matches) {
	case 0:
		return model.Project{}, fmt.Errorf("project %q: %w", ref, errs.ErrNotFound)
	case 1:
		return matches[0].Project, nil
	}
	hasIDMatch := false
	for _, match := range matches {
		if match.Project.ID == ref {
			hasIDMatch = true
			break
		}
	}
	if hasIDMatch {
		return model.Project{}, fmt.Errorf("%w: project %q matches both a name and an ID", errs.ErrInvalid, ref)
	}
	if machineID != "" {
		var scoped []model.FindProjectsRow
		for _, match := range matches {
			if match.Project.MachineID == machineID {
				scoped = append(scoped, match)
			}
		}
		if len(scoped) == 1 {
			return scoped[0].Project, nil
		}
	}
	choices := make([]string, 0, len(matches))
	for _, match := range matches {
		if match.MachineName != "" {
			choices = append(choices, fmt.Sprintf("%q (%s)", match.MachineName, match.Project.ID))
		} else {
			choices = append(choices, match.Project.ID)
		}
	}
	return model.Project{}, fmt.Errorf("%w: project %q exists on multiple machines. Use a project ID from %s",
		errs.ErrInvalid, ref, strings.Join(choices, ", "))
}

func taskWorkspace(ctx context.Context, db *model.Queries, j model.Task) (protocol.Workspace, error) {
	if j.ProjectID == "" {
		return protocol.Workspace{}, fmt.Errorf("%w: task %s has no project", errs.ErrInvalid, j.ID)
	}
	p, err := db.GetProject(ctx, j.ProjectID)
	if err != nil {
		return protocol.Workspace{}, fmt.Errorf("project of task %s: %w", j.ID, err)
	}
	return projectWorkspace(p)
}

func (s *Service) launchProject(ctx context.Context, tx *model.Queries, a model.Actor, machineID, title string) (model.Project, error) {
	all, err := tx.ListAllProjects(ctx, a.OwnerID)
	if err != nil {
		return model.Project{}, err
	}
	taken := make(map[string]bool, 2*len(all))
	for _, p := range all {
		if p.MachineID != machineID {
			continue
		}
		taken[p.Name] = true
		if p.Kind == model.SourceManaged {
			taken[p.Path] = true
		}
	}
	base := slug(title, 40)
	if base == "" {
		base = "project"
	}
	name := base
	for n := 2; taken[name]; n++ {
		name = fmt.Sprintf("%s-%d", base, n)
	}
	now := s.clock()
	p := model.Project{ID: model.NewIDAt(model.PrefixProject, now), OwnerID: a.OwnerID, Name: name, Description: title,
		Kind: model.SourceManaged, MachineID: machineID, Path: name, CreatedAt: now}
	return p, tx.SaveProject(ctx, model.SaveProjectParams(p))
}

func slug(text string, limit int) string {
	var b strings.Builder
	gap := false
	for _, r := range strings.ToLower(text) {
		if ('a' <= r && r <= 'z') || ('0' <= r && r <= '9') {
			if gap && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			gap = false
		} else {
			gap = true
		}
	}
	s := b.String()
	if len(s) > limit {
		s = s[:limit]
		if i := strings.LastIndexByte(s, '-'); i > 0 {
			s = s[:i]
		}
	}
	return s
}
