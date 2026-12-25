package server_test

import (
	"context"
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
	starts []protocol.SessionStart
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
			r.mu.Lock()
			r.starts = append(r.starts, e)
			r.mu.Unlock()
			env := map[string]string{"SOLAX_SERVER": srv.URL, "SOLAX_TOKEN": e.AgentToken, "SOLAX_TASK": e.Task, "SOLAX_RUNTIME": string(e.Runtime)}
			if e.Bot != "" {
				env["SOLAX_BOT"] = e.Bot
			}
			return env
		},
		Workspace: workspace.Sources{
			protocol.WorkspaceLocal:   workspace.Local{},
			protocol.WorkspaceManaged: workspace.Managed{Root: filepath.Join(r.home, "projects")},
		}.Prepare,
		Send: cn.Send, Log: log,
	})
	go cn.Run(ctx, sup)
	r.wire = desktopClient(t, r, client.ACPHandlers{})

	waitFor(t, "daemon online", func() bool { return cn.Connected() })
	t.Cleanup(cancel)
	return r
}

func (r *rig) addBot(t *testing.T, name string) {
	t.Helper()
	_, err := r.client.CreateBot(context.Background(), protocol.CreateBotRequest{
		Machine: "mac", Name: name, Runtime: protocol.KindClaude, Description: name + " bot",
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
	r.addBot(t, "coder")
	ctx := context.Background()

	j, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Bot: "coder", Prompt: "fix the bug"})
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

func TestProjectBotRoutesAsync(t *testing.T) {
	ctx := t.Context()
	r := newRig(t, func(r *rig, spec agent.SessionSpec, text string) string {
		if spec.Env["SOLAX_BOT"] == "coder" {
			return "worker did: " + text
		}
		if _, result, ok := strings.Cut(text, "result:\n"); ok {
			return "Done. " + result
		}
		me := client.New(r.url, spec.Env["SOLAX_TOKEN"])
		j, err := me.Dispatch(ctx, protocol.DispatchRequest{Bot: "coder", Prompt: userText(text)})
		if err != nil {
			return "dispatch failed: " + err.Error()
		}
		return "I gave it to coder as " + j.ID + "."
	})
	r.addBot(t, "planner")
	r.addBot(t, "coder")
	id := newDesktopSession(t, r.wire, protocol.ACPSetup{Kind: "task", Bot: "planner"})
	if _, err := r.wire.Prompt(ctx, desktopPrompt(id, "write the README", "first")); err != nil {
		t.Fatal(err)
	}
	var report acp.SessionUpdateSessionMessage
	waitFor(t, "summary from the parent bot", func() bool {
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
				if strings.Contains(protocol.Text(u.Content.Or(nil)), "Done. worker did: write the README") {
					return true
				}
			}
		}
		return false
	})
	tasks, err := r.client.Tasks(ctx, 10)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
	child, parent := tasks[0], tasks[1]
	if child.RequestedBy == "human" {
		child, parent = parent, child
	}
	if child.ParentSessionID != string(id) || child.RequestedBy != "delegate" || child.State != protocol.TaskDone ||
		child.ProjectID != parent.ProjectID || parent.Project != "write-the-readme" {
		t.Fatalf("unexpected task tree = %+v", tasks)
	}
	if report.SenderSessionID.Or("") != acp.SessionID(protocol.PublicSessionID("task", child.ID)) || report.RecipientSessionID.Or("") != id || report.SenderMessageID.Or("") == "" || protocol.Text(report.Content.Or(nil)) != "worker did: write the README" {
		t.Fatalf("missing child result in linked report: %+v", report)
	}
	for _, s := range r.fake.Starts() {
		if s.Dir != filepath.Join(r.home, "projects", parent.Project) {
			t.Fatalf("bot works in %q", s.Dir)
		}
	}
}

func TestDesktopRejectsRetiredChatSetup(t *testing.T) {
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { return "unexpected" })
	r.addBot(t, "coder")
	for _, setup := range []protocol.ACPSetup{{}, {Kind: "chat"}, {Kind: "chat", Default: true}, {Kind: "task", Bot: "coder", Default: true}} {
		req := acp.NewSessionRequest{Cwd: "/"}
		if err := req.Meta.Set(protocol.ACPSetupKey, setup); err != nil {
			t.Fatal(err)
		}
		if _, err := r.wire.New(t.Context(), req); err == nil {
			t.Fatalf("accepted retired setup: %+v", setup)
		}
	}
	if list, err := r.wire.List(t.Context(), acp.ListSessionsRequest{}); err != nil || len(list.Sessions) != 0 {
		t.Fatalf("rejected setup left sessions: %+v, %v", list, err)
	}
}

