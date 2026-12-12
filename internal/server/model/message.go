package model

import (
	"context"
	"database/sql"
	jsonv2 "encoding/json/v2"
	"time"

	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

type AuthorKind string

const (
	AuthorHuman    AuthorKind = "human"
	AuthorAgent    AuthorKind = "agent"
	AuthorSuper    AuthorKind = "super"
	AuthorSystem   AuthorKind = "system"
	AuthorWorkflow AuthorKind = "workflow"
)

type Author struct {
	Kind AuthorKind
	ID   string
}

type MessageKind string

const (
	MessageChat         MessageKind = "chat"
	MessageSystem       MessageKind = "system"
	MessageSessionReset MessageKind = "session_reset"
)

type Message struct {
	ID        string
	OwnerID   string
	ChatID    string
	Seq       int64
	Author    Author
	Kind      MessageKind
	Text      string
	Update    acp.SessionUpdate
	CreatedAt time.Time
}

const messageCols = `id, owner_id, chat_id, seq, author_kind, author_id, kind, text, payload, created_at`

func GetMessage(ctx context.Context, db Querier, id string) (Message, error) {
	return scanMessage(db.QueryRowContext(ctx, `SELECT `+messageCols+` FROM messages WHERE id = ?`, id))
}

func AppendMessage(ctx context.Context, tx *sql.Tx, m Message) (Message, error) {
	if m.OwnerID == "" {
		return m, errs.ErrInvalid
	}
	err := tx.QueryRowContext(ctx, `UPDATE owners SET super_seq = super_seq + 1 WHERE id = ? RETURNING super_seq`,
		m.OwnerID).Scan(&m.Seq)
	if err != nil {
		return m, mapErr(err)
	}
	var payload []byte
	if m.Update != nil {
		if payload, err = jsonv2.Marshal(m.Update); err != nil {
			return m, err
		}
	}
	_, err = exec(ctx, tx, `INSERT INTO messages(`+messageCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.OwnerID, m.ChatID, m.Seq, m.Author.Kind, m.Author.ID, m.Kind, m.Text, string(payload), ms(m.CreatedAt))
	return m, err
}

func ListMessages(ctx context.Context, db Querier, ownerID, chatID string, since int64, limit int) ([]Message, error) {
	if chatID != "" {
		rows, err := db.QueryContext(ctx, `SELECT `+messageCols+` FROM messages WHERE owner_id = ? AND chat_id = ? AND seq > ?
			ORDER BY seq LIMIT ?`, ownerID, chatID, since, limitOr(limit))
		return collect(rows, err, scanMessage)
	}
	rows, err := db.QueryContext(ctx, `SELECT `+messageCols+` FROM messages WHERE owner_id = ? AND seq > ?
		ORDER BY seq LIMIT ?`, ownerID, since, limitOr(limit))
	return collect(rows, err, scanMessage)
}

func ListLatestMessages(ctx context.Context, db Querier, ownerID, chatID string, limit int) ([]Message, error) {
	where, args := `owner_id = ?`, []any{ownerID}
	if chatID != "" {
		where, args = `owner_id = ? AND chat_id = ?`, append(args, chatID)
	}
	rows, err := db.QueryContext(ctx, `SELECT `+messageCols+` FROM (SELECT `+messageCols+` FROM messages
		WHERE `+where+` ORDER BY seq DESC LIMIT ?) ORDER BY seq`, append(args, limitOr(limit))...)
	return collect(rows, err, scanMessage)
}

func DeleteMessage(ctx context.Context, db Executor, ownerID, id string) error {
	_, err := exec(ctx, db, `DELETE FROM messages WHERE owner_id = ? AND id = ?`, ownerID, id)
	return err
}

func scanMessage(s scanner) (Message, error) {
	var m Message
	var authorKind, kind, payload string
	var created int64
	if err := s.Scan(&m.ID, &m.OwnerID, &m.ChatID, &m.Seq, &authorKind, &m.Author.ID, &kind, &m.Text, &payload, &created); err != nil {
		return m, mapErr(err)
	}
	m.Author.Kind, m.Kind, m.CreatedAt = AuthorKind(authorKind), MessageKind(kind), tm(created)
	if payload != "" {
		return m, jsonv2.Unmarshal([]byte(payload), &m.Update, jsonv2.WithUnmarshalers(acp.Unmarshalers()))
	}
	return m, nil
}
