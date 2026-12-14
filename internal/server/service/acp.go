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

func NewACPSession(ctx context.Context, a model.Actor, setup protocol.ACPSetup) (string, error) {
	if err := requireCaller(a); err != nil {
		return "", err
	}
	if setup.Default {
		if a.Kind != model.AuthorHuman || setup.Kind != "" && setup.Kind != "chat" || setup.Title != "" {
			return "", errs.ErrInvalid
		}
		ch, err := DefaultSuperChat(ctx, a)
		if err != nil {
			return "", err
		}
		return protocol.PublicSessionID("chat", ch.ID), nil
	}
	if setup.Kind == "" || setup.Kind == "chat" {
		c, err := CreateChat(ctx, a, setup.Title)
		if err != nil {
			return "", err
		}
		return protocol.PublicSessionID("chat", c.ID), nil
	}
	d := model.CreateACPDraftParams{OwnerID: a.OwnerID, Kind: setup.Kind, CreatedAt: clock(), ActorKind: a.Kind, ActorSessionID: a.SessionID}
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		if a.Kind == model.AuthorSuper {
			parent, err := SuperParent(ctx, tx, a)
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
			ag, err := taskAgent(ctx, tx, a, setup.Agent)
			if err != nil {
				return err
			}
			if strings.TrimSpace(setup.Project) != "" {
				p, err := projectFor(ctx, tx, a, ag, setup.Project)
				if err != nil {
					return err
				}
				d.ProjectID = p.ID
			}
			d.AgentID = ag.ID
			d.Object = model.NewIDAt(model.PrefixTask, d.CreatedAt)
		case "workflow":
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

func DiscardACPDraft(ctx context.Context, a model.Actor, sessionID string) error {
	if err := requireCaller(a); err != nil {
		return err
	}
	return model.Atomic(ctx, func(tx *model.Queries) error {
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

func PromptACP(ctx context.Context, a model.Actor, p ACPPrompt) (string, error) {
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
	w, err := prepareACPWorkflow(ctx, a, p)
	if err != nil {
		return "", err
	}
	var (
		messageID string
		post      afterCommit
	)
	err = model.Atomic(ctx, func(tx *model.Queries) error {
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
		messageID, err = acceptACPPrompt(ctx, tx, a, p, w, &post)
		if err != nil {
			return err
		}
		return tx.SaveACPPrompt(ctx, model.SaveACPPromptParams{
			OwnerID: a.OwnerID, SessionID: p.SessionID, IdempotencyKey: p.IdempotencyKey, Digest: digest,
			MessageID: messageID, Text: promptLabel(p.Text, p.Images), ContentJSON: promptContent(p.Text, p.Images), TargetID: p.TargetID, CreatedAt: clock(),
		})
	})
	if err != nil {
		return "", err
	}
	post.run()
	return messageID, nil
}

func prepareACPWorkflow(ctx context.Context, a model.Actor, p ACPPrompt) (model.Workflow, error) {
	d, err := model.Read.GetACPDraft(ctx, a.OwnerID, p.SessionID)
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
	return prepareWorkflow(ctx, a, r, d.Object)
}

func acceptACPPrompt(ctx context.Context, tx *model.Queries, a model.Actor, p ACPPrompt, w model.Workflow, post *afterCommit) (string, error) {
	d, err := tx.ConsumeACPDraft(ctx, a.OwnerID, p.SessionID)
	if err == nil {
		if d.ActorKind != a.Kind || d.ActorSessionID != a.SessionID {
			return "", errs.ErrForbidden
		}
		if d.Kind == "workflow" {
			if w.ID != d.Object {
				return "", errs.ErrConflict
			}
			return model.NewID(model.PrefixMessage), startWorkflow(ctx, tx, a, &w, post)
		}
		if p.TargetID != "" || p.Mode != "" || len(p.Args) != 0 || p.Preview {
			return "", fmt.Errorf("%w: a new task only accepts a prompt", errs.ErrInvalid)
		}
		id := model.NewID(model.PrefixInput)
		j, launched, err := dispatch(ctx, tx, a, d.AgentID, d.ProjectID, p.Text, p.Images, d.Object, id)
		if err != nil {
			return "", err
		}
		if j.AgentID != d.AgentID || d.ProjectID != "" && j.ProjectID != d.ProjectID {
			return "", fmt.Errorf("%w: the selected task target changed", errs.ErrConflict)
		}
		post.add(func() { dispatched(context.WithoutCancel(ctx), j, launched) })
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
	if a.Kind == model.AuthorSuper {
		if parent, err = SuperParent(ctx, tx, a); err != nil {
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
	if root.Kind == "chat" {
		m, err := sendToSuperChat(ctx, tx, a, root.ObjectID, p.Text, p.Images, p.Mode, p.TargetID, post)
		return m.ID, err
	}
	if p.TargetID != "" || root.RuntimeID == "" {
		return "", fmt.Errorf("%w: invalid task target", errs.ErrForbidden)
	}
	id := model.NewID(model.PrefixInput)
	j, err := followUp(ctx, tx, a, root.ObjectID, p.Text, p.Images, p.Mode, id, post)
	if err == nil && j.ID != root.ObjectID {
		return "", fmt.Errorf("%w: task ID matches another task's number", errs.ErrConflict)
	}
	return id, err
}

func CloseACPRuntime(ctx context.Context, a model.Actor, sessionID string) error {
	if err := requireCaller(a); err != nil {
		return err
	}
	var (
		liveSession, machine string
		post                 afterCommit
	)
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		s, err := tx.GetPublicSession(ctx, a.OwnerID, sessionID)
		if err != nil {
			return err
		}
		if a.Kind == model.AuthorSuper {
			parent, err := SuperParent(ctx, tx, a)
			if err != nil {
				return err
			}
			if s.RootID != parent || s.Kind != "task" {
				return errs.ErrForbidden
			}
		}
		if s.ReadOnly {
			return errs.ErrForbidden
		}
		if s.Kind != "chat" && s.Kind != "task" {
			return fmt.Errorf("%w: only chats and tasks have a runtime", errs.ErrInvalid)
		}
		if s.RuntimeID == "" && s.Kind == "chat" {
			return nil
		}
		ses, ag, m, err := ownedSession(ctx, tx, a, s.RuntimeID)
		if err != nil {
			return err
		}
		if ses.Live {
			liveSession, machine = ses.ID, m.ID
		}
		ses.Live, ses.State, ses.UpdatedAt = false, model.SessionStopped, clock()
		if err := tx.SaveSession(ctx, model.SaveSessionParams(ses)); err != nil {
			return err
		}
		if s.Kind == "task" {
			j, err := tx.GetTask(ctx, s.ObjectID)
			if err != nil {
				return err
			}
			if !j.State.Terminal() {
				_, err = cancelTask(ctx, tx, a, j, &post)
				return err
			}
		}
		if err := tx.RetireSessionInputs(ctx, ses.ID); err != nil {
			return err
		}
		return queueSessionInputsFor(ctx, tx, a.OwnerID, ses, ag, &post)
	})
	if err != nil {
		return err
	}
	post.run()
	if liveSession != "" && Online(machine) {
		return CloseSession(context.WithoutCancel(ctx), machine, liveSession)
	}
	return nil
}

func ACPSessionAgent(ctx context.Context, a model.Actor, sessionID string) (model.Agent, bool, error) {
	if err := requireCaller(a); err != nil {
		return model.Agent{}, false, err
	}
	var (
		ag model.Agent
		ok bool
	)
	err := model.Snapshot(ctx, func(tx *model.Queries) error {
		var err error
		ag, ok, err = resolveACPSessionAgent(ctx, tx, a, sessionID)
		return err
	})
	return ag, ok, err
}

func SetACPSessionConfig(ctx context.Context, a model.Actor, sessionID, configID, value string) ([]acp.SessionConfigOption, error) {
	if err := requireHuman(a); err != nil {
		return nil, err
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, fmt.Errorf("%w: config option value is required", errs.ErrInvalid)
	}
	if configID != "model" && configID != "effort" {
		return nil, fmt.Errorf("%w: unsupported config option %q", errs.ErrInvalid, configID)
	}
	var opts []acp.SessionConfigOption
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		ag, ok, err := resolveACPSessionAgent(ctx, tx, a, sessionID)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: session has no configurable agent", errs.ErrInvalid)
		}
		switch configID {
		case "model":
			ag.Model = value
		case "effort":
			ag.Effort = value
		}
		if err := tx.SaveAgent(ctx, model.SaveAgentParams(ag)); err != nil {
			return err
		}
		opts = protocol.ConfigOptions(ag.Model, ag.Effort)
		return nil
	})
	if err != nil {
		return nil, err
	}
	Publish(ctx, a.OwnerID, PushAgents, nil)
	return opts, nil
}

func resolveACPSessionAgent(ctx context.Context, tx *model.Queries, a model.Actor, sessionID string) (model.Agent, bool, error) {
	if sessionID == "" {
		if a.Kind != model.AuthorHuman {
			return model.Agent{}, false, nil
		}
		ag, err := tx.OwnerSuperAgent(ctx, a.OwnerID)
		if errors.Is(err, sql.ErrNoRows) {
			return model.Agent{}, false, nil
		}
		return ag, err == nil, err
	}
	if d, err := tx.GetACPDraft(ctx, a.OwnerID, sessionID); err == nil {
		if d.ActorKind != a.Kind || d.ActorSessionID != a.SessionID {
			return model.Agent{}, false, errs.ErrNotFound
		}
		if d.Kind != "task" || d.AgentID == "" {
			return model.Agent{}, false, nil
		}
		ag, err := tx.GetAgent(ctx, d.AgentID)
		if errors.Is(err, sql.ErrNoRows) {
			return model.Agent{}, false, nil
		}
		return ag, err == nil, err
	} else if !errors.Is(err, sql.ErrNoRows) {
		return model.Agent{}, false, err
	}
	s, err := tx.GetPublicSession(ctx, a.OwnerID, sessionID)
	if err != nil {
		return model.Agent{}, false, err
	}
	if s.ReadOnly {
		return model.Agent{}, false, errs.ErrForbidden
	}
	switch s.Kind {
	case "chat":
		ag, err := tx.OwnerSuperAgent(ctx, a.OwnerID)
		if errors.Is(err, sql.ErrNoRows) {
			return model.Agent{}, false, nil
		}
		return ag, err == nil, err
	case "task":
		j, err := tx.GetTask(ctx, s.ObjectID)
		if err != nil {
			return model.Agent{}, false, err
		}
		ag, err := tx.GetAgent(ctx, j.AgentID)
		if errors.Is(err, sql.ErrNoRows) {
			return model.Agent{}, false, nil
		}
		return ag, err == nil, err
	default:
		return model.Agent{}, false, nil
	}
}
