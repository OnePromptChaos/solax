package agent

import (
	"context"
	"strings"
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type fakeRuntime struct{ kind protocol.Kind }

func (d fakeRuntime) Kind() protocol.Kind                  { return d.kind }
func (d fakeRuntime) Fingerprint() string                  { return "" }
func (d fakeRuntime) Probe(context.Context) (Probe, error) { return Probe{OK: true}, nil }
func (d fakeRuntime) Start(context.Context, SessionSpec) (Session, error) {
	return nil, nil
}

func TestFind(t *testing.T) {
	ds := []Runtime{fakeRuntime{protocol.KindPi}, fakeRuntime{protocol.KindCodex}, fakeRuntime{protocol.KindClaude}}
	d, err := Find(ds, protocol.KindCodex)
	if err != nil || d.Kind() != protocol.KindCodex {
		t.Fatalf("Find(codex) = %v, %v", d, err)
	}
	if _, err := Find(ds, protocol.Kind("nope")); err == nil {
		t.Fatal("Find of an unknown kind returned no error")
	}
}

func TestInlineReminders(t *testing.T) {
	if got := InlineReminders(protocol.Input{PromptRequest: protocol.Prompt("hi", "")}); got != "hi" {
		t.Errorf("no reminders = %q, want %q", got, "hi")
	}
	got := InlineReminders(protocol.Input{Reminders: []string{"a", "b"}, PromptRequest: protocol.Prompt("hi", "")})
	if want := "<system-reminder>\na\n</system-reminder>\n\n<system-reminder>\nb\n</system-reminder>\n\nhi"; got != want {
		t.Errorf("inline = %q, want %q", got, want)
	}
	got = InlineReminders(protocol.Input{Reminders: []string{"a"}})
	if want := "<system-reminder>\na\n</system-reminder>"; got != want {
		t.Errorf("no text = %q, want %q", got, want)
	}
}

func TestNormalizeTitleAndSessionTitle(t *testing.T) {
	if got := NormalizeTitle("   \n\t\u200b  "); got != "" {
		t.Fatalf("empty title = %q, want empty", got)
	}
	if _, ok := SessionTitle("   "); ok {
		t.Fatal("SessionTitle accepted blank title")
	}
	ev, ok := SessionTitle("  Fix\tWebSocket\nreconnect\x00bug  ")
	if !ok {
		t.Fatal("SessionTitle rejected valid title")
	}
	u, ok := ev.Update.(acp.SessionUpdateSessionInfoUpdate)
	if !ok || u.Title.Or("") != "Fix WebSocket reconnect bug" {
		t.Fatalf("update = %+v", ev.Update)
	}
	long := strings.Repeat("a", 250)
	if got := NormalizeTitle(long); len([]rune(got)) != maxSessionTitleRunes {
		t.Fatalf("long title len = %d, want %d", len([]rune(got)), maxSessionTitleRunes)
	}
}
