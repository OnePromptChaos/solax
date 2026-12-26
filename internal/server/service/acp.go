package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (s *Service) NewACPSession(ctx context.Context, a model.Actor, setup protocol.ACPSetup) (string, error) {
	if err := requireCaller(a); err != nil {
		return "", err
	}
	if setup.Kind == "" || (setup.Kind != "task" && setup.Kind != "workflow") {
		return "", fmt.Errorf("%w: start a project task or workflow", errs.ErrInvalid)
	}
	d := model.CreateACPDraftParams{OwnerID: a.OwnerID, Kind: setup.Kind, CreatedAt: s.clock(), ActorKind: a.Kind, ActorSessionID: a.SessionID}
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		if a.Kind.CanDelegate() {
			parent, err := delegationParent(ctx, tx, a)
			if err != nil {
				return err
			}
			if setup.Resume != "" {
				old, err := tx.GetPublicSession(ctx, a.OwnerID, protocol.PublicSessionID("workflow", setup.Resume))
				if err != nil {
					return err
				}
				if old.ParentID != parent {
					return errs.ErrForbidden
				}
			}
		}
		switch setup.Kind {
		case "task":
			if a.Kind == model.AuthorDelegate && strings.TrimSpace(setup.Project) == "" {
				root, err := tx.GetTask(ctx, a.TaskID)
				if err != nil {
					return err
				}
				setup.Project = root.ProjectID
			}
			t, p, err := resolveTaskTarget(ctx, tx, a, TaskTarget{Bot: setup.Bot, Machine: setup.Machine, Runtime: setup.Runtime}, setup.Project)
			if err != nil {
				return err
			}
			d.TargetKind, d.BotID, d.MachineID, d.Runtime, d.ProjectID = t.Kind, t.Bot.ID, t.Machine.ID, t.Runtime, p.ID
			d.Model, d.Effort = strings.TrimSpace(setup.Model), strings.TrimSpace(setup.Effort)
			d.Object = model.NewIDAt(model.PrefixTask, d.CreatedAt)
		case "workflow":
			if strings.TrimSpace(setup.Model) != "" || strings.TrimSpace(setup.Effort) != "" {
				return fmt.Errorf("%w: workflows do not accept model or effort overrides", errs.ErrInvalid)
			}
			r := protocol.StartWorkflowRequest{Name: setup.WorkflowName, Source: setup.Source, Resume: setup.Resume}
			if err := resolveWorkflow(ctx, tx, a, &r); err != nil {
				return err
			}
			d.WorkflowName, d.Source, d.ResumeFrom, d.ArgsJSON = r.Name, r.Source, r.Resume, string(r.Args)
			d.Object = model.NewIDAt(model.PrefixWorkflow, d.CreatedAt)
		default:
			return fmt.Errorf("%w: unknown session kind %q", errs.ErrInvalid, setup.Kind)
		}
		d.SessionID = protocol.PublicSessionID(d.Kind, d.Object)
		return tx.CreateACPDraft(ctx, d)
	})
	if err != nil {
		return "", err
	}
	return d.SessionID, nil
}

