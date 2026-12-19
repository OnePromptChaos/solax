package server_test

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/agenttest"
	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/daemon/conn"
	"github.com/austiecodes/solax/internal/daemon/supervisor"
	"github.com/austiecodes/solax/internal/daemon/workspace"
	"github.com/austiecodes/solax/internal/server"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

type rig struct {
	url    string
	client *client.Client
	fake   *agenttest.FakeRuntime
	home   string

	wire   *client.ACP
	live   desktopLog
	mu     sync.Mutex
	pushes []protocol.Push
}

func newRig(t *testing.T, reply func(r *rig, spec agent.SessionSpec, text string) string, opts ...func(*agenttest.FakeRuntime)) *rig {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	if err := model.Open(ctx, filepath.Join(t.TempDir(), "solax.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { model.Close() })
	app := server.New([]byte("test-secret"), log)
	srv := httptest.NewServer(app.Handler)
	t.Cleanup(func() {
		srv.Close()
		app.Close()
	})
	app.Start(ctx, make(chan error, 4))

	owner, err := service.InitOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := auth.CreateClient(ctx, owner.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{url: srv.URL, client: client.New(srv.URL, token), home: t.TempDir()}

	mtoken, _ := auth.NewToken(auth.PrefixMachine)
	if _, err := r.client.RegisterMachine(ctx, protocol.MachineEnrollment{Name: "mac", TokenHash: auth.Hash(mtoken)}); err != nil {
		t.Fatal(err)
	}

	r.fake = &agenttest.FakeRuntime{KindV: protocol.KindClaude, TurnDelay: 20 * time.Millisecond}
	r.fake.Reply = func(spec agent.SessionSpec, text string) string { return reply(r, spec, text) }
	for _, o := range opts {
		o(r.fake)
	}
	cn := conn.New(srv.URL, mtoken,
		func(ctx context.Context) protocol.MachineInfo {
			return protocol.MachineInfo{
				Runtimes: []protocol.RuntimeProbe{{Kind: protocol.KindClaude, OK: true, Caps: r.fake.Caps()}},
				Home:     r.home, DataDir: r.home, DaemonVersion: "test",
			}
		}, log)
	sup := supervisor.New(ctx, supervisor.Config{
		Runtimes: []agent.Runtime{r.fake},
		Env: func(e protocol.SessionStart) map[string]string {
			return map[string]string{"SOLAX_SERVER": srv.URL, "SOLAX_TOKEN": e.AgentToken, "SOLAX_TASK": e.Task}
		},
		Workspace: workspace.Sources{
			protocol.WorkspaceLocal:   workspace.Local{},
			protocol.WorkspaceManaged: workspace.Managed{Root: filepath.Join(r.home, "projects")},
			protocol.WorkspaceSuper:   workspace.Fixed{Dir: filepath.Join(r.home, "super")},
		}.Prepare,
		Send: cn.Send, Log: log,
	})
	go cn.Run(ctx, sup)
	r.wire = desktopClient(t, r, client.ACPHandlers{})

	waitFor(t, "daemon online", func() bool { return cn.Connected() })
	t.Cleanup(cancel)
	return r
}

func (r *rig) addAgent(t *testing.T, name string, super bool) {
	t.Helper()
	_, err := r.client.CreateAgent(context.Background(), protocol.CreateAgentRequest{
		Machine: "mac", Name: name, Runtime: protocol.KindClaude, Description: name + " agent", Super: super,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (r *rig) watch(t *testing.T) {
	desktopClient(t, r, client.ACPHandlers{Watch: true, Update: r.live.add, Push: func(p protocol.Push) {
		r.mu.Lock()
		r.pushes = append(r.pushes, p)
		r.mu.Unlock()
	}})
}

func (r *rig) replay(ctx context.Context, id acp.SessionID) ([]protocol.Event, error) {
	var log desktopLog
	c, err := r.client.DialACP(ctx, client.ACPHandlers{Update: log.add})
	if err != nil {
		return nil, err
	}
	defer c.Close()
	_, err = c.Resume(ctx, acp.ResumeSessionRequest{SessionID: id, Cwd: "/", ReplayFrom: acp.ReplayFromStart{}})
	return log.snapshot(), err
}

func (r *rig) send(ctx context.Context, chatID, text string, mode protocol.InputMode) (acp.PromptResponse, error) {
	if chatID == "" {
		ch, err := r.wire.DefaultChat(ctx)
		if err != nil {
			return acp.PromptResponse{}, err
		}
		chatID = ch.ID
	}
	req := desktopPrompt(acp.SessionID(protocol.PublicSessionID("chat", chatID)), text, acp.IdempotencyKey(rand.Text()))
	_ = req.Meta.Set(protocol.ACPTargetKey, protocol.ACPTarget{Mode: mode})
	return r.wire.Prompt(ctx, req)
}

func (r *rig) newChat(ctx context.Context, title string) (protocol.Chat, error) {
	req := acp.NewSessionRequest{Cwd: "/"}
	_ = req.Meta.Set(protocol.ACPSetupKey, protocol.ACPSetup{Kind: "chat", Title: title})
	out, err := r.wire.New(ctx, req)
	if err != nil {
		return protocol.Chat{}, err
	}
	res, _, err := out.Meta.Get[protocol.ACPResult](protocol.ACPResultKey)
	if err != nil || res.Chat == nil {
		return protocol.Chat{}, errors.New("missing new chat")
	}
	return *res.Chat, nil
}

func (r *rig) pushCount(event string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, p := range r.pushes {
		if p.Event == event {
			n++
		}
	}
	return n
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestTaskRoundTrip(t *testing.T) {
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return "echo: " + text })
	r.watch(t)
	r.addAgent(t, "coder", false)
	ctx := context.Background()

	j, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Agent: "coder", Prompt: "fix the bug"})
	if err != nil {
		t.Fatal(err)
	}
	if j.State != "queued" {
		t.Fatalf("dispatch returned state %q, want queued (it must not wait)", j.State)
	}
	var got protocol.Task
	waitFor(t, "task done", func() bool {
		got, _ = r.client.Task(ctx, j.ID)
		return got.State == "done"
	})
	if got.Result != "echo: fix the bug" {
		t.Fatalf("result = %q", got.Result)
	}
	starts := r.fake.Starts()
	if len(starts) != 1 || starts[0].Env["SOLAX_TOKEN"] == "" || starts[0].Env["SOLAX_TASK"] != j.ID {
		t.Fatalf("session spec = %+v", starts)
	}

	if _, err := r.client.FollowUp(ctx, j.ID, "and add a test"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "follow-up done", func() bool {
		got, _ = r.client.Task(ctx, j.ID)
		return got.State == "done" && got.Result == "echo: and add a test"
	})
	if n := len(r.fake.Starts()); n != 1 {
		t.Fatalf("follow-up started %d sessions, want the same one", n)
	}

	evs, err := r.replay(ctx, acp.SessionID(protocol.PublicSessionID("task", j.ID)))
	if err != nil || len(evs) < 6 {
		t.Fatalf("stored events = %d, %v", len(evs), err)
	}
	waitFor(t, "stream pushes", func() bool { return len(r.live.snapshot()) >= 8 && r.pushCount("task") >= 2 })
}

func userText(text string) string {
	const end = "</system-reminder>"
	if i := strings.LastIndex(text, end); i >= 0 {
		return strings.TrimSpace(text[i+len(end):])
	}
	return text
}

func TestSuperAgentRoutesAsync(t *testing.T) {
	r := newRig(t, func(r *rig, spec agent.SessionSpec, text string) string {
		if spec.Env["SOLAX_TASK"] != "" {
			return "worker did: " + text
		}
		me := client.New(r.url, spec.Env["SOLAX_TOKEN"])
		switch {
		case strings.Contains(text, "<system-reminder>\n[task "):
			return "Done. " + text[strings.Index(text, "result:"):]
		case userText(text) != "":
			j, err := me.Dispatch(context.Background(), protocol.DispatchRequest{Agent: "coder", Prompt: userText(text)})
			if err != nil {
				return "dispatch failed: " + err.Error()
			}
			return "I gave it to coder as " + j.ID + "."
		}
		return "?"
	})
	r.addAgent(t, "router", true)
	r.addAgent(t, "coder", false)
	ctx := context.Background()

	if _, err := r.send(ctx, "", "write the README", ""); err != nil {
		t.Fatal(err)
	}
	chat, err := r.wire.DefaultChat(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := acp.SessionID(protocol.PublicSessionID("chat", chat.ID))
	var report acp.SessionUpdateSessionMessage
	waitFor(t, "summary from the Super Agent", func() bool {
		events, err := r.replay(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range events {
			if e.SessionID != id {
				continue
			}
			switch u := e.Update.(type) {
			case acp.SessionUpdateSessionMessage:
				report = u
			case acp.SessionUpdateAgentMessage:
				if strings.Contains(protocol.Text(u.Content.Or(nil)), "worker did: write the README") {
					return true
				}
			}
		}
		return false
	})
	tasks, _ := r.client.Tasks(ctx, 10)
	if len(tasks) != 1 || tasks[0].RequestedBy != "super" || tasks[0].State != "done" {
		t.Fatalf("tasks = %+v", tasks)
	}
	if report.SenderSessionID.Or("") != acp.SessionID(protocol.PublicSessionID("task", tasks[0].ID)) || report.RecipientSessionID.Or("") != id || report.SenderMessageID.Or("") == "" || protocol.Text(report.Content.Or(nil)) != "worker did: write the README" {
		t.Fatalf("missing child result in linked report: %+v", report)
	}
	for _, s := range r.fake.Starts() {
		if s.Env["SOLAX_TASK"] == "" && s.Dir != filepath.Join(r.home, "super") {
			t.Fatalf("the Super Agent works in %q", s.Dir)
		}
	}
	if tasks[0].Project != "write-the-readme" {
		t.Fatalf("task project = %q", tasks[0].Project)
	}
}

func TestInterruptSuper(t *testing.T) {
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return "ok" })
	r.addAgent(t, "router", true)
	ctx := context.Background()

	chat, err := r.wire.DefaultChat(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := acp.SessionID(protocol.PublicSessionID("chat", chat.ID))
	if err := r.wire.Cancel(id); err != nil || r.fake.Interrupts() != 0 {
		t.Fatalf("interrupt with no session: err %v, interrupts %d", err, r.fake.Interrupts())
	}
	if _, err := r.send(ctx, "", "hello", ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a reply", func() bool {
		events, _ := r.replay(ctx, id)
		for _, e := range events {
			if u, ok := e.Update.(acp.SessionUpdateAgentMessage); ok && protocol.Text(u.Content.Or(nil)) == "ok" {
				return true
			}
		}
		return false
	})
	if err := r.wire.Cancel(id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "session/cancel", func() bool { return r.fake.Interrupts() == 1 })
}

func TestInterruptTask(t *testing.T) {
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return "ok" },
		func(f *agenttest.FakeRuntime) { f.TurnDelay = 2 * time.Second })
	r.addAgent(t, "coder", false)
	ctx := context.Background()

	j, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Agent: "coder", Prompt: "write the README"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the task runs", func() bool {
		j, _ = r.client.Task(ctx, j.ID)
		return j.State == "running"
	})
	id := acp.SessionID(protocol.PublicSessionID("task", j.ID))
	if _, err := r.wire.Resume(ctx, acp.ResumeSessionRequest{SessionID: id, Cwd: "/"}); err != nil {
		t.Fatal(err)
	}
	if err := r.wire.Cancel(id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "session/cancel", func() bool { return r.fake.Interrupts() == 1 })
	waitFor(t, "the turn ends", func() bool {
		j, _ = r.client.Task(ctx, j.ID)
		return j.State != "running"
	})
	if err := r.wire.Cancel(id); err != nil || r.fake.Interrupts() != 1 {
		t.Fatalf("interrupt of a task that does not run: err %v, interrupts %d", err, r.fake.Interrupts())
	}
}

