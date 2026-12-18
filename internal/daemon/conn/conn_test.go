package conn

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/austiecodes/solax/internal/daemon/supervisor"
	"github.com/austiecodes/solax/pkg/protocol"
)

func short(t *testing.T) {
	t.Helper()
	hb, rt := heartbeatEvery, readTimeout
	heartbeatEvery, readTimeout = 50*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { heartbeatEvery, readTimeout = hb, rt })
}

func server(t *testing.T, live bool, closed chan<- int) string {
	t.Helper()
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		if !live {
			_, _, _ = ws.ReadMessage()
			return
		}
		if err := ws.WriteMessage(websocket.TextMessage, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":2,"info":{"name":"test","version":"1"}}}`)); err != nil {
			return
		}
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				code := -1
				if ce, ok := err.(*websocket.CloseError); ok {
					code = ce.Code
				}
				closed <- code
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
	closed := make(chan int, 1)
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
		if code != websocket.CloseGoingAway {
			t.Fatalf("close code = %d, want %d", code, websocket.CloseGoingAway)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server saw no close")
	}
	<-errc
}