func (s *Service) DiscardACPDraft(ctx context.Context, a model.Actor, sessionID string) error {
	if err := requireCaller(a); err != nil {
		return err
	}
	return s.store.Atomic(ctx, func(tx *model.Queries) error {
		d, err := tx.GetACPDraft(ctx, a.OwnerID, sessionID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.ActorKind != a.Kind || d.ActorSessionID != a.SessionID {
			return errs.ErrForbidden
		}
		return tx.DeleteACPDraft(ctx, a.OwnerID, sessionID)
	})
}

type ACPPrompt struct {
	SessionID      string
	IdempotencyKey string
	Text           string
	Images         []acp.ContentBlockImage
	Blocks         []acp.ContentBlock
	TargetID       string
	Mode           protocol.InputMode
	Args           json.RawMessage `json:"args,omitzero"`
	Preview        bool            `json:"preview,omitzero"`
}

func promptLabel(text string, images []acp.ContentBlockImage) string {
	if s := strings.TrimSpace(text); s != "" {
		return s
	}
	if len(images) == 1 {
		return "[image]"
	}
	if len(images) > 1 {
		return fmt.Sprintf("[%d images]", len(images))
	}
	return ""
}

func promptContent(text string, images []acp.ContentBlockImage) model.PromptBlocks {
	if len(images) == 0 {
		return nil
	}
	blocks := make(model.PromptBlocks, 0, len(images)+1)
	if s := strings.TrimSpace(text); s != "" {
		blocks = append(blocks, acp.ContentBlockText{Text: s})
	}
	for _, img := range images {
		blocks = append(blocks, img)
	}
	return blocks
}

func imageBlocks(images []acp.ContentBlockImage) model.PromptBlocks {
	if len(images) == 0 {
		return nil
	}
	blocks := make(model.PromptBlocks, len(images))
	for i, img := range images {
		blocks[i] = img
	}
	return blocks
}

func (s *Service) PromptACP(ctx context.Context, a model.Actor, p ACPPrompt) (string, error) {
	if err := requireCaller(a); err != nil {
		return "", err
	}
	if strings.TrimSpace(p.Text) == "" && len(p.Images) == 0 || p.SessionID == "" {
		return "", fmt.Errorf("%w: a prompt needs a session and content", errs.ErrInvalid)
	}
	if utf8.RuneCountInString(p.IdempotencyKey) > 255 {
		return "", fmt.Errorf("%w: idempotency key exceeds 255 characters", errs.ErrInvalid)
	}
	if p.IdempotencyKey == "" {
		p.IdempotencyKey = model.NewID(model.PrefixMessage)
	}
	b, err := jsonv2.Marshal(p, jsonv2.Deterministic(true), jsontext.ReorderRawObjects(true))
	if err != nil {
		return "", fmt.Errorf("%w: invalid prompt content", errs.ErrInvalid)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(b))
	w, err := s.prepareACPWorkflow(ctx, a, p)
	if err != nil {
		return "", err
	}
	var (
		messageID string
		post      afterCommit
	)
	err = s.store.Atomic(ctx, func(tx *model.Queries) error {
		if a.Kind == model.AuthorDelegate {
			if _, err := delegationParent(ctx, tx, a); err != nil {
				return err
			}
		}
		prior, err := tx.GetACPPrompt(ctx, a.OwnerID, p.SessionID, p.IdempotencyKey)
		if err == nil {
			if prior.Digest != digest {
				return fmt.Errorf("%w: this idempotency key identifies a different prompt", errs.ErrConflict)
			}
			messageID = prior.MessageID
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		messageID, err = s.acceptACPPrompt(ctx, tx, a, p, w, &post)
		if err != nil {
			return err
		}
		return tx.SaveACPPrompt(ctx, model.SaveACPPromptParams{
			OwnerID: a.OwnerID, SessionID: p.SessionID, IdempotencyKey: p.IdempotencyKey, Digest: digest,
			MessageID: messageID, Text: promptLabel(p.Text, p.Images), ContentJSON: promptContent(p.Text, p.Images), TargetID: p.TargetID, CreatedAt: s.clock(),
		})
	})
	if err != nil {
		return "", err
	}
	post.run()
	return messageID, nil
}

func (s *Service) prepareACPWorkflow(ctx context.Context, a model.Actor, p ACPPrompt) (model.Workflow, error) {
	d, err := s.store.Read.GetACPDraft(ctx, a.OwnerID, p.SessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Workflow{}, nil
	}
	if err != nil || d.Kind != "workflow" {
		return model.Workflow{}, err
	}
	if d.ActorKind != a.Kind || d.ActorSessionID != a.SessionID {
		return model.Workflow{}, errs.ErrForbidden
	}
	if p.TargetID != "" || p.Mode != "" || len(p.Images) > 0 {
		return model.Workflow{}, fmt.Errorf("%w: a workflow only accepts run arguments", errs.ErrInvalid)
	}
	r := protocol.StartWorkflowRequest{Name: d.WorkflowName, Source: d.Source, Resume: d.ResumeFrom, Args: p.Args, Preview: p.Preview}
	if len(r.Args) == 0 {
		r.Args = json.RawMessage(d.ArgsJSON)
	}
	return s.prepareWorkflow(ctx, a, r, d.Object)
}

func (s *Service) acceptACPPrompt(ctx context.Context, tx *model.Queries, a model.Actor, p ACPPrompt, w model.Workflow, post *afterCommit) (string, error) {
	d, err := tx.ConsumeACPDraft(ctx, a.OwnerID, p.SessionID)
	if err == nil {
		if d.ActorKind != a.Kind || d.ActorSessionID != a.SessionID {
			return "", errs.ErrForbidden
		}
		if d.Kind == "workflow" {
			if w.ID != d.Object {
				return "", errs.ErrConflict
			}
			return model.NewID(model.PrefixMessage), s.startWorkflow(ctx, tx, a, &w, post)
		}
		if p.TargetID != "" || p.Mode != "" || len(p.Args) != 0 || p.Preview {
			return "", fmt.Errorf("%w: a new task only accepts a prompt", errs.ErrInvalid)
		}
		id := model.NewID(model.PrefixInput)
		target := TaskTarget{Machine: d.MachineID, Runtime: d.Runtime}
		if d.TargetKind == protocol.TargetBot {
			target = TaskTarget{Bot: d.BotID}
		}
		j, launched, err := s.dispatch(ctx, tx, a, target, d.ProjectID, p.Text, p.Images, d.Object, id, d.Model, d.Effort)
		if err != nil {
			return "", err
		}
		if j.TargetKind != d.TargetKind || string(j.BotID) != d.BotID || j.MachineID != d.MachineID || j.Runtime != d.Runtime ||
			d.ProjectID != "" && j.ProjectID != d.ProjectID {
			return "", fmt.Errorf("%w: the selected task target changed", errs.ErrConflict)
		}
		post.add(func() { s.dispatched(context.WithoutCancel(ctx), j, launched) })
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	root, err := tx.GetPublicSession(ctx, a.OwnerID, p.SessionID)
	if err != nil {
		return "", err
	}
	var parent string
	if a.Kind.CanDelegate() {
		if parent, err = delegationParent(ctx, tx, a); err != nil {
			return "", err
		}
	}
	if root.ReadOnly || root.ParentID != parent {
		return "", fmt.Errorf("%w: send the prompt through the parent session", errs.ErrForbidden)
	}
	if root.Kind == "workflow" {
		return "", fmt.Errorf("%w: the workflow run already started", errs.ErrConflict)
	}
	if len(p.Args) != 0 || p.Preview {
		return "", fmt.Errorf("%w: only a new workflow accepts run arguments", errs.ErrInvalid)
	}
	if p.TargetID != "" {
		target, err := tx.GetPublicSession(ctx, a.OwnerID, p.TargetID)
		if err != nil {
			return "", err
		}
		if a.Kind != model.AuthorHuman || target.ReadOnly || target.Kind != "task" || target.ParentID != root.ID {
			return "", fmt.Errorf("%w: only this session's own tasks can receive a direct follow-up", errs.ErrForbidden)
		}
		id := model.NewID(model.PrefixInput)
		_, err = s.followUp(ctx, tx, a, target.ObjectID, p.Text, p.Images, p.Mode, id, post)
		if err != nil {
			return "", err
		}
		return id, nil
	}
	if root.RuntimeID == "" {
		return "", fmt.Errorf("%w: invalid task target", errs.ErrForbidden)
	}
	id := model.NewID(model.PrefixInput)
	j, err := s.followUp(ctx, tx, a, root.ObjectID, p.Text, p.Images, p.Mode, id, post)
	if err == nil && j.ID != root.ObjectID {
		return "", fmt.Errorf("%w: task ID matches another task's number", errs.ErrConflict)
	}
	return id, err
}

func (s *Service) CloseACPRuntime(ctx context.Context, a model.Actor, sessionID string) error {
	if err := requireCaller(a); err != nil {
		return err
	}
	var (
		liveSession, machine string
		post                 afterCommit
	)
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		pub, err := tx.GetPublicSession(ctx, a.OwnerID, sessionID)
		if err != nil {
			return err
		}
		if a.Kind.CanDelegate() {
			parent, err := delegationParent(ctx, tx, a)
			if err != nil {
				return err
			}
			if pub.RootID != parent || pub.ID == parent || pub.Kind != "task" {
				return errs.ErrForbidden
			}
		}
		if pub.ReadOnly {
			return errs.ErrForbidden
		}
		if pub.Kind != "task" {
			return fmt.Errorf("%w: only tasks have a runtime", errs.ErrInvalid)
		}
		ses, m, err := lookupSession(ctx, tx, a, pub.RuntimeID)
		if err != nil {
			return err
		}
		if ses.Live {
			liveSession, machine = ses.ID, m.ID
		}
		ses.Live, ses.State, ses.UpdatedAt = false, model.SessionStopped, s.clock()
		ses.Closed = pub.ParentID == ""
		ses.TokenEpoch++
		if err := tx.SaveSession(ctx, model.SaveSessionParams(ses)); err != nil {
			return err
		}
		j, err := tx.GetTask(ctx, pub.ObjectID)
		if err != nil {
			return err
		}
		if !j.State.Terminal() {
			_, err = s.cancelTask(ctx, tx, a, j, &post)
			return err
		}
		if err := tx.RetireSessionInputs(ctx, ses.ID); err != nil {
			return err
		}
		return s.queueSessionInputsFor(ctx, tx, a.OwnerID, ses, &post)
	})
	if err != nil {
		return err
	}
	post.run()
	if liveSession != "" && s.online(machine) {
		return s.closeSession(context.WithoutCancel(ctx), machine, liveSession)
	}
	return nil
}