func TestInterruptTask(t *testing.T) {
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return "ok" },
		func(f *agenttest.FakeRuntime) { f.TurnDelay = 2 * time.Second })
	r.addBot(t, "coder")
	ctx := context.Background()

	j, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Bot: "coder", Prompt: "write the README"})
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
	r.addBot(t, "coder")
	r.addBot(t, "reviewer")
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
	a := run(protocol.DispatchRequest{Bot: "coder", Project: "app", Prompt: "fix the bug"})
	b := run(protocol.DispatchRequest{Bot: "reviewer", Project: p.ID, Prompt: "review the fix"})
	c := run(protocol.DispatchRequest{Bot: "coder", Prompt: "draft a note"})
	if a.Project != "app" || a.ProjectID != p.ID || dirOf[a.ID] != dir || dirOf[b.ID] != dir {
		t.Fatalf("project tasks: %+v in %q, %+v in %q; want %q", a, dirOf[a.ID], b, dirOf[b.ID], dir)
	}
	if c.Project != "draft-a-note" || c.ProjectID == "" || dirOf[c.ID] != filepath.Join(r.home, "projects", "draft-a-note") {
		t.Fatalf("task without a project: %+v in %q", c, dirOf[c.ID])
	}
	d := run(protocol.DispatchRequest{Bot: "coder", Prompt: "draft a note"})
	e := run(protocol.DispatchRequest{Bot: "reviewer", Project: c.Project, Prompt: "review the note"})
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
	if _, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Bot: "coder", Project: "infra", Prompt: "x"}); err == nil ||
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

func TestBotInstructionsReachSession(t *testing.T) {
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return "ok" })
	ctx := context.Background()
	a, err := r.client.CreateBot(ctx, protocol.CreateBotRequest{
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
	if a, err = r.client.UpdateBot(ctx, "reviewer", protocol.UpdateBotRequest{Instructions: &edited}); err != nil || a.Instructions != edited {
		t.Fatalf("updated = %+v, %v", a, err)
	}
	as, err := r.client.Bots(ctx)
	if err != nil || len(as) != 1 || as[0].Instructions != edited {
		t.Fatalf("bots = %+v, %v", as, err)
	}

	j, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Bot: "reviewer", Prompt: "review the auth package"})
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
	var parentGot []string
	parentText := func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(parentGot, "\n")
	}
	r := newRig(t, func(r *rig, spec agent.SessionSpec, text string) string {
		if spec.Env["SOLAX_BOT"] == "coder" {
			return "worker did: " + text
		}
		mu.Lock()
		parentGot = append(parentGot, text)
		mu.Unlock()
		me := client.New(r.url, spec.Env["SOLAX_TOKEN"])
		if text == "fix auth" {
			if _, err := me.Dispatch(t.Context(), protocol.DispatchRequest{Bot: "coder", Prompt: "fix auth"}); err != nil {
				return "dispatch failed: " + err.Error()
			}
			return "sent to coder"
		}
		return "noted"
	}, func(f *agenttest.FakeRuntime) {
		f.Steer = true
		f.TurnDelay = 300 * time.Millisecond
	})
	r.addBot(t, "router")
	r.addBot(t, "coder")
	ctx := t.Context()

	parent, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Bot: "router", Prompt: "fix auth"})
	if err != nil {
		t.Fatal(err)
	}
	var task protocol.Task
	waitFor(t, "the delegated task runs", func() bool {
		ts, _ := r.client.Tasks(ctx, 10)
		for _, j := range ts {
			if j.ParentSessionID == protocol.PublicSessionID("task", parent.ID) && j.State == protocol.TaskRunning {
				task = j
				return true
			}
		}
		return false
	})
	if task.RequestedBy != "delegate" || task.TurnBy != "delegate" {
		t.Fatalf("task = %+v, want requested and owned by the delegate", task)
	}

	steered, err := r.client.Steer(ctx, task.ID, "use a 30s leeway")
	if err != nil || steered.TurnBy != "delegate" {
		t.Fatalf("steer = %+v, %v", steered, err)
	}
	waitFor(t, "worker receives the user's instruction and the parent note", func() bool {
		got := parentText()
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

	direct, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Bot: "coder", Prompt: "direct"})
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

