package model

import (
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/errs"
)

func TestChatOrderAndScope(t *testing.T) {
	open(t)
	ctx := t.Context()
	a := Chat{ID: "cht_a", OwnerID: "own_1", CreatedAt: t0, UpdatedAt: t0}
	b := Chat{ID: "cht_b", OwnerID: "own_1", CreatedAt: t0, UpdatedAt: t0}
	c := Chat{ID: "cht_c", OwnerID: "own_1", CreatedAt: t0.Add(time.Second), UpdatedAt: t0.Add(time.Second)}
	other := Chat{ID: "cht_other", OwnerID: "own_2", UpdatedAt: t0.Add(time.Hour)}
	atomic_(t, func(tx *Queries) error {
		for _, id := range []string{a.OwnerID, other.OwnerID} {
			if err := tx.CreateOwner(ctx, id, time.Time{}); err != nil {
				return err
			}
		}
		for _, chat := range []Chat{other, c, b, a} {
			if err := tx.CreateChat(ctx, CreateChatParams(chat)); err != nil {
				return err
			}
		}
		return nil
	})

	if got, err := Read.DefaultChat(ctx, a.OwnerID); err != nil || got != a {
		t.Fatalf("default = %+v, %v, want %+v", got, err, a)
	}
	for limit, want := range map[int][]string{0: {c.ID, b.ID, a.ID}, 2: {c.ID, b.ID}} {
		rows, err := Read.ListPublicRoots(ctx, ListPublicRootsParams{OwnerID: a.OwnerID, PageSize: Limit(limit)})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range rows {
			got = append(got, c.PublicSession.ObjectID)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("limit %d: got %v, want %v", limit, got, want)
		}
	}
	if got, err := Read.GetChat(ctx, other.ID); err != nil || got != other {
		t.Fatalf("chat with zero creation time = %+v, %v", got, err)
	}
	if _, err := Read.GetChatBySession(ctx, ""); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("empty session: got %v, want not found", err)
	}
	if chats, err := Read.ListPublicRoots(ctx, ListPublicRootsParams{OwnerID: "own_missing", PageSize: Limit(0)}); err != nil || chats != nil {
		t.Fatalf("unknown owner: got %+v, %v, want nil, nil", chats, err)
	}
}

func TestChatUpdatesAndRollback(t *testing.T) {
	open(t)
	ctx := t.Context()
	owner, _, _ := seed(t)
	chat := Chat{ID: "cht_1", OwnerID: owner.ID, CreatedAt: t0}
	atomic_(t, func(tx *Queries) error {
		if err := tx.CreateChat(ctx, CreateChatParams(chat)); err != nil {
			return err
		}
		chat.Title, chat.SessionID, chat.UpdatedAt = "New title", "ses_1", t0.Add(time.Millisecond)
		if err := tx.BindChatSession(ctx, chat.SessionID, chat.ID); err != nil {
			return err
		}
		if err := tx.TouchChat(ctx, chat.UpdatedAt, chat.ID); err != nil {
			return err
		}
		if _, err := tx.RenameChat(ctx, "Wrong owner", "own_other", chat.ID); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("rename by another owner: %v", err)
		}
		if got, err := tx.RenameChat(ctx, chat.Title, chat.OwnerID, chat.ID); err != nil || got != chat {
			t.Fatalf("rename = %+v, %v", got, err)
		}
		if got, err := tx.GetChatBySession(ctx, chat.SessionID); err != nil || got != chat {
			t.Fatalf("updated chat in transaction = %+v, %v, want %+v", got, err, chat)
		}
		return nil
	})
	err := Atomic(ctx, func(tx *Queries) error {
		if err := tx.UpdateChat(ctx, "Rolled back", t0.Add(2*time.Millisecond), chat.ID); err != nil {
			return err
		}
		other := chat
		other.ID = "cht_2"
		return tx.CreateChat(ctx, CreateChatParams(other))
	})
	if !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("duplicate session: got %v, want conflict", err)
	}
	if got, err := Read.GetChat(ctx, chat.ID); err != nil || got != chat {
		t.Fatalf("chat after rollback = %+v, %v, want %+v", got, err, chat)
	}
}
