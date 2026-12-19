package cli

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/server"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func cliServer(t *testing.T) *client.Client {
	t.Helper()
	ctx := t.Context()
	gin.SetMode(gin.TestMode)
	if err := model.Open(ctx, filepath.Join(t.TempDir(), "solax.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { model.Close() })
	app := server.New([]byte("test-secret"), slog.New(slog.DiscardHandler))
	t.Cleanup(app.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.URL.Path != "/v1/machines" && r.URL.Path != "/v1/agents" {
			t.Errorf("unexpected HTTP mutation %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		app.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	owner, err := service.InitOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := auth.CreateClient(ctx, owner.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvToken, token)
	t.Setenv(EnvServer, srv.URL)
	c := client.New(srv.URL, token)
	if _, err := c.RegisterMachine(ctx, protocol.MachineEnrollment{Name: "mac", TokenHash: auth.Hash("test")}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"coder", "router"} {
		_, err := c.CreateAgent(ctx, protocol.CreateAgentRequest{
			Machine: "mac", Name: name, Runtime: protocol.KindClaude, Super: name == "router",
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func runJSON[T any](t *testing.T, args ...string) T {
	t.Helper()
	out, err := run(t, append(args, "--json")...)
	if err != nil {
		t.Fatalf("%s: %v", args[0], err)
	}
	var result T
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("output %q: %v", out, err)
	}
	return result
}

func TestTaskAgentOnTwoMachines(t *testing.T) {
	c := cliServer(t)
	if _, err := c.RegisterMachine(t.Context(), protocol.MachineEnrollment{Name: "linux", TokenHash: auth.Hash("linux")}); err != nil {
		t.Fatal(err)
	}
	const name = "Go 助手 🦀"
	add := func(machine string) protocol.Agent {
		return runJSON[protocol.Agent](t, "agent", "add", name, "--machine", machine, "--runtime", "codex")
	}
	mac, linux := add("mac"), add("linux")
	list, err := run(t, "agent", "list")
	if err != nil || !strings.Contains(list, mac.ID) || !strings.Contains(list, linux.ID) {
		t.Fatalf("agent list = %q, %v", list, err)
	}
	if _, err := run(t, "task", "send", name, "review"); err == nil || !strings.Contains(err.Error(), mac.ID) || !strings.Contains(err.Error(), linux.ID) {
		t.Fatalf("ambiguous agent error = %v", err)
	}
	task := runJSON[protocol.Task](t, "task", "send", linux.ID, "review")
	if task.AgentID != linux.ID || task.Agent != name {
		t.Fatalf("wrong agent: %+v", task)
	}
}

func TestTaskCommands(t *testing.T) {
	cliServer(t)
	task := runJSON[protocol.Task](t, "task", "send", "coder", "first")
	if task.ID == "" || task.Number != 1 || task.State != protocol.TaskQueued {
		t.Fatalf("task = %+v", task)
	}
	if reply := runJSON[protocol.Task](t, "task", "reply", "T-1", "second", "--steer"); reply.ID != task.ID {
		t.Fatalf("reply = %+v", reply)
	}
	out, err := run(t, "task", "events", "1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		t.Fatalf("events = %s", out)
	}
	for i, text := range []string{"first", "second"} {
		var e protocol.Event
		if err := jsonv2.Unmarshal([]byte(lines[i]), &e); err != nil {
			t.Fatal(err)
		}
		u, ok := e.Update.(acp.SessionUpdateUserMessage)
		if !ok || protocol.Text(u.Content.Or(nil)) != text || string(e.SessionID) != protocol.PublicSessionID("task", task.ID) || e.Seq != uint64(i+1) {
			t.Fatalf("event = %s", lines[i])
		}
	}
	if cancelled := runJSON[protocol.Task](t, "task", "cancel", task.ID); cancelled.State != protocol.TaskCancelled {
		t.Fatalf("cancelled = %+v", cancelled)
	}
}

func TestDefaultChatAndSuperTask(t *testing.T) {
	c := cliServer(t)
	ctx := t.Context()
	wire, err := c.DialACP(ctx, client.ACPHandlers{Name: "solax-cli"})
	if err != nil {
		t.Fatal(err)
	}
	defer wire.Close()
	chat, err := wire.DefaultChat(ctx)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := model.Read.GetDefaultOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Add(time.Second)
	for i := range 201 {
		err := model.Write.CreateChat(ctx, model.CreateChatParams{
			ID: fmt.Sprintf("cht_%d", i), OwnerID: owner, CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	var view chatView
	if id, err := view.open(ctx, wire, false); err != nil || string(id) != protocol.PublicSessionID("chat", chat.ID) {
		t.Fatalf("default chat %s, %v", id, err)
	}
	super, err := model.Read.OwnerSuperAgent(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.IssueToken(ctx, model.TokenRequest{AgentID: super.ID, OwnerID: owner, SessionID: chat.SessionID, Super: true})
	if err != nil {
		t.Fatal(err)
	}
	child := runJSON[protocol.Task](t, "task", "send", "coder", "worker input", "--token", token)
	if child.ChatID != chat.ID || child.RequestedBy != "super" {
		t.Fatalf("child = %+v", child)
	}
	out, err := run(t, "task", "reply", child.Code(), "parent input")
	if err != nil || !strings.Contains(out, "Super Agent") {
		t.Fatalf("follow-up = %q, %v", out, err)
	}
	if _, err := run(t, "task", "reply", child.Code(), "worker follow-up", "--token", token); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{c.Token, token} {
		out, err := run(t, "task", "events", child.Code(), "--token", tok)
		if err != nil || !strings.Contains(out, "worker input") || !strings.Contains(out, "worker follow-up") || strings.Contains(out, "parent input") {
			t.Fatalf("child events = %q, %v", out, err)
		}
	}
}

type streamOutput chan string

func (out streamOutput) Write(b []byte) (int, error) {
	out <- string(b)
	return len(b), nil
}

func startStream(t *testing.T, ctx context.Context, input string, args ...string) streamOutput {
	t.Helper()
	ctx, stop := context.WithCancel(ctx)
	out := make(streamOutput, 128)
	root := NewRoot()
	root.SetArgs(args)
	root.SetIn(strings.NewReader(input))
	root.SetOut(out)
	root.SetErr(io.Discard)
	done := make(chan error, 1)
	go func() { done <- root.ExecuteContext(ctx) }()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Errorf("%s: %v", args[0], err)
		}
	})
	return out
}

func TestWatchOldAndNewRoots(t *testing.T) {
	cliServer(t)
	task := runJSON[protocol.Task](t, "task", "send", "coder", "before watch")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	owner, err := model.Read.GetDefaultOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	watch := startStream(t, ctx, "", "watch", "--json")
	for ready := false; !ready; {
		service.Publish(ctx, owner, service.PushProjects, nil)
		select {
		case s := <-watch:
			ready = strings.Contains(s, service.PushProjects)
		case <-time.After(10 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal("watch did not connect")
		}
	}
	if _, err := run(t, "task", "reply", task.Code(), "after watch"); err != nil {
		t.Fatal(err)
	}
	chat := startStream(t, ctx, "\nsecond\n", "chat", "--json", "first")
	var prompts []string
	for len(prompts) < 3 {
		select {
		case line := <-watch:
			var push protocol.Push
			if err := json.Unmarshal([]byte(line), &push); err != nil {
				t.Fatal(err)
			}
			if push.Event != "" {
				continue
			}
			var e protocol.Event
			if err := jsonv2.Unmarshal([]byte(line), &e); err != nil {
				t.Fatal(err)
			}
			if u, ok := e.Update.(acp.SessionUpdateUserMessage); ok {
				prompts = append(prompts, protocol.Text(u.Content.Or(nil)))
			}
		case <-ctx.Done():
			t.Fatalf("watch only received %q", prompts)
		}
	}
	if strings.Join(prompts, ",") != "after watch,first,second" {
		t.Fatalf("prompts = %q", prompts)
	}
	main, err := model.Read.DefaultChat(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	super, err := model.Read.OwnerSuperAgent(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	reply := protocol.NewEvent("", protocol.AgentMessage("msg_reply", "received"))
	reply.SessionID, reply.At, reply.Seq = acp.SessionID(main.SessionID), time.Now().UTC(), 1
	if err := service.SessionEvent(ctx, super.MachineID, reply); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"user_message", "user_message", "agent_message"} {
		select {
		case line := <-chat:
			var e protocol.Event
			if err := jsonv2.Unmarshal([]byte(line), &e); err != nil {
				t.Fatal(err)
			}
			if e.Update.Tag() != want || string(e.SessionID) != protocol.PublicSessionID("chat", main.ID) {
				t.Fatalf("chat update = %s, want %s", line, want)
			}
			if m, ok := e.Update.(acp.SessionUpdateAgentMessage); ok && protocol.Text(m.Content.Or(nil)) != "received" {
				t.Fatalf("chat reply = %s", line)
			}
		case <-ctx.Done():
			t.Fatalf("chat did not receive %s", want)
		}
	}
}
