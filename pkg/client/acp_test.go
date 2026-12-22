package client_test

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/client/clienttest"
	"github.com/austiecodes/solax/pkg/protocol"
)

func acpServerURL(t *testing.T, handler http.Handler) string {
	t.Helper()
	srv := httptest.NewTestServer(t, handler)
	previous := websocket.DefaultDialer
	dialer := *previous
	dialer.Proxy = nil
	dialer.NetDialContext = srv.Client().Transport.(*http.Transport).DialContext
	websocket.DefaultDialer = &dialer
	t.Cleanup(func() { websocket.DefaultDialer = previous })
	return srv.URL
}

func TestACPTransport(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stopped := make(chan acp.CancelSessionNotification, 1)
	conns := make(chan *clienttest.Connection, 1)
	agent := clienttest.Agent{
		Connected: func(c *clienttest.Connection) { conns <- c },
		Call: func(ctx context.Context, c *clienttest.Connection, method string, raw jsontext.Value) (any, error) {
			switch method {
			case acp.AgentMethodsInitialize:
				var req acp.InitializeRequest
				if err := json.Unmarshal(raw, &req); err != nil {
					return nil, err
				}
				caps := req.Capabilities
				if req.ProtocolVersion != 2 || req.Info.Version != "1.2.3" || caps == nil || caps.Session == nil || caps.Session.Commands == nil || caps.Elicitation == nil || caps.Elicitation.Form == nil {
					return nil, fmt.Errorf("invalid initialize request %s", raw)
				}
				if meta, ok, err := caps.Meta.Get[protocol.ACPDesktop](protocol.ACPDesktopKey); err != nil || !ok || meta.Version != protocol.ACPDesktopVersion {
					return nil, fmt.Errorf("invalid desktop capabilities %s", raw)
				}
				return acp.InitializeResponse{ProtocolVersion: 2}, nil
			case acp.AgentMethodsSessionNew:
				var req acp.NewSessionRequest
				if err := json.Unmarshal(raw, &req); err != nil {
					return nil, err
				}
				setup, ok, err := req.Meta.Get[protocol.ACPSetup](protocol.ACPSetupKey)
				if req.Cwd != "/" || err != nil || !ok || setup != (protocol.ACPSetup{Kind: "task", Bot: "coder", Project: "app"}) {
					return nil, fmt.Errorf("invalid task session request %s", raw)
				}
				return acp.NewSessionResponse{SessionID: "s"}, nil
			case acp.AgentMethodsSessionList:
				return acp.ListSessionsResponse{Sessions: []acp.SessionInfo{{SessionID: "s", Cwd: "/"}}}, nil
			case acp.AgentMethodsSessionResume:
				var req acp.ResumeSessionRequest
				if err := json.Unmarshal(raw, &req); err != nil || req.ReplayFrom == nil || req.ReplayFrom.Tag() != "start" {
					return nil, fmt.Errorf("invalid resume request %s", raw)
				}
				e := protocol.NewEvent("t", protocol.AgentMessage("a", "Hello"))
				e.SessionID, e.Seq = req.SessionID, 3
				if err := c.Notify(acp.ClientMethodsSessionUpdate, e); err != nil {
					return nil, err
				}
				return acp.ResumeSessionResponse{}, c.Notify(protocol.ACPPushMethod, protocol.Push{Event: "task", Payload: []byte(`{"id":"t"}`)})
			case acp.AgentMethodsSessionPrompt:
				var req acp.PromptRequest
				if err := json.Unmarshal(raw, &req); err != nil || req.IdempotencyKey == nil || *req.IdempotencyKey != "retry" || protocol.Text(req.Prompt) != "Hi" {
					return nil, errors.New("invalid prompt")
				}
				return acp.PromptResponse{MessageID: "m"}, nil
			case acp.AgentMethodsSessionSetTitle:
				var req acp.SetSessionTitleRequest
				if err := json.Unmarshal(raw, &req); err != nil {
					return nil, err
				}
				return acp.SetSessionTitleResponse{Title: req.Title}, nil
			case acp.AgentMethodsSessionStatus:
				return acp.SessionStatusResponse{State: acp.StateUpdateRunning{}}, nil
			case acp.AgentMethodsSessionClose:
				return acp.CloseSessionResponse{}, nil
			}
			return nil, errors.New("unexpected method")
		},
		Notify: func(method string, raw jsontext.Value) error {
			if method != acp.AgentMethodsSessionCancel {
				return fmt.Errorf("unexpected notification %s", method)
			}
			var req acp.CancelSessionNotification
			if err := json.Unmarshal(raw, &req); err != nil {
				return err
			}
			stopped <- req
			return nil
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/acp", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		agent.ServeHTTP(w, r)
	})
	url := acpServerURL(t, mux)
	if _, err := client.New(url, "bad").DialACP(ctx, client.ACPHandlers{}); err == nil {
		t.Fatal("connection accepted with a bad token")
	}
	events := make(chan protocol.Event, 1)
	pushes := make(chan protocol.Push, 1)
	forms := make(chan acp.SessionID, 1)
	cancelled := make(chan struct{})
	a, err := client.New(url+"/", "token").DialACP(ctx, client.ACPHandlers{
		Version: "1.2.3",
		Update:  func(e protocol.Event) { events <- e },
		Push:    func(p protocol.Push) { pushes <- p },
		Form: func(ctx context.Context, req acp.CreateElicitationRequestFormSession) (acp.CreateElicitationResponse, error) {
			forms <- req.SessionID
			<-ctx.Done()
			close(cancelled)
			return nil, ctx.Err()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	conn := <-conns
	s, err := a.CreateSession(ctx, protocol.ACPSetup{Kind: "task", Bot: "coder", Project: "app"})
	if err != nil || s.SessionID != "s" {
		t.Fatalf("new session %v, %v", s, err)
	}
	if list, err := a.List(ctx, acp.ListSessionsRequest{}); err != nil || len(list.Sessions) != 1 {
		t.Fatalf("list %v, %v", list, err)
	}
	if _, err := a.Resume(ctx, acp.ResumeSessionRequest{SessionID: "s", Cwd: "/", ReplayFrom: acp.ReplayFromStart{}}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || len(pushes) != 1 {
		t.Fatal("resume returned before the updates arrived")
	}
	if e := <-events; e.SessionID != "s" || e.Seq != 3 || e.TurnID != "t" || e.Update.Tag() != "agent_message" {
		t.Fatalf("event = %+v", e)
	}
	if p := <-pushes; p.Event != "task" || string(p.Payload) != `{"id":"t"}` {
		t.Fatalf("push = %+v", p)
	}
	key := acp.IdempotencyKey("retry")
	if result, err := a.Prompt(ctx, acp.PromptRequest{SessionID: "s", Prompt: []acp.ContentBlock{acp.ContentBlockText{Text: "Hi"}}, IdempotencyKey: &key}); err != nil || result.MessageID != "m" {
		t.Fatalf("prompt %v, %v", result, err)
	}
	if title, err := a.SetTitle(ctx, "s", "New title"); err != nil || title.Title != "New title" {
		t.Fatalf("set title %v, %v", title, err)
	}
	if status, err := a.Status(ctx, "s"); err != nil || status.State == nil || status.State.Tag() != "running" {
		t.Fatalf("status %v, %v", status, err)
	}
	if err := a.Cancel("s"); err != nil {
		t.Fatal(err)
	}
	if err := a.CloseSession(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	if len(stopped) != 1 || (<-stopped).SessionID != "s" {
		t.Fatal("missing cancel notification")
	}
	ask, drop := context.WithCancel(ctx)
	defer drop()
	go conn.Call(ask, acp.ClientMethodsElicitationCreate, acp.CreateElicitationRequestFormSession{SessionID: "w"}, nil)
	select {
	case id := <-forms:
		if id != "w" {
			t.Fatalf("form session = %s", id)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	drop()
	select {
	case <-cancelled:
	case <-ctx.Done():
		t.Fatal("form did not receive cancellation")
	}
}

func TestACPRejectsAnotherVersion(t *testing.T) {
	url := acpServerURL(t, clienttest.Agent{Call: func(context.Context, *clienttest.Connection, string, jsontext.Value) (any, error) {
		return acp.InitializeResponse{ProtocolVersion: 1}, nil
	}})
	if _, err := client.New(url, "").DialACP(t.Context(), client.ACPHandlers{}); err == nil {
		t.Fatal("accepted version 1")
	}
}