func TestTaskWorksInItsProject(t *testing.T) {
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return "ok" })
	r.addAgent(t, "coder", false)
	r.addAgent(t, "reviewer", false)
	ctx := context.Background()

	dir := t.TempDir()
	p, err := r.client.CreateProject(ctx, protocol.CreateProjectRequest{Name: "app", Machine: "mac", Path: dir, Description: "the app"})
	if err != nil || p.Kind != "local" || p.Machine != "mac" || !p.Online {
		t.Fatalf("project = %+v, %v", p, err)
	}
	if _, err := r.client.CreateProject(ctx, protocol.CreateProjectRequest{Name: "app", Machine: "mac", Path: dir}); err == nil {
		t.Fatal("a second project named app: no error")
	}
	if _, err := r.client.CreateProject(ctx, protocol.CreateProjectRequest{Name: "rel", Machine: "mac", Path: "src/app"}); err == nil {
		t.Fatal("a relative folder: no error")
	}

	dirOf := map[string]string{}
	run := func(req protocol.DispatchRequest) protocol.Task {
		t.Helper()
		j, err := r.client.Dispatch(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "task "+j.ID+" done", func() bool {
			j, _ = r.client.Task(ctx, j.ID)
			return j.State == "done"
		})
		for _, s := range r.fake.Starts() {
			if s.Env["SOLAX_TASK"] == j.ID {
				dirOf[j.ID] = s.Dir
			}
		}
		return j
	}
	a := run(protocol.DispatchRequest{Agent: "coder", Project: "app", Prompt: "fix the bug"})
	b := run(protocol.DispatchRequest{Agent: "reviewer", Project: p.ID, Prompt: "review the fix"})
	c := run(protocol.DispatchRequest{Agent: "coder", Prompt: "draft a note"})
	if a.Project != "app" || a.ProjectID != p.ID || dirOf[a.ID] != dir || dirOf[b.ID] != dir {
		t.Fatalf("project tasks: %+v in %q, %+v in %q; want %q", a, dirOf[a.ID], b, dirOf[b.ID], dir)
	}
	if c.Project != "draft-a-note" || c.ProjectID == "" || dirOf[c.ID] != filepath.Join(r.home, "projects", "draft-a-note") {
		t.Fatalf("task without a project: %+v in %q", c, dirOf[c.ID])
	}
	d := run(protocol.DispatchRequest{Agent: "coder", Prompt: "draft a note"})
	e := run(protocol.DispatchRequest{Agent: "reviewer", Project: c.Project, Prompt: "review the note"})
	if d.Project != "draft-a-note-2" || dirOf[e.ID] != dirOf[c.ID] {
		t.Fatalf("second task %+v; reviewer in %q, want %q", d, dirOf[e.ID], dirOf[c.ID])
	}
	ps, _ := r.client.Projects(ctx)
	var managed protocol.Project
	for _, q := range ps {
		if q.ID == c.ProjectID {
			managed = q
		}
	}
	if managed.Kind != "managed" || managed.Path != "~/.solax/projects/draft-a-note" || managed.Machine != "mac" || managed.Description != "draft a note" {
		t.Fatalf("managed project = %+v", managed)
	}
	moved := "/tmp/elsewhere"
	if _, err := r.client.UpdateProject(ctx, c.Project, protocol.UpdateProjectRequest{Path: &moved}); err == nil {
		t.Fatal("moved the folder of a managed project: no error")
	}

	mtoken, _ := auth.NewToken(auth.PrefixMachine)
	if _, err := r.client.RegisterMachine(ctx, protocol.MachineEnrollment{Name: "dev", TokenHash: auth.Hash(mtoken)}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.client.CreateProject(ctx, protocol.CreateProjectRequest{Name: "infra", Machine: "dev", Path: "/srv/infra"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Agent: "coder", Project: "infra", Prompt: "x"}); err == nil ||
		!strings.Contains(err.Error(), "another machine") {
		t.Fatalf("dispatch to a project on another machine: err = %v", err)
	}

	if err := r.client.DeleteProject(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	ps, _ = r.client.Projects(ctx)
	var names []string
	for _, q := range ps {
		names = append(names, q.Name)
	}
	if strings.Join(names, ",") != "draft-a-note,draft-a-note-2,infra" {
		t.Fatalf("projects = %v", names)
	}
	if j, _ := r.client.Task(ctx, a.ID); j.Project != "app" {
		t.Fatalf("task of a removed project = %+v", j)
	}
}

func TestAgentInstructionsReachSession(t *testing.T) {
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return "ok" })
	ctx := context.Background()
	a, err := r.client.CreateAgent(ctx, protocol.CreateAgentRequest{
		Machine: "mac", Name: "reviewer", Runtime: protocol.KindClaude,
		Instructions: "  Review Go code. Report bugs only.\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.Instructions != "Review Go code. Report bugs only." {
		t.Fatalf("created instructions = %q, want them trimmed", a.Instructions)
	}
	edited := "Review Go code and its tests."
	if a, err = r.client.UpdateAgent(ctx, "reviewer", protocol.UpdateAgentRequest{Instructions: &edited}); err != nil || a.Instructions != edited {
		t.Fatalf("updated = %+v, %v", a, err)
	}
	as, err := r.client.Agents(ctx)
	if err != nil || len(as) != 1 || as[0].Instructions != edited {
		t.Fatalf("agents = %+v, %v", as, err)
	}

	j, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Agent: "reviewer", Prompt: "review the auth package"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "task done", func() bool {
		got, _ := r.client.Task(ctx, j.ID)
		return got.State == "done"
	})
	if starts := r.fake.Starts(); len(starts) != 1 || starts[0].Instructions != edited {
		t.Fatalf("session spec = %+v", starts)
	}
}

