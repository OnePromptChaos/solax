package model

import (
	"context"

	"github.com/austiecodes/solax/internal/errs"
)

type AuthorKind string

const (
	AuthorHuman    AuthorKind = "human"
	AuthorAgent    AuthorKind = "agent"
	AuthorSuper    AuthorKind = "super"
	AuthorDelegate AuthorKind = "delegate"
	AuthorSystem   AuthorKind = "system"
	AuthorWorkflow AuthorKind = "workflow"
)

func (k AuthorKind) CanDelegate() bool {
	return k == AuthorDelegate
}

type MessageKind string

const (
	MessageChat         MessageKind = "chat"
	MessageSystem       MessageKind = "system"
	MessageSessionReset MessageKind = "session_reset"
)

func (q *Queries) AppendMessage(ctx context.Context, m Message) (Message, error) {
	if m.OwnerID == "" {
		return m, errs.ErrInvalid
	}
	seq, err := q.NextMessageSeq(ctx, m.OwnerID)
	if err != nil {
		return m, err
	}
	m.Seq = seq
	return m, q.InsertMessage(ctx, InsertMessageParams(m))
}