func TestBotConcurrencyQueuesAndIsolatesBots(t *testing.T) {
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

	coder, err := r.client.CreateBot(ctx, protocol.CreateBotRequest{
		Machine: "mac", Name: "coder", Runtime: protocol.KindClaude, Description: "coder", MaxConcurrent: 1,
	})
	if err != nil || coder.MaxConcurrent != 1 {
		t.Fatalf("coder = %+v, %v; want MaxConcurrent=1", coder, err)
	}
	r.addBot(t, "reviewer")
	if ags, err := r.client.Bots(ctx); err != nil || len(ags) < 2 {
		t.Fatalf("Bots = %+v, %v", ags, err)
	} else {
		for _, a := range ags {
			if a.Name == "reviewer" && a.MaxConcurrent != 4 {
				t.Fatalf("reviewer default MaxConcurrent = %d, want 4", a.MaxConcurrent)
			}
		}
	}

	var coderIDs []string
	for _, p := range []string{"coder-1", "coder-2", "coder-3", "coder-4", "coder-5"} {
		j, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Bot: "coder", Prompt: p})
		if err != nil {
			t.Fatal(err)
		}
		coderIDs = append(coderIDs, j.ID)
	}
	rev, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Bot: "reviewer", Prompt: "review-1"})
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
	if updated, err := r.client.UpdateBot(ctx, "coder", protocol.UpdateBotRequest{MaxConcurrent: &two}); err != nil || updated.MaxConcurrent != 2 {
		t.Fatalf("UpdateBot = %+v, %v", updated, err)
	}
	mu.Lock()
	peak = 0
	mu.Unlock()
	var par []string
	for _, p := range []string{"coder-a", "coder-b", "coder-c"} {
		j, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Bot: "coder", Prompt: p})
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
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string {
		return "worker did: " + text
	}, func(f *agenttest.FakeRuntime) {
		f.Steer = true
		f.TurnDelay = 500 * time.Millisecond
	})
	r.addBot(t, "coder")
	ctx := context.Background()

	j, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Bot: "coder", Prompt: "initial work"})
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
	if len(ins) != 2 || ins[0].Text != "cancel me" || ins[0].State != protocol.InputQueued || ins[0].MessageID != ins[0].ID ||
		ins[1].Text != "promote me" || ins[1].State != protocol.InputQueued || ins[1].MessageID != ins[1].ID {
		t.Fatalf("queued task inputs = %+v, want 2 queued inputs with matching message IDs", ins)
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

	events, err := r.replay(ctx, acp.SessionID(protocol.PublicSessionID("task", j.ID)))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if m, ok := e.Update.(acp.SessionUpdateUserMessage); ok && string(m.MessageID) == ins[0].ID && !m.Content.IsNull() {
			t.Fatalf("withdrawn content retained: %+v", m)
		}
	}
}

