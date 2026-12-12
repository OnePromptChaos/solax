package model

import (
	"context"
	"maps"
	"path/filepath"
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestMigrateAddsMessageUpdates(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "solax.db")
	db := databaseAt(t, path, 21)
	for _, q := range []string{
		"INSERT INTO owners(id, created_at) VALUES ('own_a', 1)",
		`INSERT INTO messages(id, owner_id, chat_id, seq, author_kind, author_id, kind, text, created_at) VALUES
			('msg_1', 'own_a', '', 1, 'system', '', 'system', '[task tsk_1 T-1] agent coder: done', 0),
			('msg_2', 'own_a', '', 2, 'system', '', 'system', '[workflow wfl_1] release: asks: Ship it?', 0),
			('msg_3', 'own_a', '', 3, 'system', '', 'system', 'Compacted the context.', 0),
			('msg_4', 'own_a', '', 4, 'human', '', 'chat', '[task tsk_1] agent coder: done', 0)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	if err := Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer Close()
	msgs, err := Read.ListMessages(ctx, "own_a", 0, 10)
	if err != nil || len(msgs) != 4 {
		t.Fatalf("messages = %+v (%v)", msgs, err)
	}
	children := map[string]protocol.Child{}
	for _, m := range msgs {
		if m.Payload.Update == nil {
			continue
		}
		u, ok := m.Payload.Update.(acp.SessionUpdateSubagentUpdate)
		c, isChild := protocol.ChildOf(u)
		if !ok || !isChild {
			t.Fatalf("message %s has update %s, want a child", m.ID, m.Payload.Update.Tag())
		}
		children[m.ID] = c
	}
	want := map[string]protocol.Child{
		"msg_1": {Kind: protocol.ChildTask, Code: "T-1"},
		"msg_2": {Kind: protocol.ChildWorkflow, Question: "Ship it?"},
	}
	if !maps.Equal(children, want) {
		t.Fatalf("children = %+v, want %+v", children, want)
	}
	if msgs[0].Text != "[task tsk_1 T-1] agent coder: done" {
		t.Fatalf("the migration changed the text: %q", msgs[0].Text)
	}
}
