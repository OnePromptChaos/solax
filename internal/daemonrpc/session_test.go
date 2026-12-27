package daemonrpc

import (
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acprpc"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestSessionRequests(t *testing.T) {
	machine := protocol.MachineInfo{Home: "/home/user", DataDir: "/home/user/.solax"}
	start := protocol.SessionStart{SessionID: "ses_1", Bot: "coder", Runtime: protocol.KindPi, Role: protocol.RoleWorker, LastSeq: 42, Instructions: "Read the tests.", Model: "small", Effort: "low", Workspace: protocol.Workspace{Kind: protocol.WorkspaceLocal, Path: "~/src"}}
	for _, resume := range []bool{false, true} {
		if resume {
			start.Resume = &protocol.SessionRef{Kind: protocol.KindPi, NativeID: "session-1"}
		}
		method, params, err := StartRequest(machine, start)
		if err != nil {
			t.Fatal(err)
		}
		req, err := acprpc.Request(15, method, params)
		if err != nil {
			t.Fatal(err)
		}
		data, err := req.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		if err := acp.Validate[acp.ClientRequest](data); err != nil {
			t.Fatal(err)
		}
		msg, bad := acprpc.Decode(data)
		if bad != nil || string(msg.ID) != "15" {
			t.Fatalf("request %s: %v", data, bad)
		}
		var setup acp.NewSessionRequest
		var id acp.SessionID
		if resume {
			r, err := acp.Decode[acp.ResumeSessionRequest](msg.Params)
			if err != nil || r.SessionID != "ses_1" || r.Cwd != "/home/user/src" {
				t.Fatalf("resume = %+v, %v", r, err)
			}
			setup = acp.NewSessionRequest{Cwd: r.Cwd, Meta: r.Meta, ConfigOptions: r.ConfigOptions, SystemPrompt: r.SystemPrompt}
			id = r.SessionID
		} else {
			r, err := acp.Decode[acp.NewSessionRequest](msg.Params)
			if err != nil || r.Cwd != "/home/user/src" || len(r.ConfigOptions) != 2 || r.SystemPrompt == nil {
				t.Fatalf("new = %+v, %v", r, err)
			}
			setup = r
		}
		got, err := ParseStart(setup, id)
		if err != nil || got.TargetKind != protocol.TargetBot || got.SessionID != start.SessionID || got.LastSeq != 42 || got.Model != start.Model || got.Effort != start.Effort || got.Instructions != start.Instructions || got.Workspace.Path != "/home/user/src" || (got.Resume != nil) != resume {
			t.Fatalf("start = %+v, %v", got, err)
		}
	}
}

func TestMachinePath(t *testing.T) {
	machine := protocol.MachineInfo{Home: "/home/user"}
	for _, tt := range []struct {
		input, want string
	}{
		{input: "~", want: "/home/user"},
		{input: "~/src", want: "/home/user/src"},
		{input: "/srv/project", want: "/srv/project"},
	} {
		if got := MachinePath(machine, tt.input); got != tt.want {
			t.Fatalf("MachinePath(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
	if got := MachinePath(protocol.MachineInfo{}, "~/src"); got != "" {
		t.Fatalf("MachinePath without home = %q", got)
	}
}

func TestParseStartTarget(t *testing.T) {
	for _, tc := range []struct {
		kind    protocol.TargetKind
		botID   string
		runtime protocol.Kind
		cwd     acp.AbsolutePath
		want    protocol.TargetKind
	}{
		{"", "", "claude", "/app", protocol.TargetDirect},
		{"", "bot_1", "pi", "/app", protocol.TargetBot},
		{protocol.TargetDirect, "", "fork", "/app", protocol.TargetDirect},
		{protocol.TargetBot, "", "codex", "/app", ""},
		{protocol.TargetDirect, "bot_1", "claude", "/app", ""},
		{"unknown", "", "pi", "/app", ""},
		{"", "", "", "/app", ""},
		{"", "", "pi", "relative", ""},
	} {
		req := acp.NewSessionRequest{Cwd: tc.cwd}
		if err := req.Meta.Set(startKey, protocol.SessionStart{SessionID: "s", TargetKind: tc.kind, BotID: tc.botID, Runtime: tc.runtime}); err != nil {
			t.Fatal(err)
		}
		got, err := ParseStart(req, "")
		if (err != nil) != (tc.want == "") || err == nil && got.TargetKind != tc.want {
			t.Errorf("case %+v: got %+v, %v", tc, got, err)
		}
	}
}