func TestChildFollowUpsReachWorkerAndNotifyParent(t *testing.T) {
	var mu sync.Mutex
	var superGot []string
	superText := func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(superGot, "\n")
	}
	r := newRig(t, func(r *rig, spec agent.SessionSpec, text string) string {
		if spec.Env["SOLAX_TASK"] != "" {
			return "worker did: " + text
		}
		mu.Lock()
		superGot = append(superGot, text)
		mu.Unlock()
		me := client.New(r.url, spec.Env["SOLAX_TOKEN"])
		if text == "fix auth" {
			if _, err := me.Dispatch(t.Context(), protocol.DispatchRequest{Agent: "coder", Prompt: "fix auth"}); err != nil {
				return "dispatch failed: " + err.Error()
			}
			return "sent to coder"
		}
		if strings.Contains(userText(text), "add a benchmark") {
			tasks, err := me.Tasks(t.Context(), 1)
			if err != nil || len(tasks) != 1 || !strings.Contains(text, tasks[0].ID) {
				return "missing task"
			}
			if _, err := me.FollowUp(t.Context(), tasks[0].ID, "benchmark by Super"); err != nil {
				return "follow-up failed: " + err.Error()
			}
			return "sent the follow-up to coder"
		}
		return "noted"
	}, func(f *agenttest.FakeRuntime) {
		f.Steer = true
		f.TurnDelay = 300 * time.Millisecond
	})
	r.addAgent(t, "router", true)
	r.addAgent(t, "coder", false)
	ctx := t.Context()

	if _, err := r.send(ctx, "", "fix auth", ""); err != nil {
		t.Fatal(err)
	}
	var task protocol.Task
	waitFor(t, "the delegated task runs", func() bool {
		ts, _ := r.client.Tasks(ctx, 10)
		if len(ts) == 1 && ts[0].State == protocol.TaskRunning {
			task = ts[0]
			return true
		}
		return false
	})
	if task.RequestedBy != "super" || task.TurnBy != "super" {
		t.Fatalf("task = %+v, want requested and owned by super", task)
	}

	steered, err := r.client.Steer(ctx, task.ID, "use a 30s leeway")
	if err != nil || steered.TurnBy != "super" {
		t.Fatalf("steer = %+v, %v", steered, err)
	}
	waitFor(t, "worker receives the user's instruction and the parent note", func() bool {
		got := superText()
		return strings.Contains(got, "the user steered task "+task.ID) && strings.Contains(got, "use a 30s leeway") && strings.Contains(got, "worker did: fix auth")
	})
	if got, err := r.client.Task(ctx, task.ID); err != nil || !strings.Contains(got.Result, "worker did: fix auth") || !strings.Contains(got.Result, "use a 30s leeway") {
		t.Fatalf("worker input changed without the parent: %+v, %v", got, err)
	}

	followed, err := r.client.FollowUp(ctx, task.ID, "add a benchmark")
	if err != nil || followed.TurnBy != "human" {
		t.Fatalf("follow-up = %+v, %v", followed, err)
	}
	waitFor(t, "worker receives its direct follow-up", func() bool {
		got, _ := r.client.Task(ctx, task.ID)
		return got.Result == "worker did: add a benchmark"
	})
	if got, err := r.client.Task(ctx, task.ID); err != nil || got.TurnBy != "human" || got.Result != "worker did: add a benchmark" {
		t.Fatalf("worker follow-up = %+v, %v", got, err)
	}

	direct, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Agent: "coder", Prompt: "direct"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the direct task runs", func() bool {
		got, _ := r.client.Task(ctx, direct.ID)
		return got.State == protocol.TaskRunning
	})
	if _, err := r.client.Steer(ctx, direct.ID, "steer this task"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the worker receives a direct steer", func() bool {
		got, _ := r.client.Task(ctx, direct.ID)
		return got.State == protocol.TaskDone && got.TurnBy == "human" && got.Result == "worker did: direct\n\nsteer this task"
	})
}

