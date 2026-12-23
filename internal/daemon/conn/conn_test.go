package conn

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/austiecodes/solax/internal/daemon/supervisor"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func short(t *testing.T) {
	t.Helper()
	hb, rt := heartbeatEvery, readTimeout
	heartbeatEvery, readTimeout = 50*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { heartbeatEvery, readTimeout = hb, rt })
}

func server(t *testing.T, live bool, closed chan<- websocket.StatusCode) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		if !live {
			_, _, _ = ws.Read(r.Context())
			return
		}
		if err := ws.Write(r.Context(), websocket.MessageText, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":2,"info":{"name":"test","version":"1"}}}`)); err != nil {
			return
		}
		for {
			if _, _, err := ws.Read(r.Context()); err != nil {
				closed <- websocket.CloseStatus(err)
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func newConn(url string) *Conn {
	hello := func(context.Context) protocol.MachineInfo { return protocol.MachineInfo{} }
	return New(url, "tok", hello, nil)
}

func TestDeadLinkEnds(t *testing.T) {
	short(t)
	c := newConn(server(t, false, nil))
	errc := make(chan error, 1)
	go func() { errc <- c.session(t.Context(), supervisor.New(t.Context(), supervisor.Config{})) }()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("session ended without an error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("session on a dead link did not end")
	}
}

func TestLiveLinkStays(t *testing.T) {
	short(t)
	closed := make(chan websocket.StatusCode, 1)
	c := newConn(server(t, true, closed))
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- c.session(ctx, supervisor.New(ctx, supervisor.Config{})) }()
	select {
	case err := <-errc:
		t.Fatalf("live session ended: %v", err)
	case <-time.After(3 * readTimeout):
	}
	if !c.Connected() {
		t.Fatal("not connected")
	}
	cancel()
	select {
	case code := <-closed:
		if code != websocket.StatusGoingAway {
			t.Fatalf("close code = %d, want %d", code, websocket.StatusGoingAway)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server saw no close")
	}
	<-errc
}

func TestMergeLiveEvent(t *testing.T) {
	a := protocol.NewEvent("turn_1", protocol.MessageChunk("msg_1", "hel"))
	a.SessionID, a.Seq = "ses_1", 1
	b := protocol.NewEvent("turn_1", protocol.MessageChunk("msg_1", "lo"))
	b.SessionID, b.Seq = "ses_1", 2
	merged, ok := mergeLiveEvent(&a, b)
	if !ok || merged.Seq != 2 {
		t.Fatalf("merge = %+v, %v", merged, ok)
	}
	if got := protocol.Text([]acp.ContentBlock{merged.Update.(acp.SessionUpdateAgentMessageChunk).Content}); got != "hello" {
		t.Fatalf("merged text = %q, want hello", got)
	}
	other := protocol.NewEvent("turn_1", protocol.MessageChunk("msg_2", "!"))
	other.SessionID, other.Seq = "ses_1", 3
	if _, ok := mergeLiveEvent(&merged, other); ok {
		t.Fatal("merged chunks from different messages")
	}
}