func TestProjectSessionsQueueEvictAndResume(t *testing.T) {
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return "reply: " + text },
		func(f *agenttest.FakeRuntime) { f.TurnDelay = 600 * time.Millisecond })
	ctx := t.Context()
	bot, err := r.client.CreateBot(ctx, protocol.CreateBotRequest{
		Machine: "mac", Name: "coder", Runtime: protocol.KindClaude, MaxConcurrent: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.client.CreateProject(ctx, protocol.CreateProjectRequest{Name: "app", Machine: "mac", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	send := func(text string) protocol.Task {
		t.Helper()
		j, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Bot: bot.ID, Project: p.ID, Prompt: text})
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	waitReply := func(j protocol.Task, text string) {
		t.Helper()
		waitFor(t, "reply to "+text, func() bool {
			current, err := r.client.Task(ctx, j.ID)
			return err == nil && current.State == protocol.TaskDone && current.Result == "reply: "+text
		})
	}
	a := send("first")
	waitFor(t, "first session running", func() bool {
		current, err := r.client.Task(ctx, a.ID)
		return err == nil && current.State == protocol.TaskRunning
	})
	b := send("second")
	if current, err := r.client.Task(ctx, b.ID); err != nil || current.State != protocol.TaskQueued {
		t.Fatalf("second session should be queued while the first runs: %+v, %v", current, err)
	}
	waitReply(a, "first")
	waitReply(b, "second")
	if _, err := r.client.FollowUp(ctx, a.ID, "third"); err != nil {
		t.Fatal(err)
	}
	waitReply(a, "third")
	starts := r.fake.Starts()
	if len(starts) != 3 || starts[2].SessionID != a.SessionID || starts[2].Resume == nil || starts[2].Resume.NativeID != "native-"+a.SessionID {
		t.Fatalf("first session did not resume after eviction, got %d starts", len(starts))
	}
}

func TestArchivedChatsAreReadOnly(t *testing.T) {
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { return "unexpected" })
	ctx := t.Context()
	owner, err := model.Read.GetDefaultOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first := model.NewID(model.PrefixChat)
	run := model.NewID(model.PrefixWorkflow)
	now := time.Now().UTC().Truncate(time.Millisecond)
	if err := model.Atomic(ctx, func(tx *model.Queries) error {
		for i := range 101 {
			stamp := now.Add(time.Duration(i) * time.Millisecond)
			id := first
			if i != 0 {
				id = model.NewIDAt(model.PrefixChat, stamp)
			}
			if err := tx.CreateChat(ctx, model.CreateChatParams{
				ID: id, OwnerID: owner, Title: "Archive", CreatedAt: stamp, UpdatedAt: stamp,
			}); err != nil {
				return err
			}
		}
		if err := tx.SaveWorkflow(ctx, model.SaveWorkflowParams{
			ID: run, OwnerID: owner, RequestedBy: model.AuthorSuper, ChatID: first, ParentSessionID: protocol.PublicSessionID("chat", first),
			State: model.WorkflowPending, Source: `export async function run(){return "archived"}`, ArgsJSON: "null", MetaJSON: "{}",
			CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			return err
		}
		_, err := tx.AppendMessage(ctx, model.Message{
			ID: model.NewID(model.PrefixMessage), OwnerID: owner, ChatID: first, AuthorKind: model.AuthorHuman,
			Kind: model.MessageChat, Text: "A saved message", CreatedAt: now,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	page, err := r.wire.List(ctx, acp.ListSessionsRequest{})
	if err != nil || len(page.Sessions) != 100 || page.NextCursor == nil {
		t.Fatalf("recent chats = %d, %v", len(page.Sessions), err)
	}
	last, err := r.wire.List(ctx, acp.ListSessionsRequest{Cursor: page.NextCursor})
	id := acp.SessionID(protocol.PublicSessionID("chat", first))
	if err != nil || len(last.Sessions) != 1 || last.Sessions[0].SessionID != id || last.NextCursor != nil {
		t.Fatalf("last page = %+v, %v", last, err)
	}
	obj, ok, err := last.Sessions[0].Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
	if err != nil || !ok || !obj.ReadOnly || obj.Default {
		t.Fatalf("archive metadata = %+v, %v", obj, err)
	}
	var replay desktopLog
	wire := desktopClient(t, r, client.ACPHandlers{Update: replay.add})
	if _, err := wire.Resume(ctx, acp.ResumeSessionRequest{SessionID: id, Cwd: "/", ReplayFrom: acp.ReplayFromStart{}}); err != nil {
		t.Fatal(err)
	}
	child, err := wire.Status(ctx, acp.SessionID(protocol.PublicSessionID("workflow", run)))
	if err != nil {
		t.Fatal(err)
	}
	link, ok, err := child.Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
	if err != nil || !ok || !link.ReadOnly || link.ParentID != string(id) {
		t.Fatalf("archived workflow metadata = %+v, %v", link, err)
	}
	if _, err := wire.Prompt(ctx, desktopPrompt(id, "continue", "write")); err == nil {
		t.Fatal("accepted a prompt on an archived chat")
	}
	if _, err := wire.SetTitle(ctx, id, "Renamed"); err == nil {
		t.Fatal("renamed an archived chat")
	}
	if _, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{SessionID: id, ConfigID: "model", Value: "other"}); err == nil {
		t.Fatal("configured an archived chat")
	}
	if _, err := r.client.ApproveWorkflow(ctx, run, protocol.ApproveWorkflowRequest{}); err == nil {
		t.Fatal("approved an archived workflow")
	}
	if len(r.fake.Starts()) != 0 {
		t.Fatal("opened a runtime for an archived chat")
	}
	for _, e := range replay.snapshot() {
		if m, ok := e.Update.(acp.SessionUpdateUserMessage); ok && e.SessionID == id && protocol.Text(m.Content.Or(nil)) == "A saved message" {
			return
		}
	}
	t.Fatal("archive replay did not contain the stored message")
}

func TestDaemonReconnectKeepsOpenSession(t *testing.T) {
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return text })
	r.addBot(t, "coder")
	ctx := t.Context()
	machines, err := r.client.Machines(ctx)
	if err != nil || len(machines) != 1 {
		t.Fatalf("machines = %v, %v", machines, err)
	}
	id := machines[0].ID
	task, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Bot: "coder", Prompt: "first"})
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