func TestAgentConcurrencyQueuesAndIsolatesAgents(t *testing.T) {
	first := make(chan struct{})
	second := make(chan struct{})
	releaseFirst := sync.OnceFunc(func() { close(first) })
	releaseSecond := sync.OnceFunc(func() { close(second) })
	defer releaseFirst()
	defer releaseSecond()
	var (
		mu       sync.Mutex
		order    []string
		inFlight int
		peak     int
	)
	r := newRig(t, func(_ *rig, spec agent.SessionSpec, text string) string {
		if strings.HasPrefix(text, "coder-") {
			mu.Lock()
			inFlight++
			if inFlight > peak {
				peak = inFlight
			}
			order = append(order, text)
			mu.Unlock()
			switch text {
			case "coder-1":
				<-first
			case "coder-a", "coder-b":
				<-second
			}
			mu.Lock()
			inFlight--
			mu.Unlock()
		}
		return "done: " + text
	}, func(f *agenttest.FakeRuntime) {
		f.TurnDelay = 20 * time.Millisecond
	})
	ctx := context.Background()

	coder, err := r.client.CreateAgent(ctx, protocol.CreateAgentRequest{
		Machine: "mac", Name: "coder", Runtime: protocol.KindClaude, Description: "coder", MaxConcurrent: 1,
	})
	if err != nil || coder.MaxConcurrent != 1 {
		t.Fatalf("coder = %+v, %v; want MaxConcurrent=1", coder, err)
	}
	r.addAgent(t, "reviewer", false)
	if ags, err := r.client.Agents(ctx); err != nil || len(ags) < 2 {
		t.Fatalf("Agents = %+v, %v", ags, err)
	} else {
		for _, a := range ags {
			if a.Name == "reviewer" && a.MaxConcurrent != 4 {
				t.Fatalf("reviewer default MaxConcurrent = %d, want 4", a.MaxConcurrent)
			}
		}
	}

	var coderIDs []string
	for _, p := range []string{"coder-1", "coder-2", "coder-3", "coder-4", "coder-5"} {
		j, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Agent: "coder", Prompt: p})
		if err != nil {
			t.Fatal(err)
		}
		coderIDs = append(coderIDs, j.ID)
	}
	rev, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Agent: "reviewer", Prompt: "review-1"})
	if err != nil {
		t.Fatal(err)
	}

	waitFor(t, "reviewer finishes while coder works through its queue", func() bool {
		got, _ := r.client.Task(ctx, rev.ID)
		return got.State == protocol.TaskDone
	})
	releaseFirst()
	for _, id := range coderIDs {
		waitFor(t, "coder task "+id, func() bool {
			got, _ := r.client.Task(ctx, id)
			if got.State == protocol.TaskFailed {
				t.Fatalf("task %s failed instead of queueing: %s", id, got.Error)
			}
			return got.State == protocol.TaskDone
		})
	}
	mu.Lock()
	gotPeak := peak
	gotOrder := append([]string(nil), order...)
	mu.Unlock()
	if gotPeak != 1 {
		t.Fatalf("coder peak concurrency = %d, want 1", gotPeak)
	}
	wantOrder := []string{"coder-1", "coder-2", "coder-3", "coder-4", "coder-5"}
	if strings.Join(gotOrder, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("coder FIFO order = %v, want %v", gotOrder, wantOrder)
	}

	two := 2
	if updated, err := r.client.UpdateAgent(ctx, "coder", protocol.UpdateAgentRequest{MaxConcurrent: &two}); err != nil || updated.MaxConcurrent != 2 {
		t.Fatalf("UpdateAgent = %+v, %v", updated, err)
	}
	mu.Lock()
	peak = 0
	mu.Unlock()
	var par []string
	for _, p := range []string{"coder-a", "coder-b", "coder-c"} {
		j, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Agent: "coder", Prompt: p})
		if err != nil {
			t.Fatal(err)
		}
		par = append(par, j.ID)
	}
	waitFor(t, "two simultaneous coder turns", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return inFlight == 2
	})
	releaseSecond()
	for _, id := range par {
		waitFor(t, "parallel coder task "+id, func() bool {
			got, _ := r.client.Task(ctx, id)
			return got.State == protocol.TaskDone
		})
	}
	mu.Lock()
	gotPeak = peak
	mu.Unlock()
	if gotPeak != 2 {
		t.Fatalf("coder peak concurrency after update = %d, want 2", gotPeak)
	}
}

