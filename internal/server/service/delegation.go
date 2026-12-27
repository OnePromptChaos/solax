package service

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/protocol"
)

func isProjectRoot(j model.Task) bool {
	return j.RequestedBy == model.AuthorHuman && j.WorkflowID == "" && j.ParentSessionID == ""
}

func (s *Service) DelegationParent(ctx context.Context, a model.Actor) (string, error) {
	return delegationParent(ctx, s.store.Read, a)
}

func delegationParent(ctx context.Context, tx *model.Queries, a model.Actor) (string, error) {
	if a.Kind != model.AuthorDelegate || a.SessionID == "" {
		return "", errs.ErrForbidden
	}
	ses, err := tx.GetSession(ctx, a.SessionID)
	if err != nil {
		return "", err
	}
	if ses.Subject() != a.ID || ses.Closed {
		return "", errs.ErrForbidden
	}
	if ses.TaskID == "" || ses.TaskID != a.TaskID || ses.TokenEpoch != a.TokenEpoch {
		return "", errs.ErrForbidden
	}
	t, err := loadTaskTarget(ctx, tx, ses.TargetKind, ses.BotID, ses.MachineID, ses.Runtime)
	if err != nil {
		return "", err
	}
	m := t.Machine
	if (t.HasBot && t.Bot.Deleted) || m.OwnerID != a.OwnerID || m.State != model.MachineApproved {
		return "", errs.ErrForbidden
	}
	j, err := tx.GetTask(ctx, ses.TaskID)
	if err != nil {
		return "", err
	}
	if j.OwnerID != a.OwnerID || j.SessionID != ses.ID || j.TargetKind != ses.TargetKind || j.BotID != ses.BotID ||
		j.MachineID != ses.MachineID || j.Runtime != ses.Runtime ||
		!isProjectRoot(j) || j.State == model.TaskCancelled {
		return "", errs.ErrForbidden
	}
	return protocol.PublicSessionID("task", j.ID), nil
}

func parentForDispatch(ctx context.Context, tx *model.Queries, a model.Actor) (string, error) {
	switch a.Kind {
	case model.AuthorDelegate:
		return delegationParent(ctx, tx, a)
	case model.AuthorWorkflow:
		return protocol.PublicSessionID("workflow", a.ID), nil
	default:
		return "", nil
	}
}

func (s *Service) queueParentInput(ctx context.Context, tx *model.Queries, owner, parent string, mode protocol.InputMode, text string, post *afterCommit) error {
	p, err := tx.GetPublicSession(ctx, owner, parent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if p.ReadOnly || p.ParentID != "" {
		return nil
	}
	now := s.clock()
	runtime := p.RuntimeID
	if p.Kind != "task" {
		return nil
	}
	j, err := tx.GetTask(ctx, p.ObjectID)
	if err != nil {
		return err
	}
	if !isProjectRoot(j) || j.State == model.TaskCancelled || runtime == "" {
		return nil
	}
	ses, err := tx.GetSession(ctx, runtime)
	if err != nil {
		return err
	}
	if ses.Closed {
		return nil
	}
	if mode != protocol.ModeNote && j.State.Terminal() {
		j.State, j.Error, j.UpdatedAt = model.TaskQueued, "", now
		if err := tx.SaveTask(ctx, model.SaveTaskParams(j)); err != nil {
			return err
		}
		post.add(func() { s.publishTask(context.WithoutCancel(ctx), j) })
	}
	return tx.AddInput(ctx, model.AddInputParams{ID: model.NewIDAt(model.PrefixInput, now), SessionID: runtime, Mode: mode, Text: text, System: true, CreatedAt: now})
}

func (s *Service) taskFinished(ctx context.Context, tx *model.Queries, j model.Task, t resolvedTarget, post *afterCommit) error {
	if j.WorkflowID != "" {
		post.add(func() { s.wakeWorkflow(j.WorkflowID) })
	}
	mode := finishMode(j)
	if mode == "" {
		return nil
	}
	head := fmt.Sprintf("[task %s] %s: %s", taskTag(j), t.label(), j.State)
	var b strings.Builder
	b.WriteString(head)
	if j.Error != "" {
		b.WriteString("\nerror: ")
		b.WriteString(j.Error)
	}
	if j.Result != "" {
		b.WriteString("\nresult:\n")
		b.WriteString(j.Result)
	}
	text := b.String()
	if mode == protocol.ModeNote {
		text = clip(text, noteClip)
	}
	return s.taskReport(ctx, tx, j, cmp.Or(j.Error, j.Result, head), text, mode, post)
}

func (s *Service) taskReport(ctx context.Context, tx *model.Queries, j model.Task, content, reminder string, mode protocol.InputMode, post *afterCommit) error {
	child := protocol.Child{Kind: protocol.ChildTask, State: string(j.State)}
	if j.Number > 0 {
		child.Code = j.Code()
	}
	return s.deliverChildReport(ctx, tx, childReport{
		owner: j.OwnerID, parent: j.ParentSessionID, sender: protocol.PublicSessionID("task", j.ID),
		child: child, content: content, reminder: reminder, mode: mode,
	}, post)
}

type childReport struct {
	owner, parent, sender string
	child                 protocol.Child
	content, reminder     string
	mode                  protocol.InputMode
}

func (s *Service) deliverChildReport(ctx context.Context, tx *model.Queries, r childReport, post *afterCommit) error {
	owner, parent, sender := r.owner, r.parent, r.sender
	if parent == "" {
		return nil
	}
	pub, err := tx.GetPublicSession(ctx, owner, sender)
	if err != nil {
		return err
	}
	if pub.ReadOnly || pub.ParentID != parent {
		return nil
	}
	if r.reminder != "" {
		if err := s.queueParentInput(ctx, tx, owner, parent, r.mode, r.reminder, post); err != nil {
			return err
		}
	}
	now := s.clock()
	id := model.NewIDAt(model.PrefixMessage, now)
	var meta acp.Meta
	if err := meta.Set(protocol.ACPChildKey, r.child); err != nil {
		return err
	}
	msg := acp.SessionUpdateSessionMessage{
		MessageID:          acp.MessageID(id),
		SenderSessionID:    optional.Of(acp.SessionID(sender)),
		RecipientSessionID: optional.Of(acp.SessionID(parent)),
		SenderMessageID:    optional.Of(acp.MessageID("report/" + id)),
		Content:            optional.Of([]acp.ContentBlock{acp.ContentBlockText{Text: r.content}}),
		Meta:               optional.Of(meta),
	}
	return s.appendReportPair(ctx, tx, owner, msg)
}

func (s *Service) appendReportPair(ctx context.Context, tx *model.Queries, owner string, msg acp.SessionUpdateSessionMessage) error {
	now := s.clock()
	write := func(session, key string, u acp.SessionUpdateSessionMessage) error {
		ev := protocol.NewEvent("", u)
		ev.SessionID, ev.At = acp.SessionID(session), now
		b, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		return tx.AppendPublicEvent(ctx, owner, session, key, string(b))
	}
	if err := write(string(msg.RecipientSessionID.Or("")), "message/"+string(msg.MessageID), msg); err != nil {
		return err
	}
	msg.RecipientMessageID = optional.Of(msg.MessageID)
	msg.MessageID = msg.SenderMessageID.Or("")
	msg.SenderMessageID = optional.Value[acp.MessageID]{}
	return write(string(msg.SenderSessionID.Or("")), string(msg.MessageID), msg)
}
