package model

import (
	"context"
	"database/sql"
	"time"

	"github.com/austiecodes/solax/internal/server/model/db"
)

type Chat struct {
	ID        ID
	OwnerID   ID
	SessionID ID
	Title     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func SaveChat(ctx context.Context, tx *sql.Tx, c Chat) error {
	return mapErr(db.New(tx).SaveChat(ctx, db.SaveChatParams{
		ID: string(c.ID), OwnerID: string(c.OwnerID), SessionID: string(c.SessionID),
		Title: c.Title, CreatedAt: ms(c.CreatedAt), UpdatedAt: ms(c.UpdatedAt),
	}))
}

func GetChat(ctx context.Context, conn db.DBTX, id ID) (Chat, error) {
	row, err := db.New(conn).GetChat(ctx, string(id))
	return chatFromRow(row), mapErr(err)
}

func GetChatBySession(ctx context.Context, conn db.DBTX, sessionID ID) (Chat, error) {
	row, err := db.New(conn).GetChatBySession(ctx, string(sessionID))
	return chatFromRow(row), mapErr(err)
}

func DefaultChat(ctx context.Context, conn db.DBTX, ownerID ID) (Chat, error) {
	row, err := db.New(conn).DefaultChat(ctx, string(ownerID))
	return chatFromRow(row), mapErr(err)
}

func ListChats(ctx context.Context, conn db.DBTX, ownerID ID, limit int) ([]Chat, error) {
	rows, err := db.New(conn).ListChats(ctx, db.ListChatsParams{OwnerID: string(ownerID), Limit: int64(limitOr(limit))})
	if err != nil || len(rows) == 0 {
		return nil, mapErr(err)
	}
	chats := make([]Chat, len(rows))
	for i, row := range rows {
		chats[i] = chatFromRow(row)
	}
	return chats, nil
}

func chatFromRow(row db.Chat) Chat {
	return Chat{
		ID: ID(row.ID), OwnerID: ID(row.OwnerID), SessionID: ID(row.SessionID),
		Title: row.Title, CreatedAt: tm(row.CreatedAt), UpdatedAt: tm(row.UpdatedAt),
	}
}