func TestSessionStagingQueueAndSteer(t *testing.T) {
	var (
		mu         sync.Mutex
		superTurns []string
	)
	r := newRig(t, func(_ *rig, spec agent.SessionSpec, text string) string {
		if spec.Env["SOLAX_TASK"] != "" {
			return "worker did: " + text
		}
		mu.Lock()
		superTurns = append(superTurns, text)
		mu.Unlock()
		return "super did: " + text
	}, func(f *agenttest.FakeRuntime) {
		f.Steer = true
		f.TurnDelay = 500 * time.Millisecond
	})
	r.addAgent(t, "router", true)
	r.addAgent(t, "coder", false)
	ctx := context.Background()

	j, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Agent: "coder", Prompt: "initial work"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "task running", func() bool {
		got, _ := r.client.Task(ctx, j.ID)
		return got.State == protocol.TaskRunning
	})

	if _, err := r.client.FollowUp(ctx, j.ID, "cancel me"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.client.FollowUp(ctx, j.ID, "promote me"); err != nil {
		t.Fatal(err)
	}
	ins, err := r.client.SessionInputs(ctx, j.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ins) != 2 || ins[0].Text != "cancel me" || ins[0].State != protocol.InputQueued || ins[1].Text != "promote me" || ins[1].State != protocol.InputQueued {
		t.Fatalf("queued task inputs = %+v, want 2 queued inputs", ins)
	}

	if err := r.client.CancelSessionInput(ctx, j.SessionID, ins[0].ID); err != nil {
		t.Fatalf("cancel queued input: %v", err)
	}
	if err := r.client.SteerSessionInput(ctx, j.SessionID, ins[1].ID); err != nil {
		t.Fatalf("promote queued input to steer: %v", err)
	}
	waitFor(t, "promoted input transitions to steering", func() bool {
		cur, _ := r.client.SessionInputs(ctx, j.SessionID)
		return len(cur) == 1 && cur[0].ID == ins[1].ID && cur[0].State == protocol.InputSteering
	})
	if err := r.client.CancelSessionInput(ctx, j.SessionID, ins[1].ID); err == nil {
		t.Fatal("cancelling already-sent steer input succeeded, want conflict error")
	}

	waitFor(t, "task finishes with steered input and empty staging", func() bool {
		got, _ := r.client.Task(ctx, j.ID)
		cur, _ := r.client.SessionInputs(ctx, j.SessionID)
		return got.State == protocol.TaskDone && len(cur) == 0
	})
	gotTask, err := r.client.Task(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotTask.Result, "promote me") || strings.Contains(gotTask.Result, "cancel me") {
		t.Fatalf("task result = %q, want promote me and not cancel me", gotTask.Result)
	}

	if _, err := r.send(ctx, "", "super start", ""); err != nil {
		t.Fatal(err)
	}
	var superSes string
	waitFor(t, "super session busy", func() bool {
		ags, _ := r.client.Agents(ctx)
		for _, a := range ags {
			if a.Role == "super" && a.SessionID != "" {
				superSes = a.SessionID
			}
		}
		if superSes == "" {
			return false
		}
		ch, err := r.wire.DefaultChat(ctx)
		if err != nil {
			return false
		}
		s, err := r.wire.Status(ctx, acp.SessionID(protocol.PublicSessionID("chat", ch.ID)))
		return err == nil && s.State.Tag() == "running" && r.fake.Starts() != nil
	})

	dropped, err := r.send(ctx, "", "drop super msg", "")
	if err != nil {
		t.Fatal(err)
	}
	sins, err := r.client.SessionInputs(ctx, superSes)
	if err != nil {
		t.Fatal(err)
	}
	if len(sins) != 1 || sins[0].State != protocol.InputQueued || sins[0].MessageID != string(dropped.MessageID) {
		t.Fatalf("super queued inputs = %+v, want 1 queued input linked to %s", sins, string(dropped.MessageID))
	}
	if err := r.client.CancelSessionInput(ctx, superSes, sins[0].ID); err != nil {
		t.Fatalf("cancel super queued input: %v", err)
	}
	ch, err := r.wire.DefaultChat(ctx)
	if err != nil {
		t.Fatal(err)
	}
	events, err := r.replay(ctx, acp.SessionID(protocol.PublicSessionID("chat", ch.ID)))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if m, ok := e.Update.(acp.SessionUpdateUserMessage); ok && m.MessageID == dropped.MessageID && !m.Content.IsNull() {
			t.Fatalf("withdrawn content retained: %+v", m)
		}
	}
	if _, err := r.send(ctx, "", "steer super", protocol.ModeSteer); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "super finishes with steer and clears staging", func() bool {
		mu.Lock()
		n := len(superTurns)
		mu.Unlock()
		cur, _ := r.client.SessionInputs(ctx, superSes)
		return n == 1 && len(cur) == 0
	})
	mu.Lock()
	gotSuper := superTurns[0]
	mu.Unlock()
	if !strings.Contains(gotSuper, "steer super") || strings.Contains(gotSuper, "drop super msg") {
		t.Fatalf("super turn = %q, want steer super and not drop super msg", gotSuper)
	}
}

