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

	"github.com/coder/websocket"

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
		ws, err := websocket.Accept(w, r, acceptOptions)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		c := newConn("mch_test", ws)
		c.deadline.Store(int64(readTimeout))
		c.ready = true
		defer close(c.done)
		ready <- c
		_ = c.peer.Serve(r.Context(), rejectClientRequest, func(m acprpc.Message) error {
			return h.onNotify(r.Context(), c, m)
		})
	}))
	defer server.Close()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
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
		readCtx, stop := context.WithTimeout(ctx, 4*time.Second)
		defer stop()
		_, buf, err := ws.Read(readCtx)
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
		if err := ws.Write(ctx, websocket.MessageText, buf); err != nil {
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
	cancelNote := read()
	if cancelNote.Method != acp.ProtocolMethodsCancelRequest || cancelNote.ID != nil {
		t.Fatalf("expected $/cancel_request notification, got %+v", cancelNote)
	}
	cancelled, err := acp.Decode[acp.CancelRequestNotification](cancelNote.Params)
	if err != nil || string(cancelled.RequestID.RawJSON()) != string(stale.ID) {
		t.Fatalf("cancel params = %+v, %v, want %s", cancelled, err, stale.ID)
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
	_ = ws.CloseNow()
	if err := <-results; !errors.Is(err, errs.ErrUnavailable) {
		t.Fatalf("disconnect: %v", err)
	}
}
