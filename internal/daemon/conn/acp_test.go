package conn_test

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/agenttest"
	"github.com/austiecodes/solax/internal/daemon/conn"
	"github.com/austiecodes/solax/internal/daemon/supervisor"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func daemonLink(t *testing.T) (*websocket.Conn, *agenttest.FakeRuntime) {
	t.Helper()
	accepted := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err == nil {
			accepted <- ws
		}
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	cn := conn.New(srv.URL, "test", func(context.Context) protocol.MachineInfo {
		return protocol.MachineInfo{MachineID: "mch_test", Home: "/home/test", DataDir: "/home/test/.solax", DaemonVersion: "1"}
	}, nil)
	fake := &agenttest.FakeRuntime{KindV: protocol.KindPi}
	sup := supervisor.New(ctx, supervisor.Config{Runtimes: []agent.Runtime{fake}, Send: cn.Send})
	done := make(chan error, 1)
	go func() { done <- cn.Run(ctx, sup.Handle) }()
	t.Cleanup(func() { cancel(); <-done; _ = sup.Shutdown(context.Background()) })
	select {
	case ws := <-accepted:
		t.Cleanup(func() { _ = ws.CloseNow() })
		return ws, fake
	case <-ctx.Done():
		t.Fatal(ctx.Err())
		return nil, nil
	}
}

func sendRPC(t *testing.T, ws *websocket.Conn, raw string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := ws.Write(ctx, websocket.MessageText, []byte(raw)); err != nil {
		t.Fatal(err)
	}
}

func readRPC(t *testing.T, ws *websocket.Conn) acprpc.Message {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, data, err := ws.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	msg, bad := acprpc.Decode(data)
	if bad != nil {
		t.Fatalf("bad message %s: %v", data, bad)
	}
	if msg.Method == "" {
		if err := acp.Validate[acp.AgentResponse](data); err != nil {
			t.Fatalf("invalid response %s: %v", data, err)
		}
	} else if msg.Method != "session/update" || msg.ID != nil {
		t.Fatalf("unexpected notification %s", data)
	}
	return msg
}

func TestInitializeVersionMismatch(t *testing.T) {
	ws, _ := daemonLink(t)
	sendRPC(t, ws, `{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":1,"info":{"name":"test","version":"1"}}}`)
	got := readRPC(t, ws)
	if got.Err == nil || got.Err.Code != -32022 || string(got.ID) != `"init"` {
		t.Fatalf("version response = %+v", got)
	}
	d, err := got.Err.Data.As[acp.UnsupportedProtocolVersionErrorData]()
	if err != nil || d.Requested != 1 || len(d.Supported) != 1 || d.Supported[0] != 2 {
		t.Fatalf("version data = %+v, %v", d, err)
	}
}