func TestSuperChatsQueueEvictAndResume(t *testing.T) {
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return "reply: " + text },
		func(f *agenttest.FakeRuntime) { f.TurnDelay = 600 * time.Millisecond })
	ctx := context.Background()
	if _, err := r.client.CreateAgent(ctx, protocol.CreateAgentRequest{
		Machine: "mac", Name: "router", Runtime: protocol.KindClaude, Super: true, MaxConcurrent: 1,
	}); err != nil {
		t.Fatal(err)
	}
	newChat := func(title string) protocol.Chat {
		t.Helper()
		ch, err := r.newChat(ctx, title)
		if err != nil {
			t.Fatal(err)
		}
		return ch
	}
	a, b := newChat("A"), newChat("B")
	lookup := func(id string) protocol.ACPObject {
		t.Helper()
		s, err := r.wire.Status(ctx, acp.SessionID(protocol.PublicSessionID("chat", id)))
		if err != nil {
			t.Fatal(err)
		}
		obj, ok, err := s.Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
		if !ok || err != nil {
			t.Fatalf("bad chat metadata: %+v", s)
		}
		return obj
	}
	send := func(ch protocol.Chat, text string) {
		t.Helper()
		if _, err := r.send(ctx, ch.ID, text, ""); err != nil {
			t.Fatal(err)
		}
	}
	waitReply := func(ch protocol.Chat, text string) {
		t.Helper()
		waitFor(t, "reply and idle chat", func() bool {
			msgs, err := r.replay(ctx, acp.SessionID(protocol.PublicSessionID("chat", ch.ID)))
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range msgs {
				if u, ok := m.Update.(acp.SessionUpdateAgentMessage); ok && protocol.Text(u.Content.Or(nil)) == "reply: "+text {
					state := lookup(ch.ID)
					return !state.Busy && !state.Queued
				}
			}
			return false
		})
	}
	send(a, "first")
	waitFor(t, "A running", func() bool { return lookup(a.ID).Busy })
	send(b, "second")
	if got := lookup(b.ID); got.Busy || !got.Queued {
		t.Fatalf("B should be queued while A runs: %+v", got)
	}
	waitReply(a, "first")
	waitReply(b, "second")
	send(a, "third")
	waitReply(a, "third")
	starts := r.fake.Starts()
	if len(starts) != 3 || starts[2].SessionID != a.SessionID || starts[2].Resume == nil || starts[2].Resume.NativeID != "native-"+a.SessionID {
		t.Fatalf("A was not resumed after eviction: %+v", starts)
	}
}

