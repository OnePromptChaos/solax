package command

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"reflect"
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

func TestACPRoundTrip(t *testing.T) {
	cmds := []Command{
		{Name: "clear", Description: "Clear history", Aliases: []string{"reset", "new"}, Source: SourceBuiltin, Scope: ScopeSuper, Resets: true},
		{Name: "compact", Description: "Compact history", ArgsHint: "[focus]", Source: SourceBuiltin},
		{Name: "review", Description: "Review code", ArgsHint: "[pr]", Source: SourceSkill},
		{Name: "vim", Unsupported: UnsupportedTerminal},
		{Name: "plain"},
	}
	data, err := jsonv2.Marshal(acp.UpdateSessionNotification{SessionID: "s", Update: Update(cmds)})
	if err != nil {
		t.Fatal(err)
	}
	if err := acp.Validate[acp.UpdateSessionNotification](data); err != nil {
		t.Fatalf("invalid ACP notification: %v: %s", err, data)
	}
	n, err := acp.Decode[acp.UpdateSessionNotification](data)
	if err != nil {
		t.Fatal(err)
	}
	u, ok := n.Update.As[acp.SessionUpdateAvailableCommandsUpdate]()
	if !ok {
		t.Fatalf("update = %s, want available_commands_update", n.Update.Tag())
	}
	if got := FromACP(u.AvailableCommands); !reflect.DeepEqual(got, cmds) {
		t.Fatalf("FromACP = %+v, want %+v", got, cmds)
	}
	if _, ok := u.AvailableCommands[2].As[acp.AvailableCommandSkill](); !ok {
		t.Fatalf("skill = %+v, want an ACP skill", u.AvailableCommands[2])
	}
	plain, _ := u.AvailableCommands[4].As[acp.AvailableCommandCommand]()
	if plain.Meta != nil {
		t.Fatalf("command without Solax fields has _meta %v", plain.Meta)
	}
}

func TestFromACPIgnoresForeignMeta(t *testing.T) {
	cmd := acp.AvailableCommandCommand{Name: "x", Description: "y", Meta: acp.Meta{"example.org/key": jsontext.Value(`1`)}}
	got := FromACP([]acp.AvailableCommand{acp.NewAvailableCommand(cmd)})
	if want := []Command{{Name: "x", Description: "y"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("FromACP = %+v, want %+v", got, want)
	}
}
