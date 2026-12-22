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
	"github.com/gorilla/websocket"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/localconfig"
	"github.com/austiecodes/solax/internal/server"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func useTestServer(t *testing.T, handler http.Handler, token string) *client.Client {
	t.Helper()
	srv := httptest.NewTestServer(t, handler)
	transport := srv.Client().Transport.(*http.Transport)
	prevHTTP, prevWS := http.DefaultTransport, websocket.DefaultDialer
	dialer := *prevWS
	dialer.Proxy = nil
	dialer.NetDialContext = transport.DialContext
	http.DefaultTransport, websocket.DefaultDialer = transport, &dialer
	t.Cleanup(func() {
		http.DefaultTransport, websocket.DefaultDialer = prevHTTP, prevWS
	})
	t.Setenv(EnvServer, srv.URL)
	t.Setenv(EnvToken, token)
	return client.New(srv.URL, token)
}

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
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		botChange := (r.Method == http.MethodPatch || r.Method == http.MethodDelete) && strings.HasPrefix(r.URL.Path, "/v1/bots/")
		if r.Method != http.MethodGet && r.URL.Path != "/v1/machines" && r.URL.Path != "/v1/bots" && !botChange {
			t.Errorf("unexpected HTTP mutation %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		app.Handler.ServeHTTP(w, r)
	})
	owner, err := service.InitOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := auth.CreateClient(ctx, owner.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	c := useTestServer(t, handler, token)
	if _, err := c.RegisterMachine(ctx, protocol.MachineEnrollment{Name: "mac", TokenHash: auth.Hash("test")}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"coder", "planner"} {
		_, err := c.CreateBot(ctx, protocol.CreateBotRequest{
			Machine: "mac", Name: name, Runtime: protocol.KindClaude,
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

func TestTaskBotOnTwoMachines(t *testing.T) {
	c := cliServer(t)
	if _, err := c.RegisterMachine(t.Context(), protocol.MachineEnrollment{Name: "linux", TokenHash: auth.Hash("linux")}); err != nil {
		t.Fatal(err)
	}
	const name = "Go 助手 🦀"
	add := func(machine string) protocol.Bot {
		return runJSON[protocol.Bot](t, "bot", "add", name, "--machine", machine, "--runtime", "codex")
	}
	mac, linux := add("mac"), add("linux")
	list, err := run(t, "bot", "list")
	if err != nil || !strings.Contains(list, mac.ID) || !strings.Contains(list, linux.ID) {
		t.Fatalf("bot list = %q, %v", list, err)
	}
	if _, err := run(t, "task", "send", name, "review"); err == nil || !strings.Contains(err.Error(), mac.ID) || !strings.Contains(err.Error(), linux.ID) {
		t.Fatalf("ambiguous bot error = %v", err)
	}
	task := runJSON[protocol.Task](t, "task", "send", linux.ID, "review")
	if task.TargetKind != protocol.TargetBot || task.BotID != linux.ID || task.Bot != name {
		t.Fatalf("wrong bot: %+v", task)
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

func TestTaskSendRuntime(t *testing.T) {
	c := cliServer(t)
	local, err := c.RegisterMachine(t.Context(), protocol.MachineEnrollment{Name: "linux", TokenHash: auth.Hash("linux")})
	if err != nil {
		t.Fatal(err)
	}
	p := localconfig.Paths{Dir: t.TempDir()}
	t.Setenv(localconfig.EnvHome, p.Dir)
	if err := p.SaveCredentials(localconfig.Credentials{MachineID: local.MachineID}); err != nil {
		t.Fatal(err)
	}
	task := runJSON[protocol.Task](t, "task", "send", "--runtime", "claude", "local task")
	if task.TargetKind != protocol.TargetDirect || task.Runtime != "claude" || task.MachineID != local.MachineID || task.BotID != "" {
		t.Fatalf("local task = %+v", task)
	}
	remote := runJSON[protocol.Task](t, "task", "send", "--machine", "mac", "--runtime", "codex", "remote task")
	if remote.MachineID == local.MachineID || remote.MachineID == "" || remote.ProjectID == "" {
		t.Fatalf("remote task = %+v", remote)
	}
	inProject := runJSON[protocol.Task](t, "task", "send", "--runtime", "pi", "--project", remote.ProjectID, "project task")
	if inProject.MachineID != remote.MachineID || inProject.ProjectID != remote.ProjectID || inProject.TargetLabel() != "pi" {
		t.Fatalf("project task = %+v", inProject)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"task", "list"}, "TARGET"},
		{[]string{"task", "show", remote.Code()}, "target:  codex"},
		{[]string{"task", "reply", task.Code(), "continue"}, "(claude)"},
	} {
		if out, err := run(t, tc.args...); err != nil || !strings.Contains(out, tc.want) {
			t.Errorf("%v = %q, %v, want %q", tc.args, out, err, tc.want)
		}
	}
}

func TestTaskSendRequiresOneTarget(t *testing.T) {
	for _, args := range [][]string{
		{"--runtime", "pi", "coder", "review"},
		{"--runtime", "pi"},
		{"--runtime", " ", "review"},
		{"--machine", "mac", "coder", "review"},
		{"review"},
	} {
		if _, err := run(t, append([]string{"task", "send"}, args...)...); err == nil || !strings.Contains(err.Error(), "--runtime") {
			t.Errorf("task send %v: %v", args, err)
		}
	}
}

func TestProjectSessionDelegateTask(t *testing.T) {
	c := cliServer(t)
	ctx := t.Context()
	parent := runJSON[protocol.Task](t, "task", "send", "planner", "plan")
	owner, err := model.Read.GetDefaultOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.IssueToken(ctx, model.TokenRequest{
		Subject: model.SessionSubject(parent.TargetKind, parent.BotID, parent.MachineID, parent.Runtime),
		OwnerID: owner, SessionID: parent.SessionID, Task: parent.ID, Delegate: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	child := runJSON[protocol.Task](t, "task", "send", "coder", "worker input", "--token", token)
	if child.ParentSessionID != protocol.PublicSessionID("task", parent.ID) || child.RequestedBy != "delegate" ||
		child.ProjectID != parent.ProjectID || child.ChatID != "" {
		t.Fatalf("child = %+v", child)
	}
	if _, err := run(t, "chat", "--session", child.Code()); err == nil || !strings.Contains(err.Error(), "project session") {
		t.Fatalf("resumed a child session: %v", err)
	}
	if got := runJSON[protocol.Task](t, "task", "reply", child.Code(), "parent input"); got.ID != child.ID {
		t.Fatalf("follow-up returned task %s, want %s", got.ID, child.ID)
	}
	if _, err := run(t, "task", "reply", child.Code(), "worker follow-up", "--token", token); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{c.Token, token} {
		out, err := run(t, "task", "events", child.Code(), "--token", tok)
		if err != nil || !strings.Contains(out, "worker input") || !strings.Contains(out, "worker follow-up") || strings.Count(out, "parent input") != 1 {
			t.Fatalf("child events = %q, %v", out, err)
		}
	}
}

func TestResumeProjectSession(t *testing.T) {
	cliServer(t)
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	parent := runJSON[protocol.Task](t, "task", "send", "coder", "first")
	owner, err := model.Read.GetDefaultOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Add(time.Second)
	if err := model.Atomic(ctx, func(tx *model.Queries) error {
		for i := range 201 {
			if err := tx.SaveTask(ctx, model.SaveTaskParams{
				ID: fmt.Sprintf("tsk_%d", i), OwnerID: owner, TargetKind: parent.TargetKind,
				BotID: model.OptionalID(parent.BotID), MachineID: parent.MachineID, Runtime: parent.Runtime,
				RequestedBy: model.AuthorHuman, State: model.TaskDone, CreatedAt: now, UpdatedAt: now,
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	id := protocol.PublicSessionID("task", parent.ID)
	for i, ref := range []string{id, parent.ID, parent.Code()} {
		stream, cancel := context.WithCancel(ctx)
		out := startStream(t, stream, "", "chat", "--session", ref, "--json", fmt.Sprintf("next-%d", i))
		for n := range i + 2 {
			select {
			case line := <-out:
				var e protocol.Event
				if err := jsonv2.Unmarshal([]byte(line), &e); err != nil {
					t.Fatal(err)
				}
				u, ok := e.Update.(acp.SessionUpdateUserMessage)
				want := "first"
				if n > 0 {
					want = fmt.Sprintf("next-%d", n-1)
				}
				if string(e.SessionID) != id || !ok || protocol.Text(u.Content.Or(nil)) != want {
					t.Fatalf("%s message %d = %s", ref, n, line)
				}
			case <-ctx.Done():
				cancel()
				t.Fatalf("%s did not receive message %d", ref, n)
			}
		}
		cancel()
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
	chat := startStream(t, ctx, "\nsecond\n", "chat", "--bot", "planner", "--project", task.ProjectID, "--json", "first")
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
	main, err := model.Read.GetTaskByNumber(ctx, owner, 2)
	if err != nil || main.ProjectID != task.ProjectID || main.RequestedBy != model.AuthorHuman || main.ParentSessionID != "" {
		t.Fatalf("new session = %+v, %v", main, err)
	}
	planner, err := model.Read.GetBot(ctx, string(main.BotID))
	if err != nil || planner.Name != "planner" {
		t.Fatalf("session bot = %+v, %v", planner, err)
	}
	reply := protocol.NewEvent("", protocol.AgentMessage("msg_reply", "received"))
	reply.SessionID, reply.At, reply.Seq = acp.SessionID(main.SessionID), time.Now().UTC(), 1
	if err := service.SessionEvent(ctx, planner.MachineID, reply); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"user_message", "user_message", "agent_message"} {
		select {
		case line := <-chat:
			var e protocol.Event
			if err := jsonv2.Unmarshal([]byte(line), &e); err != nil {
				t.Fatal(err)
			}
			if e.Update.Tag() != want || string(e.SessionID) != protocol.PublicSessionID("task", main.ID) {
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
