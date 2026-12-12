package hub

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

func TestConcurrentCalls(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	h := New(nil)
	ready := make(chan *conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		c := &conn{ws: ws, done: make(chan struct{}), pending: make(map[string]chan acprpc.Message)}
		defer close(c.done)
		ready <- c
		_ = h.readLoop(r.Context(), c)
	}))
	defer server.Close()
	ws, _, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(4 * time.Second))
	c := <-ready
	results := make(chan error, 2)
	call := func(ctx context.Context, id acp.SessionID) {
		var got acp.PromptResponse
		req := acp.PromptRequest{SessionID: id, Prompt: []acp.ContentBlock{acp.ContentBlockText{Text: "hello"}}}
		err := c.call(ctx, acp.AgentMethodsSessionPrompt, req, &got)
		if err == nil && string(got.MessageID) != string(id) {
			err = fmt.Errorf("call %s got %s", id, got.MessageID)
		}
		results <- err
	}
	read := func() acprpc.Message {
		t.Helper()
		_, buf, err := ws.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		msg, bad := acprpc.Decode(buf)
		if bad != nil {
			t.Fatal(bad)
		}
		return msg
	}
	reply := func(req acprpc.Message) {
		t.Helper()
		var p acp.PromptRequest
		if err := json.Unmarshal(req.Params, &p); err != nil {
			t.Fatal(err)
		}
		buf, err := acprpc.Reply(req.ID, acp.PromptResponse{MessageID: acp.MessageID(p.SessionID)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := ws.WriteMessage(websocket.TextMessage, buf); err != nil {
			t.Fatal(err)
		}
	}
	go call(ctx, "a")
	go call(ctx, "b")
	first, second := read(), read()
	if string(first.ID) == string(second.ID) {
		t.Fatal("concurrent requests reused an ID")
	}
	reply(second)
	reply(first)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	short, stop := context.WithCancel(ctx)
	go call(short, "c")
	stale := read()
	stop()
	if err := <-results; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled call: %v", err)
	}
	go call(ctx, "d")
	last := read()
	reply(stale)
	reply(last)
	if err := <-results; err != nil {
		t.Fatal(err)
	}
	go call(ctx, "e")
	read()
	ws.Close()
	if err := <-results; !errors.Is(err, errs.ErrUnavailable) {
		t.Fatalf("disconnect: %v", err)
	}
	c.pmu.Lock()
	defer c.pmu.Unlock()
	if len(c.pending) != 0 {
		t.Fatalf("%d requests left", len(c.pending))
	}
}