func TestRenameSuperChatRoundTrip(t *testing.T) {
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return text })
	ctx := context.Background()
	a, err := r.newChat(ctx, "A")
	if err != nil {
		t.Fatal(err)
	}
	id := acp.SessionID(protocol.PublicSessionID("chat", a.ID))
	res, err := r.wire.SetTitle(ctx, id, "   新标题   ")
	if err != nil {
		t.Fatal(err)
	}
	result, _, err := res.Meta.Get[protocol.ACPResult](protocol.ACPResultKey)
	got := result.Chat
	if err != nil || got == nil || got.Title != "新标题" || got.ID != a.ID || got.SessionID != a.SessionID || !got.UpdatedAt.Equal(a.UpdatedAt) {
		t.Fatalf("rename = %+v, %v", got, err)
	}
	if _, err := r.wire.SetTitle(ctx, id, " "); err == nil {
		t.Fatal("blank rename succeeded")
	}
	if _, err := r.wire.SetTitle(ctx, id, strings.Repeat("字", 61)); err == nil {
		t.Fatal("long rename succeeded")
	}
	chats, err := r.wire.List(ctx, acp.ListSessionsRequest{})
	if err != nil || len(chats.Sessions) != 1 || chats.Sessions[0].Title == nil || *chats.Sessions[0].Title != "新标题" {
		t.Fatalf("chats = %+v, %v", chats, err)
	}
}

