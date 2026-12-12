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
	atomic_(t, func(tx *sql.Tx) error {
		for _, id := range []string{a.OwnerID, other.OwnerID} {
			if err := SaveOwner(ctx, tx, Owner{ID: id}); err != nil {
				return err
			}
		}
		for _, chat := range []Chat{other, c, b, a} {
			if err := SaveChat(ctx, tx, chat); err != nil {
				return err
			}
		}
		return nil
	})

	if got, err := DefaultChat(ctx, ReadDB, a.OwnerID); err != nil || got != a {
		t.Fatalf("default = %+v, %v, want %+v", got, err, a)
	}
	for limit, want := range map[int][]Chat{0: {c, b, a}, 2: {c, b}} {
		if got, err := ListChats(ctx, ReadDB, a.OwnerID, limit); err != nil || !slices.Equal(got, want) {
			t.Fatalf("limit %d: got %+v, %v, want %+v", limit, got, err, want)
		}
	}
	if got, err := GetChat(ctx, ReadDB, other.ID); err != nil || got != other {
		t.Fatalf("chat with zero creation time = %+v, %v", got, err)
	}
	if _, err := GetChatBySession(ctx, ReadDB, ""); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("empty session: got %v, want not found", err)
	}
	if chats, err := ListChats(ctx, ReadDB, "own_missing", 0); err != nil || chats != nil {
		t.Fatalf("unknown owner: got %+v, %v, want nil, nil", chats, err)
	}
}

func TestChatUpsertAndRollback(t *testing.T) {
	open(t)
	ctx := t.Context()
	owner, _, _ := seed(t)
	chat := Chat{ID: "cht_1", OwnerID: owner.ID, CreatedAt: t0}
	atomic_(t, func(tx *sql.Tx) error {
		if err := SaveChat(ctx, tx, chat); err != nil {
			return err
		}
		chat.Title, chat.SessionID, chat.UpdatedAt = "New title", "ses_1", t0.Add(time.Millisecond)
		update := chat
		update.OwnerID, update.CreatedAt = "own_other", time.Time{}
		if err := SaveChat(ctx, tx, update); err != nil {
			return err
		}
		if got, err := GetChatBySession(ctx, tx, chat.SessionID); err != nil || got != chat {
			t.Fatalf("updated chat in transaction = %+v, %v, want %+v", got, err, chat)
		}
		return nil
	})
	err := Atomic(ctx, func(tx *sql.Tx) error {
		changed := chat
		changed.Title = "Rolled back"
		if err := SaveChat(ctx, tx, changed); err != nil {
			return err
		}
		changed.ID = "cht_2"
		return SaveChat(ctx, tx, changed)
	})
	if !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("duplicate session: got %v, want conflict", err)
	}
	if got, err := GetChat(ctx, ReadDB, chat.ID); err != nil || got != chat {
		t.Fatalf("chat after rollback = %+v, %v, want %+v", got, err, chat)
	}
}
