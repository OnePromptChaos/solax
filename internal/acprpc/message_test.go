package acprpc

import (
	"encoding/json/v2"
	"errors"
	"testing"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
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
		req, err := Request(15, method, params)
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
		msg, bad := Decode(data)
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

func TestPromptAndUpdate(t *testing.T) {
	in := protocol.Input{PromptRequest: protocol.Prompt("hello", "in_7"), Mode: protocol.ModeSteer, Reminders: []string{"note"}}
	in.SessionID = "ses_1"
	msg, err := Request(1, acp.AgentMethodsSessionPrompt, in)
	if err != nil {
		t.Fatal(err)
	}
	if err := acp.Validate[acp.PromptRequest](msg.Params); err != nil {
		t.Fatal(err)
	}
	var got protocol.Input
	if err := json.Unmarshal(msg.Params, &got); err != nil || got.Ref() != "in_7" || got.Mode != in.Mode || len(got.Reminders) != 1 {
		t.Fatalf("prompt = %+v, %v", got, err)
	}
	e := protocol.NewEvent("turn_1", protocol.UserMessage("in_7", "hello"))
	e.SessionID, e.Seq, e.At = "ses_1", 123, time.Now().UTC()
	data, err := Notify(acp.ClientMethodsSessionUpdate, e)
	if err != nil {
		t.Fatal(err)
	}
	if err := acp.Validate[acp.AgentNotification](data); err != nil {
		t.Fatal(err)
	}
	m, bad := Decode(data)
	if bad != nil || m.ID != nil || m.Method != "session/update" {
		t.Fatalf("notification = %s, %v", data, bad)
	}
	if err := acp.Validate[acp.UpdateSessionNotification](m.Params); err != nil {
		t.Fatal(err)
	}
	var out protocol.Event
	if err := json.Unmarshal(m.Params, &out); err != nil || out.SessionID != e.SessionID || out.Seq != e.Seq || out.TurnID != e.TurnID || !out.At.Equal(e.At) {
		t.Fatalf("event = %+v, %v", out, err)
	}
}

func TestRPCErrorAndID(t *testing.T) {
	for _, raw := range []string{`"abc"`, "0", "-42"} {
		req, err := Decode([]byte(`{"jsonrpc":"2.0","id":` + raw + `,"method":"session/status","params":{"sessionId":"s"}}`))
		if err != nil {
			t.Fatal(err)
		}
		data, encodeErr := Reply(req.ID, nil, &Error{Code: acp.ErrorCodeResourceNotFound, Message: "missing"})
		if encodeErr != nil {
			t.Fatal(encodeErr)
		}
		res, bad := Decode(data)
		if bad != nil || string(res.ID) != raw {
			t.Fatalf("reply = %s, %v", data, bad)
		}
		failure, ok := errors.AsType[*Error](res.ReadResult(req.ID, &acp.SessionStatusResponse{}))
		if !ok || failure.Code != acp.ErrorCodeResourceNotFound {
			t.Fatalf("error = %v", failure)
		}
	}
	for _, raw := range []string{`{}`, `{"id":"1","method":"session/new"}`, `{"jsonrpc":"2.0","id":null,"method":"session/new"}`, `{"jsonrpc":"2.0","id":1.5,"method":"session/new"}`, `{"jsonrpc":"2.0","id":1,"result":{},"error":{"message":"bad","code":-1}}`, `{"jsonrpc":"2.0","id":1,"method":"session/new","result":{}}`} {
		if _, err := Decode([]byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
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