func TestACPSession(t *testing.T) {
	ws, fake := daemonLink(t)
	sendRPC(t, ws, `{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":2,"info":{"name":"test","version":"1"}}}`)
	init := readRPC(t, ws)
	resp, err := acp.Decode[acp.InitializeResponse](init.Result)
	if err != nil || resp.ProtocolVersion != 2 || resp.Capabilities == nil || resp.Capabilities.Session == nil || resp.Capabilities.Session.Status == nil {
		t.Fatalf("initialize = %+v, %v", resp, err)
	}
	sendRPC(t, ws, `{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":"/src","_meta":{"solax.dev/session":{"requestedId":"ses_chat","target_kind":"bot","bot":"coder","bot_id":"bot_1","slot_key":"bot:bot_1","runtime":"pi","role":"worker","workspace":{"kind":"local"},"last_seq":45}}}}`)
	var seq uint64 = 45
	var echoes int
	var ended bool
	next := func() acprpc.Message {
		t.Helper()
		m := readRPC(t, ws)
		if m.Method != "" {
			var ev protocol.Event
			if err := json.Unmarshal(m.Params, &ev); err != nil || ev.SessionID != "ses_chat" || ev.Seq != seq+1 {
				t.Fatalf("event %s, %v, after %d", m.Params, err, seq)
			}
			seq = ev.Seq
			if u, ok := ev.Update.(acp.SessionUpdateUserMessage); ok {
				if u.MessageID != "in_one" {
					t.Fatalf("message ID = %q", u.MessageID)
				}
				echoes++
			}
			if _, ok := protocol.StateOf(ev.Update).(acp.StateUpdateIdle); ok {
				ended = true
			}
		}
		return m
	}
	response := func(id string) acprpc.Message {
		t.Helper()
		for {
			m := next()
			if m.Method != "" {
				continue
			}
			if string(m.ID) != id {
				t.Fatalf("reply ID = %s, want %s", m.ID, id)
			}
			return m
		}
	}
	if got, err := acp.Decode[acp.NewSessionResponse](response("1").Result); err != nil || got.SessionID != "ses_chat" {
		t.Fatalf("new = %+v, %v", got, err)
	}
	const prompt = `{"jsonrpc":"2.0","id":2,"method":"session/prompt","params":{"sessionId":"ses_chat","idempotencyKey":"in_one","prompt":[{"type":"text","text":"hello"}]}}`
	for range 2 {
		sendRPC(t, ws, prompt)
		if got, err := acp.Decode[acp.PromptResponse](response("2").Result); err != nil || got.MessageID != "in_one" {
			t.Fatalf("prompt = %+v, %v", got, err)
		}
	}
	for !ended {
		next()
	}
	if echoes != 1 || len(fake.Sent()) != 1 {
		t.Fatalf("echoes = %d, sent = %v", echoes, fake.Sent())
	}
	sendRPC(t, ws, `{"jsonrpc":"2.0","id":11,"method":"session/resume","params":{"sessionId":"ses_chat","cwd":"/src","replayFrom":{"type":"start"}}}`)
	for _, tag := range []string{"replay_complete", "state_update"} {
		msg := readRPC(t, ws)
		update, err := acp.Decode[acp.UpdateSessionNotification](msg.Params)
		if err != nil || msg.Method != "session/update" || update.SessionID != "ses_chat" || update.Update.Tag() != tag {
			t.Fatalf("resume %s: %s, %v", tag, msg.Params, err)
		}
		if _, ok := update.Meta["solax.dev/event"]; ok {
			t.Fatal("replay marker or state snapshot has a history sequence")
		}
	}
	if result, err := acp.Decode[acp.ResumeSessionResponse](response("11").Result); err != nil || len(fake.Starts()) != 1 {
		t.Fatalf("resume = %+v, %v, starts = %d", result, err, len(fake.Starts()))
	}
	sendRPC(t, ws, `{"jsonrpc":"2.0","id":12,"method":"session/status","params":{"sessionId":"ses_chat"}}`)
	snapshot, err := acp.Decode[acp.SessionStatusResponse](response("12").Result)
	if _, ok := snapshot.State.(acp.StateUpdateIdle); err != nil || snapshot.Status != acp.SessionStatusOpen || !ok {
		t.Fatalf("status = %+v, %v", snapshot, err)
	}
	sendRPC(t, ws, `{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"ses_chat"}}`)
	for deadline := time.Now().Add(3 * time.Second); fake.Interrupts() == 0; {
		if time.Now().After(deadline) {
			t.Fatal("missing session/cancel")
		}
		time.Sleep(time.Millisecond)
	}
	sendRPC(t, ws, `{"jsonrpc":"2.0","id":3,"method":"session/close","params":{"sessionId":"ses_chat"}}`)
	if m := response("3"); m.Err != nil {
		t.Fatal(m.Err)
	}
	sendRPC(t, ws, `{"jsonrpc":"2.0","id":4,"method":"session/prompt","params":{"sessionId":"missing","prompt":[{"type":"text","text":"hello"}]}}`)
	if m := response("4"); m.Err == nil || m.Err.Code != acp.ErrorCodeResourceNotFound {
		t.Fatalf("missing = %+v", m)
	}
	sendRPC(t, ws, `{"jsonrpc":"2.0","id":5,"method":"unknown","params":{}}`)
	if m := response("5"); m.Err == nil || m.Err.Code != acp.ErrorCodeMethodNotFound {
		t.Fatalf("unknown method = %+v", m)
	}
}
