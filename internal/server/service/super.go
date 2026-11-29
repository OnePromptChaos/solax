package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/ir"
)

func SendToSuper(ctx context.Context, a model.Actor, text string) (model.Message, error) {
	if err := requireHuman(a); err != nil {
		return model.Message{}, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return model.Message{}, fmt.Errorf("%w: empty message", errs.ErrInvalid)
	}
	var m model.Message
	err := model.Atomic(ctx, func(tx *sql.Tx) error {
		ses, err := superSession(ctx, tx)
		if err != nil {
			return err
		}
		now := clock()
		m, err = model.AppendMessage(ctx, tx, model.Message{
			ID: model.NewIDAt(model.PrefixMessage, now), OwnerID: a.OwnerID, Author: a.Author(), Kind: model.MessageChat, Text: text, CreatedAt: now,
		})
		if err != nil {
			return err
		}
		return model.AddInput(ctx, tx, model.Input{ID: model.NewIDAt(model.PrefixInput, now), SessionID: ses.ID, Text: "[user] " + text, CreatedAt: now})
	})
	if err != nil {
		return model.Message{}, err
	}
	Publish(ctx, a.OwnerID, PushMessage, model.WireMessage(m))
	Wake()
	return m, nil
}

func SuperReply(ctx context.Context, a model.Actor, text string) (model.Message, error) {
	if a.Kind != model.AuthorSuper {
		return model.Message{}, errs.ErrForbidden
	}
	var m model.Message
	err := model.Atomic(ctx, func(tx *sql.Tx) error {
		var err error
		m, err = appendSuper(ctx, tx, a.OwnerID, model.Author{Kind: model.AuthorSuper, ID: a.ID}, model.MessageChat, text)
		return err
	})
	if err == nil {
		Publish(ctx, a.OwnerID, PushMessage, model.WireMessage(m))
	}
	return m, err
}

func superSession(ctx context.Context, tx *sql.Tx) (model.Session, error) {
	ag, err := superAgent(ctx, tx)
	if err != nil {
		return model.Session{}, err
	}
	ses, err := model.GetSessionFor(ctx, tx, ag.ID, "")
	if err == nil {
		return ses, nil
	}
	if !errors.Is(err, errs.ErrNotFound) {
		return model.Session{}, err
	}
	now := clock()
	ses = model.Session{ID: model.NewIDAt(model.PrefixSession, now), AgentID: ag.ID, State: model.SessionStopped, UpdatedAt: now}
	return ses, model.SaveSession(ctx, tx, ses)
}

func appendSuper(ctx context.Context, tx *sql.Tx, owner model.ID, author model.Author, kind model.MessageKind, text string) (model.Message, error) {
	now := clock()
	return model.AppendMessage(ctx, tx, model.Message{
		ID: model.NewIDAt(model.PrefixMessage, now), OwnerID: owner, Author: author, Kind: kind, Text: text, CreatedAt: now,
	})
}

func superEvent(ctx context.Context, tx *sql.Tx, ses model.Session, ev ir.Event, post *afterCommit) error {
	if ev.Type != ir.ItemCompleted || ev.Item == nil || ev.Item.Kind != ir.ItemAgentMessage {
		return nil
	}
	text := strings.TrimSpace(ev.Item.Text)
	if text == "" {
		return nil
	}
	ag, err := model.GetAgent(ctx, tx, ses.AgentID)
	if err != nil {
		return err
	}
	m, err := model.GetMachine(ctx, tx, ag.MachineID)
	if err != nil {
		return err
	}
	msg, err := appendSuper(ctx, tx, m.OwnerID, model.Author{Kind: model.AuthorSuper, ID: ag.ID}, model.MessageChat, text)
	if err != nil {
		return err
	}
	post.add(func() { Publish(context.WithoutCancel(ctx), m.OwnerID, PushMessage, model.WireMessage(msg)) })
	return nil
}

func taskFinished(ctx context.Context, tx *sql.Tx, j model.Task, ag model.Agent, post *afterCommit) error {
	if j.WorkflowID != "" {
		post.add(func() { WakeWorkflow(j.WorkflowID) })
	}
	mode := finishMode(j)
	if mode == "" {
		return nil
	}
	head := fmt.Sprintf("[task %s] agent %s: %s", j.ID, ag.Name, j.State)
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
	if mode == ir.ModeNote {
		text = clip(text, noteClip)
	}
	return toSuper(ctx, tx, j.OwnerID, head, text, mode, post)
}

func toSuper(ctx context.Context, tx *sql.Tx, owner model.ID, head, text string, mode ir.InputMode, post *afterCommit) error {
	if text == "" {
		text = head
	}
	if err := superInput(ctx, tx, mode, text); err != nil {
		return err
	}
	msg, err := appendSuper(ctx, tx, owner, model.Author{Kind: model.AuthorSystem}, model.MessageSystem, head)
	if err != nil {
		return err
	}
	post.add(func() { Publish(context.WithoutCancel(ctx), owner, PushMessage, model.WireMessage(msg)) })
	return nil
}

func superInput(ctx context.Context, tx *sql.Tx, mode ir.InputMode, text string) error {
	ses, err := superSession(ctx, tx)
	if errors.Is(err, errs.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	now := clock()
	return model.AddInput(ctx, tx, model.Input{ID: model.NewIDAt(model.PrefixInput, now), SessionID: ses.ID, Mode: mode, Text: text, CreatedAt: now})
}

type afterCommit []func()

func (p *afterCommit) add(fn func()) { *p = append(*p, fn) }

func (p *afterCommit) run() {
	for _, fn := range *p {
		fn()
	}
}

func SuperMessages(ctx context.Context, a model.Actor, since int64, limit int) ([]model.Message, error) {
	if err := requireManager(a); err != nil {
		return nil, err
	}
	return model.ListMessages(ctx, model.ReadDB, a.OwnerID, since, limit)
}