func TestDefaultChatOutsideRecentChats(t *testing.T) {
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return text })
	r.addAgent(t, "router", true)
	ctx := t.Context()
	first, err := r.wire.DefaultChat(ctx)
	if err != nil || first.ID == "" {
		t.Fatalf("default chat = %+v, %v", first, err)
	}
	owner, err := model.Read.GetDefaultOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = model.Atomic(ctx, func(tx *model.Queries) error {
		for i := range 200 {
			stamp := first.CreatedAt.Add(time.Duration(i+1) * time.Millisecond)
			if err := tx.CreateChat(ctx, model.CreateChatParams{
				ID: model.NewIDAt(model.PrefixChat, stamp), OwnerID: owner, CreatedAt: stamp, UpdatedAt: stamp,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	page, err := r.wire.List(ctx, acp.ListSessionsRequest{})
	recent := page.Sessions
	if err != nil || len(recent) != 100 || page.NextCursor == nil {
		t.Fatalf("recent chats = %d, %v", len(recent), err)
	}
	for _, ch := range recent {
		if string(ch.SessionID) == protocol.PublicSessionID("chat", first.ID) {
			t.Fatal("default chat still on the first page")
		}
	}
	got, err := r.wire.DefaultChat(ctx)
	if err != nil || got.ID != first.ID {
		t.Fatalf("default chat = %+v, %v, want %s", got, err, first.ID)
	}
	msg, err := r.send(ctx, "", "hello", "")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := model.Read.GetMessage(ctx, string(msg.MessageID))
	if err != nil || stored.ChatID != got.ID {
		t.Fatalf("message chat = %q, %v, want %q", stored.ChatID, err, got.ID)
	}
}

func TestDaemonReconnectKeepsOpenSession(t *testing.T) {
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return text })
	r.addAgent(t, "coder", false)
	ctx := t.Context()
	machines, err := r.client.Machines(ctx)
	if err != nil || len(machines) != 1 {
		t.Fatalf("machines = %v, %v", machines, err)
	}
	id := machines[0].ID
	task, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Agent: "coder", Prompt: "first"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "completed task", func() bool {
		j, err := r.client.Task(ctx, task.ID)
		return err == nil && j.State == protocol.TaskDone
	})
	before, err := r.replay(ctx, acp.SessionID(protocol.PublicSessionID("task", task.ID)))
	if err != nil {
		t.Fatal(err)
	}
	service.Disconnect(id)
	waitFor(t, "daemon disconnected", func() bool { return !service.Online(id) })
	waitFor(t, "daemon reconnected", func() bool {
		m, err := model.Read.GetMachine(ctx, id)
		return err == nil && m.Online && service.Online(id)
	})
	ses, err := model.Read.GetSession(ctx, task.SessionID)
	if err != nil || !ses.Live || ses.State != protocol.SessionIdle {
		t.Fatalf("session = %+v, %v", ses, err)
	}
	if after, err := r.replay(ctx, acp.SessionID(protocol.PublicSessionID("task", task.ID))); err != nil || len(after) != len(before) {
		t.Fatalf("status changed history from %d to %d: %v", len(before), len(after), err)
	}
	if _, err := r.client.FollowUp(ctx, task.ID, "second"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second turn", func() bool {
		j, err := r.client.Task(ctx, task.ID)
		return err == nil && j.State == protocol.TaskDone && j.Result == "second"
	})
	if n := len(r.fake.Starts()); n != 1 {
		t.Fatalf("started %d sessions, want 1", n)
	}
}
