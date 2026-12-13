package cli

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client/clienttest"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestChatReconnect(t *testing.T) {
	const root = "chat/cht_test"
	send := func(conn *clienttest.Connection, seq uint64, text string) error {
		e := protocol.NewEvent("", protocol.AgentMessage(text, text))
		e.SessionID, e.Seq = root, seq
		return conn.Notify(acp.ClientMethodsSessionUpdate, e)
	}
	keys := make(chan acp.IdempotencyKey, 4)
	var opened, prompts atomic.Int32
	agent := clienttest.Agent{
		Call: func(ctx context.Context, conn *clienttest.Connection, method string, raw jsontext.Value) (any, error) {
			switch method {
			case acp.AgentMethodsInitialize:
				return acp.InitializeResponse{ProtocolVersion: 2}, nil
			case acp.AgentMethodsSessionNew:
				opened.Add(1)
				return acp.NewSessionResponse{SessionID: root}, nil
			case acp.AgentMethodsSessionResume:
				var req acp.ResumeSessionRequest
				if err := json.Unmarshal(raw, &req); err != nil || req.SessionID != root || req.ReplayFrom == nil {
					return nil, fmt.Errorf("invalid resume %s", raw)
				}
				if err := send(conn, 4, "first"); err != nil {
					return nil, err
				}
				if err := send(conn, 5, "second"); err != nil {
					return nil, err
				}
				done := protocol.NewEvent("", acp.SessionUpdateReplayComplete{})
				done.SessionID = root
				return acp.ResumeSessionResponse{}, conn.Notify(acp.ClientMethodsSessionUpdate, done)
			case acp.AgentMethodsSessionPrompt:
				var req acp.PromptRequest
				if err := json.Unmarshal(raw, &req); err != nil || req.SessionID != root || req.IdempotencyKey == nil || protocol.Text(req.Prompt) != "test" {
					return nil, fmt.Errorf("invalid prompt %s", raw)
				}
				keys <- *req.IdempotencyKey
				if prompts.Add(1) == 1 {
					if err := send(conn, 4, "first"); err != nil {
						return nil, err
					}
					return nil, conn.Close()
				}
				return acp.PromptResponse{MessageID: "m"}, nil
			}
			return nil, errors.New("unexpected method")
		},
	}
	srv := httptest.NewServer(agent)
	t.Cleanup(srv.Close)
	t.Setenv(EnvServer, srv.URL)
	t.Setenv(EnvToken, "test")
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	out := startStream(t, ctx, "", "chat", "--new", "test")
	for _, want := range []string{"[super] first", "[super] second"} {
		select {
		case line := <-out:
			if strings.TrimSpace(line) != want {
				t.Fatalf("reply %q, want %q", line, want)
			}
		case <-ctx.Done():
			t.Fatalf("missing reply %q", want)
		}
	}
	first := <-keys
	select {
	case second := <-keys:
		if first == "" || second != first || opened.Load() != 1 {
			t.Fatalf("keys = %q, %q, chats = %d", first, second, opened.Load())
		}
	case <-ctx.Done():
		t.Fatal("missing prompt retry")
	}
}
