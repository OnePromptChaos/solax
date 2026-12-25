package cli

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client/clienttest"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestChatReconnect(t *testing.T) {
	const root = "task/tsk_test"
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
				var req acp.NewSessionRequest
				if err := json.Unmarshal(raw, &req); err != nil {
					return nil, err
				}
				setup, ok, err := req.Meta.Get[protocol.ACPSetup](protocol.ACPSetupKey)
				if err != nil || !ok || setup != (protocol.ACPSetup{Kind: "task", Bot: "coder", Project: "app"}) {
					return nil, fmt.Errorf("invalid session setup %s", raw)
				}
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
	useTestServer(t, agent, "test")
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	out := startStream(t, ctx, "", "chat", "--bot", "coder", "--project", "app", "test")
	for _, want := range []string{"[coder] first", "[coder] second"} {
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

func TestChatRequiresProjectOrSession(t *testing.T) {
	if _, err := run(t, "chat", "--project", "app", "--bot", "coder", "--runtime", "pi"); err == nil || !strings.Contains(err.Error(), "--runtime") || !strings.Contains(err.Error(), "--bot") {
		t.Errorf("conflicting targets: %v", err)
	}
	for _, args := range [][]string{
		{"chat"}, {"chat", "--bot", "coder"}, {"chat", "--runtime", "pi"}, {"chat", "--project", " "},
		{"chat", "--session", ""}, {"chat", "--session", "T-1", "--project", "app"},
		{"chat", "--session", "T-1", "--bot", "coder"}, {"chat", "--session", "T-1", "--runtime", "pi"},
		{"chat", "--session", "T-1", "--model", "opus"}, {"chat", "--session", "T-1", "--effort", "high"},
	} {
		if _, err := run(t, args...); err == nil || !strings.Contains(err.Error(), "--session") {
			t.Errorf("%v: %v", args, err)
		}
	}
	for _, args := range [][]string{
		{"chat", "--new"}, {"chat", "--chat", "old"},
		{"bot", "add", "router", "--runtime", "pi", "--super"}, {"bot", "edit", "coder", "--super"},
	} {
		if _, err := run(t, args...); err == nil || !strings.Contains(err.Error(), "unknown flag") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestChatRuntime(t *testing.T) {
	for _, tc := range []struct {
		name, project, runtime, model, effort string
		want                                  protocol.Kind
	}{
		{"project name", "app", "", "", "", "codex"},
		{"project ID", "prj_1", "", "", "", "codex"},
		{"explicit fork", "app", "mycc", "opus", "high", "mycc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			args := []string{"chat", "--project", tc.project}
			if tc.runtime != "" {
				args = append(args, "--runtime", tc.runtime)
			} else {
				mux.HandleFunc("GET /v1/projects", func(w http.ResponseWriter, _ *http.Request) {
					fmt.Fprint(w, `[{"id":"prj_1","name":"app","machine_id":"remote"}]`)
				})
				mux.HandleFunc("GET /v1/machines", func(w http.ResponseWriter, _ *http.Request) {
					fmt.Fprint(w, `[
						{"id":"local","runtimes":[{"kind":"pi","ok":true}]},
						{"id":"remote","runtimes":[{"kind":"claude","ok":false},{"kind":"codex","ok":true},{"kind":"agy","ok":true}]}
					]`)
				})
			}
			if tc.model != "" {
				args = append(args, "--model", tc.model)
			}
			if tc.effort != "" {
				args = append(args, "--effort", tc.effort)
			}
			args = append(args, "test")
			mux.Handle("GET /v1/acp", clienttest.Agent{
				Call: func(ctx context.Context, conn *clienttest.Connection, method string, raw jsontext.Value) (any, error) {
					switch method {
					case acp.AgentMethodsInitialize:
						return acp.InitializeResponse{ProtocolVersion: 2}, nil
					case acp.AgentMethodsSessionNew:
						var req acp.NewSessionRequest
						if err := json.Unmarshal(raw, &req); err != nil {
							return nil, err
						}
						setup, ok, err := req.Meta.Get[protocol.ACPSetup](protocol.ACPSetupKey)
						want := protocol.ACPSetup{Kind: "task", Project: tc.project, Runtime: tc.want, Model: tc.model, Effort: tc.effort}
						if err != nil || !ok || setup != want {
							return nil, fmt.Errorf("setup = %+v, want %+v", setup, want)
						}
						return acp.NewSessionResponse{SessionID: "task/tsk_test"}, nil
					case acp.AgentMethodsSessionPrompt:
						e := protocol.NewEvent("", protocol.AgentMessage("msg", "ready"))
						e.SessionID, e.Seq = "task/tsk_test", 1
						return acp.PromptResponse{MessageID: "m"}, conn.Notify(acp.ClientMethodsSessionUpdate, e)
					}
					return nil, fmt.Errorf("unexpected call %s", method)
				},
			})
			useTestServer(t, mux, "test")
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			out := startStream(t, ctx, "", args...)
			select {
			case line := <-out:
				if want := "[" + string(tc.want) + "] ready\n"; line != want {
					t.Fatalf("reply = %q, want %q", line, want)
				}
			case <-ctx.Done():
				t.Fatal("missing runtime reply")
			}
		})
	}
}

func TestChatRuntimeErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/projects", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[{"id":"prj_1","name":"app","machine_id":"mac"},{"name":"other","machine_id":"missing"},{"name":"prj_1","machine_id":"mac"}]`)
	})
	mux.HandleFunc("GET /v1/machines", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[{"id":"mac","runtimes":[{"kind":"pi","ok":false}]}]`)
	})
	useTestServer(t, mux, "test")
	for project, wants := range map[string][]string{
		"prj_1":   {"unique name or id"},
		"missing": {"project", "missing"},
		"other":   {"machine", "other"},
		"app":     {"install a coding cli", "--runtime", "--bot"},
	} {
		_, err := run(t, "chat", "--project", project)
		for _, want := range wants {
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), want) {
				t.Errorf("project %q: want %q in error, got %v", project, want, err)
			}
		}
	}
}
