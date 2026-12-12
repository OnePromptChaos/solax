package model

import (
	"context"
	"database/sql"
	"time"

	"github.com/austiecodes/solax/internal/server/model/db"
)

type Chat struct {
	ID        string
	OwnerID   string
	SessionID string
	Title     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func SaveChat(ctx context.Context, tx *sql.Tx, c Chat) error {
	return mapErr(db.New(tx).SaveChat(ctx, db.SaveChatParams{
		ID: c.ID, OwnerID: c.OwnerID, SessionID: c.SessionID,
		Title: c.Title, CreatedAt: ms(c.CreatedAt), UpdatedAt: ms(c.UpdatedAt),
	}))
}

func GetChat(ctx context.Context, conn db.DBTX, id string) (Chat, error) {
	row, err := db.New(conn).GetChat(ctx, id)
	return chatFromRow(row), mapErr(err)
}

func GetChatBySession(ctx context.Context, conn db.DBTX, sessionID string) (Chat, error) {
	row, err := db.New(conn).GetChatBySession(ctx, sessionID)
	return chatFromRow(row), mapErr(err)
}

func DefaultChat(ctx context.Context, conn db.DBTX, ownerID string) (Chat, error) {
	row, err := db.New(conn).DefaultChat(ctx, ownerID)
	return chatFromRow(row), mapErr(err)
}

func ListChats(ctx context.Context, conn db.DBTX, ownerID string, limit int) ([]Chat, error) {
	rows, err := db.New(conn).ListChats(ctx, db.ListChatsParams{OwnerID: ownerID, Limit: int64(limitOr(limit))})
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
		ID: row.ID, OwnerID: row.OwnerID, SessionID: row.SessionID,
		Title: row.Title, CreatedAt: tm(row.CreatedAt), UpdatedAt: tm(row.UpdatedAt),
	}
}
