package cli

import (
	"testing"
	"time"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestOldestChat(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	chats := []protocol.Chat{
		{ID: "c_new", CreatedAt: t0.Add(time.Hour)},
		{ID: "c_b", CreatedAt: t0},
		{ID: "c_a", CreatedAt: t0},
	}
	if got := oldestChat(chats); got != "c_a" {
		t.Fatalf("oldestChat = %q, want c_a", got)
	}
	if got := oldestChat(nil); got != "" {
		t.Fatalf("oldestChat(nil) = %q, want empty", got)
	}
}

func TestInChat(t *testing.T) {
	for _, tc := range []struct {
		chat, got string
		want      bool
	}{
		{"", "c1", true},
		{"", "", true},
		{"c1", "c1", true},
		{"c1", "c2", false},
		{"c1", "", false},
	} {
		if got := inChat(tc.chat, tc.got); got != tc.want {
			t.Errorf("inChat(%q, %q) = %v, want %v", tc.chat, tc.got, got, tc.want)
		}
	}
}
