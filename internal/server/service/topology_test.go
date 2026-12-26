package service_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/daemon/conn"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/hub"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acprpc"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time      { return c.t }
func (c *fakeClock) add(d time.Duration) { c.t = c.t.Add(d) }

type env struct {
	path   string
	store  *model.Store
	auth   *auth.Auth
	hub    *hub.Hub
	hubSrv *httptest.Server
	svc    *service.Service
	clock  *fakeClock
	owner  model.Owner
	human  model.Actor

	mu     sync.Mutex
	tokens map[string]string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "solax.db")
	store, err := model.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	clk := &fakeClock{t: time.Date(2026, 11, 13, 9, 0, 0, 0, time.UTC)}
	a := auth.New(store, []byte("test-secret"))
	h := hub.New(a, nil)
	svc := service.New(store, a, h)
	svc.SetClock(clk.now)
	h.SetCallbacks(hub.Callbacks{
		Connected:       svc.MachineConnected,
		Disconnected:    svc.MachineDisconnected,
		Heartbeat:       svc.Heartbeat,
		SessionEvent:    svc.SessionEvent,
		RuntimesChanged: svc.RuntimesChanged,
	})
	e := &env{path: path, store: store, auth: a, hub: h, svc: svc, clock: clk, tokens: map[string]string{}}
	t.Cleanup(func() {
		if e.hubSrv != nil {
			e.hubSrv.Close()
		}
		e.hub.Close()
		e.store.Close()
	})
	if e.owner, err = svc.InitOwner(ctx); err != nil {
		t.Fatal(err)
	}
	e.human = model.Actor{Kind: model.AuthorHuman, ID: "cli_1", OwnerID: e.owner.ID}
	return e
}

func (e *env) restart(t *testing.T) {
	t.Helper()
	hooks := e.svc.Hooks()
	is(t, e.store.Close(), nil)
	store, err := model.Open(t.Context(), e.path)
	is(t, err, nil)
	e.store = store
	e.auth = auth.New(store, []byte("test-secret"))
	e.svc = service.New(store, e.auth, e.hub)
	e.svc.SetClock(e.clock.now)
	e.svc.SetHooks(hooks)
	e.hub.SetCallbacks(hub.Callbacks{
		Connected:       e.svc.MachineConnected,
		Disconnected:    e.svc.MachineDisconnected,
		Heartbeat:       e.svc.Heartbeat,
		SessionEvent:    e.svc.SessionEvent,
		RuntimesChanged: e.svc.RuntimesChanged,
	})
}

func (e *env) withHooks(t *testing.T, edit func(*service.Hooks)) {
	t.Helper()
	prev := e.svc.Hooks()
	next := prev
	edit(&next)
	e.svc.SetHooks(next)
	t.Cleanup(func() { e.svc.SetHooks(prev) })
}

func (e *env) connect(t *testing.T, m model.Machine, info protocol.MachineInfo, handle conn.Handler) {
	t.Helper()
	e.mu.Lock()
	tok := e.tokens[m.ID]
	if e.hubSrv == nil {
		e.hubSrv = httptest.NewServer(e.hub)
	}
	url := e.hubSrv.URL
	e.mu.Unlock()
	if tok == "" {
		t.Fatalf("no machine token recorded for %s", m.ID)
	}
	if info.MachineID == "" {
		info.MachineID = m.ID
	}
	if handle == nil {
		handle = defaultDaemonHandler
	}
	wrapped := func(ctx context.Context, msg acprpc.Message, emit func(acp.UpdateSessionNotification) error) (any, *acprpc.Error) {
		if msg.Method == acp.AgentMethodsSessionList {
			return acp.ListSessionsResponse{}, nil
		}
		return handle(ctx, msg, emit)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := conn.New(url, tok, func(context.Context) protocol.MachineInfo { return info }, nil)
	done := make(chan error, 1)
	go func() {
		done <- c.Run(ctx, wrapped)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if e.hub.Online(m.ID) {
			if cur, err := e.store.Read.GetMachine(context.Background(), m.ID); err == nil && cur.Online {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("machine %s did not connect to hub", m.ID)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func defaultDaemonHandler(_ context.Context, msg acprpc.Message, _ func(acp.UpdateSessionNotification) error) (any, *acprpc.Error) {
	switch msg.Method {
	case acp.AgentMethodsSessionClose:
		return acp.CloseSessionResponse{}, nil
	default:
		return nil, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unknown method"}
	}
}

func machineToken(c byte) string { return auth.PrefixMachine + strings.Repeat(string(c), 40) }
func hash(c byte) string         { return auth.Hash(machineToken(c)) }

type botDef struct {
	Name    string
	Runtime protocol.Kind
}

func (e *env) machine(t *testing.T, name string, h byte, bots ...botDef) model.Machine {
	t.Helper()
	ctx := context.Background()
	tok := machineToken(h)
	m, err := e.svc.RegisterMachine(ctx, e.human, name, auth.Hash(tok))
	if err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.tokens[m.ID] = tok
	e.mu.Unlock()
	if err := e.svc.MachineConnected(ctx, m.ID, protocol.MachineInfo{MachineID: m.ID}); err != nil {
		t.Fatal(err)
	}
	for _, a := range bots {
		_, err := e.svc.CreateBot(ctx, e.human, service.BotSpec{
			Machine: m.ID, Name: a.Name, Runtime: a.Runtime,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func (e *env) dispatchTask(ctx context.Context, actor model.Actor, bot, project, prompt string) (model.Task, error) {
	id, err := e.svc.NewACPSession(ctx, actor, protocol.ACPSetup{Kind: "task", Bot: bot, Project: project})
	if err != nil {
		return model.Task{}, err
	}
	if _, err := e.svc.PromptACP(ctx, actor, service.ACPPrompt{SessionID: id, Text: prompt}); err != nil {
		return model.Task{}, err
	}
	s, err := e.store.Read.GetPublicSession(ctx, actor.OwnerID, id)
	if err != nil {
		return model.Task{}, err
	}
	return e.svc.Task(ctx, actor, s.ObjectID)
}

func (e *env) promptTask(ctx context.Context, actor model.Actor, id, text string, mode protocol.InputMode) (string, error) {
	return e.svc.PromptACP(ctx, actor, service.ACPPrompt{SessionID: protocol.PublicSessionID("task", id), Text: text, Mode: mode})
}

func is(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}

func TestInitOwnerOnce(t *testing.T) {
	e := newEnv(t)
	_, err := e.svc.InitOwner(context.Background())
	is(t, err, errs.ErrConflict)
}

func TestEnrollApproveRevoke(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	m, err := e.svc.EnrollMachine(ctx, "pi5", hash('a'))
	if err != nil {
		t.Fatal(err)
	}
	if m.State != model.MachinePending || len(m.PairCode) != 9 || m.OwnerID != e.owner.ID {
		t.Fatalf("enrolled = %+v", m)
	}
	again, err := e.svc.EnrollMachine(ctx, "pi5", hash('a'))
	if err != nil || again.ID != m.ID || again.PairCode != m.PairCode {
		t.Fatalf("retry = %+v, %v", again, err)
	}

	delegate := model.Actor{Kind: model.AuthorDelegate, ID: "bot_s", OwnerID: e.owner.ID}
	_, err = e.svc.ApproveMachine(ctx, delegate, m.PairCode)
	is(t, err, errs.ErrForbidden)
	loose := strings.ToLower(strings.ReplaceAll(m.PairCode, "-", ""))
	approved, err := e.svc.ApproveMachine(ctx, e.human, loose)
	if err != nil || approved.State != model.MachineApproved || approved.PairCode != "" {
		t.Fatalf("approve = %+v, %v", approved, err)
	}
	_, err = e.svc.ApproveMachine(ctx, e.human, m.PairCode)
	is(t, err, errs.ErrNotFound)

	e.mu.Lock()
	e.tokens[m.ID] = machineToken('a')
	e.mu.Unlock()
	e.connect(t, approved, protocol.MachineInfo{MachineID: m.ID}, nil)

	stranger := model.Actor{Kind: model.AuthorHuman, ID: "cli_x", OwnerID: "own_other"}
	is(t, e.svc.RevokeMachine(ctx, stranger, m.ID), errs.ErrNotFound)

	if err := e.svc.RevokeMachine(ctx, e.human, m.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for e.hub.Online(m.ID) {
		if time.Now().After(deadline) {
			t.Fatalf("machine %s stayed online after revoke", m.ID)
		}
		time.Sleep(5 * time.Millisecond)
	}
	back, err := e.svc.EnrollMachine(ctx, "pi5", hash('a'))
	if err != nil || back.State != model.MachineRevoked {
		t.Fatalf("re-enroll after revoke = %+v, %v", back, err)
	}
	is(t, e.svc.MachineConnected(ctx, m.ID, protocol.MachineInfo{}), errs.ErrForbidden)
}

func TestPairCodeExpires(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	m, err := e.svc.EnrollMachine(ctx, "pi5", hash('a'))
	if err != nil {
		t.Fatal(err)
	}
	e.clock.add(model.PairTTL + time.Second)
	_, err = e.svc.ApproveMachine(ctx, e.human, m.PairCode)
	is(t, err, errs.ErrNotFound)
	fresh, err := e.svc.EnrollMachine(ctx, "pi5", hash('a'))
	if err != nil || fresh.PairCode == m.PairCode || fresh.ID != m.ID {
		t.Fatalf("fresh code = %+v, %v", fresh, err)
	}
	if _, err := e.svc.ApproveMachine(ctx, e.human, fresh.PairCode); err != nil {
		t.Fatal(err)
	}
}

func TestEnrollBeforeInit(t *testing.T) {
	store, err := model.Open(context.Background(), filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	svc := service.New(store, nil, nil)
	_, err = svc.EnrollMachine(context.Background(), "m", hash('a'))
	is(t, err, errs.ErrUnavailable)
}

func TestMachineConnectedStoresRuntimes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	m := e.machine(t, "mac", 'a',
		botDef{Name: "backend", Runtime: protocol.KindClaude},
		botDef{Name: "super", Runtime: protocol.KindPi})
	err := e.svc.MachineConnected(ctx, m.ID, protocol.MachineInfo{Runtimes: []protocol.RuntimeProbe{
		{Kind: protocol.KindClaude, OK: true, Version: "2.1"}, {Kind: protocol.KindPi, OK: false, Problem: "not found"}}})
	if err != nil {
		t.Fatal(err)
	}
	bots, err := e.svc.Bots(ctx, e.human)
	if err != nil || len(bots) != 2 {
		t.Fatalf("bots = %+v, %v", bots, err)
	}
	online := map[string]bool{}
	for _, a := range bots {
		online[a.Name] = a.Online
	}
	if !online["backend"] || online["super"] {
		t.Fatalf("online = %v, want backend only", online)
	}
	other, err := e.svc.RegisterMachine(ctx, e.human, "linux", hash('b'))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.svc.CreateBot(ctx, e.human, service.BotSpec{Machine: "linux", Name: "backend", Runtime: protocol.KindCodex}); err != nil {
		t.Fatal(err)
	}
	machines, _ := e.svc.Machines(ctx, e.human)
	if len(machines) != 2 || other.Online {
		t.Fatalf("machines = %+v", machines)
	}
	if mac := machines[1]; mac.Name != "mac" || !mac.Online {
		t.Fatalf("machines = %+v", machines)
	}
	if err := e.svc.MachineDisconnected(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	machines, _ = e.svc.Machines(ctx, e.human)
	if machines[0].Online {
		t.Fatal("still online after disconnect")
	}
}

func TestBotNames(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.machine(t, "mac", 'a')
	add := func(name string) (model.Bot, error) {
		return e.svc.CreateBot(ctx, e.human, service.BotSpec{Machine: "mac", Name: name, Runtime: protocol.KindClaude})
	}
	for _, name := range []string{"", "  \t ", "bad\x00name", "bad\nname", "bad\x7fname", "\xff"} {
		if _, err := add(name); !errors.Is(err, errs.ErrInvalid) {
			t.Errorf("create %q: %v", name, err)
		}
	}
	for _, name := range []string{"Go Reviewer", "go reviewer", "架构师 🦀", "42_Fix+Test", strings.Repeat("x", 64)} {
		ag, err := add("  " + name + "　")
		if err != nil || ag.Name != name {
			t.Fatalf("create %q: got %q, %v", name, ag.Name, err)
		}
		task, err := e.dispatchTask(ctx, e.human, "@"+name, "", "review")
		if err != nil || string(task.BotID) != ag.ID {
			t.Fatalf("dispatch to %q: got %q, %v", name, task.BotID, err)
		}
	}
	literal, err := add("@Go Reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if task, err := e.dispatchTask(ctx, e.human, literal.Name, "", "review"); err != nil || string(task.BotID) != literal.ID {
		t.Fatalf("literal @ name: got %q, %v", task.BotID, err)
	}
	if _, err := add(literal.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := e.svc.UpdateBot(ctx, e.human, literal.ID, service.BotPatch{}); err != nil || got.ID != literal.ID {
		t.Fatalf("ID must take priority over a name: got %q, %v", got.ID, err)
	}
	if err := e.svc.DeleteBot(ctx, e.human, literal.ID); err != nil {
		t.Fatal(err)
	}
	is(t, e.svc.DeleteBot(ctx, e.human, literal.ID), errs.ErrNotFound)
}

func TestBotNamesPerMachine(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	mac := e.machine(t, "mac", 'a')
	linux := e.machine(t, "linux", 'b')
	const name = "Go 助手 🦀"
	add := func(machine string) model.Bot {
		t.Helper()
		ag, err := e.svc.CreateBot(ctx, e.human, service.BotSpec{Machine: machine, Name: name, Runtime: protocol.KindClaude})
		if err != nil {
			t.Fatal(err)
		}
		return ag
	}
	first, second := add(mac.ID), add(linux.ID)
	_, err := e.svc.CreateBot(ctx, e.human, service.BotSpec{Machine: mac.Name, Name: " " + name, Runtime: protocol.KindCodex})
	is(t, err, errs.ErrConflict)
	_, err = e.dispatchTask(ctx, e.human, name, "", "check")
	is(t, err, errs.ErrInvalid)
	for _, part := range []string{mac.Name, linux.Name, first.ID, second.ID} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("missing %q in %v", part, err)
		}
	}
	_, err = e.svc.UpdateBot(ctx, e.human, name, service.BotPatch{})
	is(t, err, errs.ErrInvalid)
	is(t, e.svc.DeleteBot(ctx, e.human, "@"+name), errs.ErrInvalid)
	for _, ag := range []model.Bot{first, second} {
		task, err := e.dispatchTask(ctx, e.human, ag.ID, "", "check")
		if err != nil || string(task.BotID) != ag.ID {
			t.Fatalf("dispatch to %s: got %q, %v", ag.ID, task.BotID, err)
		}
	}
	if err := e.svc.DeleteBot(ctx, e.human, first.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := e.svc.UpdateBot(ctx, e.human, name, service.BotPatch{}); err != nil || got.ID != second.ID {
		t.Fatalf("remaining bot: got %q, %v", got.ID, err)
	}
	add(mac.ID)
}

func TestCreateBotRuntimes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	m, err := e.svc.RegisterMachine(ctx, e.human, "mac", hash('a'))
	if err != nil {
		t.Fatal(err)
	}
	add := func(name string, k protocol.Kind) error {
		_, err := e.svc.CreateBot(ctx, e.human, service.BotSpec{Machine: "mac", Name: name, Runtime: k})
		return err
	}
	if err := add("cc", protocol.KindClaude); err != nil {
		t.Fatalf("claude before any report: %v", err)
	}
	is(t, add("fork", "mycc"), errs.ErrInvalid)
	is(t, add("bad", "My CC"), errs.ErrInvalid)
	err = e.svc.MachineConnected(ctx, m.ID, protocol.MachineInfo{Runtimes: []protocol.RuntimeProbe{{Kind: "mycc", OK: true}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := add("fork", "mycc"); err != nil {
		t.Fatalf("mycc after the report: %v", err)
	}
}
func TestOnlyUserCreatesBots(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	m := e.machine(t, "mac", 'a', botDef{Name: "router", Runtime: protocol.KindPi})
	remote := e.machine(t, "linux", 'b')
	ags, _ := e.svc.Bots(ctx, e.human)
	delegate := model.Actor{Kind: model.AuthorDelegate, ID: ags[0].ID, OwnerID: e.owner.ID}

	ag, err := e.svc.CreateBot(ctx, e.human, service.BotSpec{Machine: "mac", Name: "tester", Runtime: protocol.KindClaude,
		Description: "Writes Go tests", Instructions: "Use table tests."})
	if err != nil {
		t.Fatal(err)
	}
	if ag.MachineID != m.ID || ag.Instructions != "Use table tests." || ag.MaxConcurrent != service.DefaultMaxConcurrent {
		t.Fatalf("bot = %+v, want a worker on mac with default concurrency", ag)
	}
	remoteAg, err := e.svc.CreateBot(ctx, e.human, service.BotSpec{
		Machine: "linux", Name: "linux-coder", Runtime: protocol.KindCodex, Model: "gpt-5.3-codex", Effort: "high",
		Description: "Builds Linux services", Instructions: "Run go test.", MaxConcurrent: 2,
	})
	if err != nil {
		t.Fatalf("create bot on another machine: %v", err)
	}
	if remoteAg.MachineID != remote.ID || remoteAg.Model != "gpt-5.3-codex" || remoteAg.Effort != "high" || remoteAg.MaxConcurrent != 2 {
		t.Fatalf("remote bot = %+v, want worker on linux with model, effort and max_concurrent", remoteAg)
	}
	_, err = e.svc.CreateBot(ctx, delegate, service.BotSpec{Machine: "mac", Name: "router2", Runtime: protocol.KindPi})
	is(t, err, errs.ErrForbidden)
	desc := "x"
	_, err = e.svc.UpdateBot(ctx, delegate, "tester", service.BotPatch{Description: &desc})
	is(t, err, errs.ErrForbidden)
	is(t, e.svc.DeleteBot(ctx, delegate, "tester"), errs.ErrForbidden)

	workflow := model.Actor{Kind: model.AuthorWorkflow, ID: "wfl_1", OwnerID: e.owner.ID}
	worker := model.Actor{Kind: model.AuthorAgent, ID: ag.ID, OwnerID: e.owner.ID}
	for _, a := range []model.Actor{workflow, worker} {
		_, err = e.svc.CreateBot(ctx, a, service.BotSpec{Machine: "mac", Name: "other", Runtime: protocol.KindClaude})
		is(t, err, errs.ErrForbidden)
	}
	if ags, _ := e.svc.Bots(ctx, e.human); len(ags) != 3 {
		t.Fatalf("bots = %+v, want 3 bots", ags)
	}
}

func TestScopesAndRecall(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	m := e.machine(t, "mac", 'a',
		botDef{Name: "backend", Runtime: protocol.KindClaude},
		botDef{Name: "router", Runtime: protocol.KindPi})
	views, err := e.svc.Bots(ctx, e.human)
	if err != nil || len(views) != 2 {
		t.Fatalf("bots = %+v, %v", views, err)
	}
	var backend service.BotView
	for _, v := range views {
		if v.Name == "backend" {
			backend = v
		}
	}

	worker := model.Actor{Kind: model.AuthorAgent, ID: backend.ID, OwnerID: e.owner.ID}
	_, err = e.svc.Machines(ctx, worker)
	is(t, err, errs.ErrForbidden)
	_, err = e.dispatchTask(ctx, worker, "backend", "", "x")
	is(t, err, errs.ErrForbidden)
	_, err = e.svc.Tasks(ctx, worker, 0)
	is(t, err, errs.ErrForbidden)
	_, err = e.svc.Recall(ctx, worker, "machine", m.ID)
	is(t, err, errs.ErrForbidden)
	_, err = e.svc.Bots(ctx, model.Actor{})
	is(t, err, errs.ErrForbidden)

	stranger := model.Actor{Kind: model.AuthorHuman, OwnerID: "own_other"}
	_, err = e.svc.Recall(ctx, stranger, "machine", m.ID)
	is(t, err, errs.ErrNotFound)

	obj, err := e.svc.Recall(ctx, e.human, "bot", backend.ID)
	if err != nil || obj.Type != "bot" || !strings.Contains(obj.Summary, "backend@mac") || obj.Links["machine"] != m.ID {
		t.Fatalf("recall bot = %+v, %v", obj, err)
	}
	obj, err = e.svc.Recall(ctx, e.human, "machine", m.ID)
	if err != nil || obj.Type != "machine" {
		t.Fatalf("recall machine = %+v, %v", obj, err)
	}
	_, err = e.svc.Recall(ctx, e.human, "bot", "zzz_1")
	is(t, err, errs.ErrNotFound)

	project := model.Project{ID: backend.ID, OwnerID: e.owner.ID, Name: "shared-id",
		Kind: model.SourceLocal, MachineID: m.ID, Path: "/src"}
	if err := e.store.Atomic(ctx, func(tx *model.Queries) error {
		return tx.SaveProject(ctx, model.SaveProjectParams(project))
	}); err != nil {
		t.Fatal(err)
	}
	obj, err = e.svc.Recall(ctx, e.human, "project", backend.ID)
	if err != nil || obj.Type != "project" || !strings.Contains(obj.Summary, project.Name) {
		t.Fatalf("recall project with the same ID as a bot = %+v, %v", obj, err)
	}
	_, err = e.svc.Recall(ctx, stranger, "project", project.ID)
	is(t, err, errs.ErrNotFound)
}

func TestSessionCommandsDecideCommandText(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mac := e.machine(t, "mac", 'a', botDef{Name: "router", Runtime: protocol.KindClaude})
	hello := protocol.MachineInfo{Runtimes: []protocol.RuntimeProbe{{Kind: protocol.KindClaude, OK: true, Commands: []command.Command{{Name: "compact"}}}}}
	e.connect(t, mac, hello, nil)
	next := func() service.Delivery {
		t.Helper()
		ds, err := e.svc.PendingDeliveries(ctx)
		if err != nil || len(ds) != 1 {
			t.Fatalf("deliveries = %+v, %v", ds, err)
		}
		if ok, err := e.svc.Claim(ctx, ds[0]); !ok || err != nil {
			t.Fatalf("Claim = %v, %v", ok, err)
		}
		if _, err := e.svc.Delivered(ctx, ds[0]); err != nil {
			t.Fatal(err)
		}
		return ds[0]
	}
	root, err := e.dispatchTask(ctx, e.human, "router", "", "hi")
	is(t, err, nil)
	say := func(texts ...string) {
		t.Helper()
		for _, text := range texts {
			e.clock.add(time.Millisecond)
			if _, err := e.promptTask(ctx, e.human, root.ID, text, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	sid := next().SessionID
	updated := protocol.NewEvent("", command.Update([]command.Command{{Name: "compact"}, {Name: "review", Source: command.SourceSkill}}))
	updated.SessionID, updated.Seq = acp.SessionID(sid), 1
	if err := e.svc.SessionEvent(ctx, mac.ID, updated); err != nil {
		t.Fatal(err)
	}
	say("first", "/review the diff", "/tmp is full")
	if d := next(); d.Input.Text() != "first" {
		t.Fatalf("first batch = %q, want only the text before the skill", d.Input.Text())
	}
	if d := next(); d.Input.Text() != "/review the diff" {
		t.Fatalf("second batch = %q, want the skill alone", d.Input.Text())
	}
	if d := next(); d.Input.Text() != "/tmp is full" {
		t.Fatalf("third batch = %q, want the plain slash text", d.Input.Text())
	}
}

func TestSessionRoleFollowsTheRequester(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	m := e.machine(t, "mac", 'a',
		botDef{Name: "router", Runtime: protocol.KindClaude},
		botDef{Name: "coder", Runtime: protocol.KindClaude})
	e.connect(t, m, protocol.MachineInfo{}, nil)
	project, err := e.svc.CreateProject(ctx, e.human, service.ProjectSpec{Name: "app", Machine: m.ID, Path: "/app"})
	is(t, err, nil)
	root, err := e.dispatchTask(ctx, e.human, "router", project.ID, "start")
	is(t, err, nil)
	delegate := model.Actor{Kind: model.AuthorDelegate, ID: string(root.BotID), OwnerID: e.owner.ID, SessionID: root.SessionID, TaskID: root.ID}
	child, err := e.dispatchTask(ctx, delegate, "coder", project.ID, "review")
	is(t, err, nil)
	direct, err := e.dispatchTask(ctx, e.human, "coder", project.ID, "edit")
	is(t, err, nil)

	deliveries, err := e.svc.PendingDeliveries(ctx)
	is(t, err, nil)
	roles := map[string]protocol.SessionRole{}
	for _, d := range deliveries {
		if d.Ensure == nil || d.Ensure.Workspace.Path != project.Path {
			t.Fatalf("unexpected workspace for session %s", d.SessionID)
		}
		roles[d.SessionID] = d.Ensure.Role
	}
	if roles[direct.SessionID] != protocol.RoleInteractive || roles[child.SessionID] != protocol.RoleWorker {
		t.Fatalf("unexpected roles for a parent and child: %v", roles)
	}
}

func TestSuperOnlyCommandsRejectedAtSubmit(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mac := e.machine(t, "mac", 'a', botDef{Name: "coder", Runtime: protocol.KindClaude}, botDef{Name: "router", Runtime: protocol.KindClaude})
	cmds := []command.Command{
		{Name: "clear", Aliases: []string{"reset", "new"}, Scope: command.ScopeSuper},
		{Name: "compact"},
		{Name: "vim", Unsupported: command.UnsupportedTerminal},
	}
	hello := protocol.MachineInfo{Runtimes: []protocol.RuntimeProbe{{Kind: protocol.KindClaude, OK: true, Commands: cmds}}}
	e.connect(t, mac, hello, nil)

	for _, bot := range []string{"coder", "router"} {
		_, err := e.dispatchTask(ctx, e.human, bot, "", "/clear the history")
		is(t, err, errs.ErrForbidden)
	}
	_, err := e.dispatchTask(ctx, e.human, "coder", "", "/vim")
	is(t, err, errs.ErrInvalid)
	_, err = e.dispatchTask(ctx, e.human, "router", "", "/VIM")
	is(t, err, errs.ErrInvalid)
	j, err := e.dispatchTask(ctx, e.human, "coder", "", "fix the login bug")
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.promptTask(ctx, e.human, j.ID, "/RESET", protocol.ModeFollowUp)
	is(t, err, errs.ErrForbidden)
	_, err = e.promptTask(ctx, e.human, j.ID, "/vim", protocol.ModeFollowUp)
	is(t, err, errs.ErrInvalid)
	for _, text := range []string{"/compact keep the tests", "/etc/hosts has a clear typo", "please /clear the cache"} {
		if _, err := e.promptTask(ctx, e.human, j.ID, text, protocol.ModeFollowUp); err != nil {
			t.Fatalf("follow-up %q: %v", text, err)
		}
	}
}

func TestLostAckRetriesSameBatch(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mac := e.machine(t, "mac", 'a', botDef{Name: "router", Runtime: protocol.KindClaude})
	hello := protocol.MachineInfo{Runtimes: []protocol.RuntimeProbe{{Kind: protocol.KindClaude, OK: true}}}
	e.connect(t, mac, hello, nil)
	root, err := e.dispatchTask(ctx, e.human, "router", "", "first")
	is(t, err, nil)
	send := func(text string) {
		t.Helper()
		e.clock.add(time.Second)
		if _, err := e.promptTask(ctx, e.human, root.ID, text, ""); err != nil {
			t.Fatal(err)
		}
	}
	plan := func() service.Delivery {
		t.Helper()
		ds, err := e.svc.PendingDeliveries(ctx)
		if err != nil || len(ds) != 1 {
			t.Fatalf("deliveries = %+v, %v", ds, err)
		}
		return ds[0]
	}
	claim := func(d service.Delivery, want bool) {
		t.Helper()
		if ok, err := e.svc.Claim(ctx, d); err != nil || ok != want {
			t.Fatalf("Claim(%s) = %v, %v; want %v", d.Input.Ref(), ok, err, want)
		}
	}

	first := plan()
	claim(first, true)
	send("second")
	retry := plan()
	if retry.Input.Ref() != first.Input.Ref() || !slices.Equal(retry.InputIDs, first.InputIDs) || retry.Input.Text() != first.Input.Text() {
		t.Fatalf("retry = %+v, want the first batch %+v again", retry, first)
	}
	claim(retry, true)
	if _, err := e.svc.Delivered(ctx, retry); err != nil {
		t.Fatal(err)
	}
	claim(retry, false)
	next := plan()
	if next.Input.Ref() == first.Input.Ref() || !strings.Contains(next.Input.Text(), "second") || strings.Contains(next.Input.Text(), "first") {
		t.Fatalf("next = %+v, want only the second input", next)
	}
	claim(next, true)
	if _, err := e.svc.Delivered(ctx, next); err != nil {
		t.Fatal(err)
	}

	send("third")
	send("fourth")
	both := plan()
	if len(both.InputIDs) != 2 {
		t.Fatalf("plan = %+v, want third and fourth together", both)
	}
	if err := e.store.Atomic(ctx, func(tx *model.Queries) error {
		if _, err := tx.ClaimInputs(ctx, both.InputIDs[0], both.InputIDs[:1]); err != nil {
			return err
		}
		_, err := tx.MarkClaimSent(ctx, both.InputIDs[0], both.InputIDs[:1])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	claim(both, false)
	last := plan()
	if !slices.Equal(last.InputIDs, both.InputIDs[1:]) {
		t.Fatalf("after a stale claim: plan = %+v, want only fourth", last)
	}
	claim(last, true)
}

func TestBotMaxConcurrent(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mac := e.machine(t, "mac", 'a')
	e.connect(t, mac, protocol.MachineInfo{}, nil)

	ag, err := e.svc.CreateBot(ctx, e.human, service.BotSpec{Machine: "mac", Name: "coder", Runtime: protocol.KindClaude})
	if err != nil || ag.MaxConcurrent != 4 {
		t.Fatalf("default MaxConcurrent = %d, %v; want 4", ag.MaxConcurrent, err)
	}
	_, err = e.svc.CreateBot(ctx, e.human, service.BotSpec{Machine: "mac", Name: "bad", Runtime: protocol.KindClaude, MaxConcurrent: -1})
	is(t, err, errs.ErrInvalid)
	zero := 0
	_, err = e.svc.UpdateBot(ctx, e.human, "coder", service.BotPatch{MaxConcurrent: &zero})
	is(t, err, errs.ErrInvalid)

	three := 3
	ag, err = e.svc.UpdateBot(ctx, e.human, "coder", service.BotPatch{MaxConcurrent: &three})
	if err != nil || ag.MaxConcurrent != 3 {
		t.Fatalf("updated MaxConcurrent = %d, %v; want 3", ag.MaxConcurrent, err)
	}
	if _, err := e.dispatchTask(ctx, e.human, "coder", "", "build it"); err != nil {
		t.Fatal(err)
	}
	ds, err := e.svc.PendingDeliveries(ctx)
	if err != nil || len(ds) != 1 || ds[0].Ensure == nil || ds[0].Ensure.MaxConcurrent != 3 {
		t.Fatalf("deliveries = %+v, %v; want Ensure.MaxConcurrent=3", ds, err)
	}
}

func TestBotEffort(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mac := e.machine(t, "mac", 'a')
	e.connect(t, mac, protocol.MachineInfo{}, nil)

	ag, err := e.svc.CreateBot(ctx, e.human, service.BotSpec{
		Machine: "mac", Name: "coder", Runtime: protocol.KindClaude, Model: "claude-sonnet-4-6", Effort: "high",
	})
	if err != nil || ag.Effort != "high" || ag.Model != "claude-sonnet-4-6" {
		t.Fatalf("bot = %+v, %v; want effort=high", ag, err)
	}
	if _, err := e.dispatchTask(ctx, e.human, "coder", "", "work"); err != nil {
		t.Fatal(err)
	}
	ds, err := e.svc.PendingDeliveries(ctx)
	if err != nil || len(ds) != 1 || ds[0].Ensure == nil || ds[0].Ensure.Effort != "high" {
		t.Fatalf("deliveries = %+v, %v; want Ensure.Effort=high", ds, err)
	}
	maxEffort := "max"
	ag, err = e.svc.UpdateBot(ctx, e.human, "coder", service.BotPatch{Effort: &maxEffort})
	if err != nil || ag.Effort != "max" {
		t.Fatalf("updated effort = %q, %v; want max", ag.Effort, err)
	}
	empty := ""
	ag, err = e.svc.UpdateBot(ctx, e.human, "coder", service.BotPatch{Effort: &empty})
	if err != nil || ag.Effort != "" {
		t.Fatalf("cleared effort = %q, %v; want empty", ag.Effort, err)
	}
}

func TestProjectStagesFollowUpBeforeTurnStarts(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mac := e.machine(t, "mac", 'a')
	e.connect(t, mac, protocol.MachineInfo{}, nil)
	_, err := e.svc.CreateBot(ctx, e.human, service.BotSpec{Machine: "mac", Name: "solax", Runtime: protocol.KindPi})
	is(t, err, nil)
	root, err := e.dispatchTask(ctx, e.human, "solax", "", "first")
	is(t, err, nil)
	second, err := e.promptTask(ctx, e.human, root.ID, "second", "")
	is(t, err, nil)

	ds, err := e.svc.PendingDeliveries(ctx)
	if err != nil || len(ds) != 1 {
		t.Fatalf("deliveries = %+v, %v; want 1", ds, err)
	}
	if len(ds[0].InputIDs) != 1 || ds[0].Input.Text() != "first" {
		t.Fatalf("first delivery = %+v, want only 'first'", ds[0])
	}

	ins, err := e.svc.SessionInputs(ctx, e.human, ds[0].SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ins) != 1 || ins[0].Text != "second" || ins[0].ID != second || ins[0].State != protocol.InputQueued {
		t.Fatalf("staged inputs = %+v, want queued 'second' linked to %s", ins, second)
	}
}

func TestIdleFollowUpIsNotStagedAndSentFollowUpIsNotSteering(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	m := e.machine(t, "mac", 'a', botDef{Name: "coder", Runtime: protocol.KindPi})
	e.connect(t, m, protocol.MachineInfo{}, nil)

	j, err := e.dispatchTask(ctx, e.human, "coder", "", "turn one")
	is(t, err, nil)

	emit := func(seq uint64, u acp.SessionUpdate) {
		t.Helper()
		ev := protocol.NewEvent("t", u)
		ev.SessionID, ev.Seq, ev.At = acp.SessionID(j.SessionID), seq, e.clock.now()
		is(t, e.svc.SessionEvent(ctx, m.ID, ev), nil)
	}

	ds, err := e.svc.PendingDeliveries(ctx)
	if err != nil || len(ds) != 1 {
		t.Fatalf("first delivery = %+v, %v", ds, err)
	}
	claimed, err := e.svc.Claim(ctx, ds[0])
	if err != nil || !claimed {
		t.Fatalf("claim turn one = %v, %v", claimed, err)
	}
	_, err = e.svc.Delivered(ctx, ds[0])
	is(t, err, nil)
	emit(1, protocol.UserMessage(ds[0].InputIDs[0], "turn one"))
	emit(2, protocol.Running(protocol.CauseInput))
	emit(3, protocol.AgentMessage("a1", "done one"))
	emit(4, protocol.EndTurn("done one", nil))

	_, err = e.promptTask(ctx, e.human, j.ID, "turn two", "")
	is(t, err, nil)
	if ins, err := e.svc.SessionInputs(ctx, e.human, j.SessionID); err != nil || len(ins) != 0 {
		t.Fatalf("idle follow-up staged before delivery = %+v, %v; want empty", ins, err)
	}

	ds, err = e.svc.PendingDeliveries(ctx)
	if err != nil || len(ds) != 1 {
		t.Fatalf("turn two delivery = %+v, %v", ds, err)
	}
	claimed, err = e.svc.Claim(ctx, ds[0])
	if err != nil || !claimed {
		t.Fatalf("claim turn two = %v, %v", claimed, err)
	}
	_, err = e.svc.Delivered(ctx, ds[0])
	is(t, err, nil)
	if ins, err := e.svc.SessionInputs(ctx, e.human, j.SessionID); err != nil || len(ins) != 0 {
		t.Fatalf("idle follow-up staged after delivery = %+v, %v; want empty", ins, err)
	}

	emit(5, protocol.UserMessage(ds[0].InputIDs[0], "turn two"))
	emit(6, protocol.Running(protocol.CauseInput))

	queuedID, err := e.promptTask(ctx, e.human, j.ID, "turn three", "")
	is(t, err, nil)
	ins, err := e.svc.SessionInputs(ctx, e.human, j.SessionID)
	if err != nil || len(ins) != 1 || ins[0].ID != queuedID || ins[0].State != protocol.InputQueued {
		t.Fatalf("queued follow-up = %+v, %v; want queued %s", ins, err, queuedID)
	}

	emit(7, protocol.AgentMessage("a2", "done two"))
	emit(8, protocol.EndTurn("done two", nil))

	ds, err = e.svc.PendingDeliveries(ctx)
	if err != nil || len(ds) != 1 || ds[0].Input.Text() != "turn three" {
		t.Fatalf("turn three delivery = %+v, %v", ds, err)
	}
	claimed, err = e.svc.Claim(ctx, ds[0])
	if err != nil || !claimed {
		t.Fatalf("claim turn three = %v, %v", claimed, err)
	}
	_, err = e.svc.Delivered(ctx, ds[0])
	is(t, err, nil)
	if ins, err := e.svc.SessionInputs(ctx, e.human, j.SessionID); err != nil || len(ins) != 0 {
		t.Fatalf("delivered follow-up staged = %+v, %v; want empty (not steering)", ins, err)
	}
}

func TestProjectAndMachineNamesWithIDPrefixes(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	m := e.machine(t, "mch_dev", 'a')
	spec := service.ProjectSpec{Name: "prj_demo", Machine: m.Name, Path: "/src"}
	p, err := e.svc.CreateProject(ctx, e.human, spec)
	if err != nil || p.MachineID != m.ID {
		t.Fatalf("create project = %+v, %v", p, err)
	}
	got, err := e.svc.UpdateProject(ctx, e.human, p.Name, service.ProjectPatch{Description: new("test")})
	if err != nil || got.ID != p.ID || got.Description != "test" {
		t.Fatalf("update by name = %+v, %v", got, err)
	}
	spec.Name, spec.Machine = p.ID, m.ID
	other, err := e.svc.CreateProject(ctx, e.human, spec)
	if err != nil {
		t.Fatal(err)
	}
	is(t, e.svc.DeleteProject(ctx, e.human, p.ID), errs.ErrInvalid)
	for _, id := range []string{p.ID, other.ID} {
		if cur, err := e.store.Read.GetProject(ctx, id); err != nil || cur.Deleted {
			t.Fatalf("ambiguous delete changed project %q: %+v, %v", id, cur, err)
		}
	}
	e.machine(t, m.Name, 'b')
	spec.Name, spec.Machine = "duplicate", m.Name
	_, err = e.svc.CreateProject(ctx, e.human, spec)
	is(t, err, errs.ErrInvalid)
}

func TestProjectNameUniquePerMachine(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	mac := e.machine(t, "mac", '1')
	dgx := e.machine(t, "dgx", '2')

	p1, err := e.svc.CreateProject(ctx, e.human, service.ProjectSpec{Name: "solax", Machine: mac.ID, Path: "~/codes/solax"})
	if err != nil {
		t.Fatalf("create on mac: %v", err)
	}
	p2, err := e.svc.CreateProject(ctx, e.human, service.ProjectSpec{Name: "solax", Machine: dgx.ID, Path: "/srv/solax"})
	if err != nil {
		t.Fatalf("create same name on dgx: %v", err)
	}
	if p1.ID == p2.ID {
		t.Fatal("projects share ID")
	}

	_, err = e.svc.CreateProject(ctx, e.human, service.ProjectSpec{Name: "solax", Machine: mac.ID, Path: "~/other"})
	is(t, err, errs.ErrConflict)

	_, err = e.svc.CreateProject(ctx, e.human, service.ProjectSpec{Name: "web", Machine: mac.ID, Path: "~/codes/web"})
	if err != nil {
		t.Fatal(err)
	}
	p3, err := e.svc.CreateProject(ctx, e.human, service.ProjectSpec{Name: "api", Machine: dgx.ID, Path: "/srv/api"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.UpdateProject(ctx, e.human, p3.ID, service.ProjectPatch{Name: new("solax")})
	is(t, err, errs.ErrConflict)
	if renamed, err := e.svc.UpdateProject(ctx, e.human, p3.ID, service.ProjectPatch{Name: new("web")}); err != nil || renamed.Name != "web" {
		t.Fatalf("rename p3 to web on dgx = %+v, %v", renamed, err)
	}

	_, err = e.svc.UpdateProject(ctx, e.human, "solax", service.ProjectPatch{Description: new("ambiguous")})
	is(t, err, errs.ErrInvalid)
	if err == nil || !strings.Contains(err.Error(), p1.ID) || !strings.Contains(err.Error(), p2.ID) {
		t.Fatalf("ambiguous update error = %v, want both project IDs", err)
	}
	if got, err := e.svc.UpdateProject(ctx, e.human, p2.ID, service.ProjectPatch{Description: new("gpu")}); err != nil || got.Description != "gpu" {
		t.Fatalf("update by ID = %+v, %v", got, err)
	}

	dgxBot, err := e.svc.CreateBot(ctx, e.human, service.BotSpec{Machine: dgx.ID, Name: "dgx-coder", Runtime: protocol.KindPi})
	if err != nil {
		t.Fatal(err)
	}
	sidBot, err := e.svc.NewACPSession(ctx, e.human, protocol.ACPSetup{Kind: "task", Bot: dgxBot.ID, Project: "solax"})
	if err != nil {
		t.Fatalf("bot session on dgx: %v", err)
	}
	if d, err := e.store.Read.GetACPDraft(ctx, e.owner.ID, sidBot); err != nil || d.ProjectID != p2.ID || d.MachineID != dgx.ID {
		t.Fatalf("bot draft = %+v, %v; want project %s on %s", d, err, p2.ID, dgx.ID)
	}
	sidDirect, err := e.svc.NewACPSession(ctx, e.human, protocol.ACPSetup{Kind: "task", Machine: mac.ID, Runtime: protocol.KindPi, Project: "solax"})
	if err != nil {
		t.Fatalf("direct session on mac: %v", err)
	}
	if d, err := e.store.Read.GetACPDraft(ctx, e.owner.ID, sidDirect); err != nil || d.ProjectID != p1.ID || d.MachineID != mac.ID {
		t.Fatalf("direct draft = %+v, %v; want project %s on %s", d, err, p1.ID, mac.ID)
	}
	_, err = e.svc.NewACPSession(ctx, e.human, protocol.ACPSetup{Kind: "task", Runtime: protocol.KindPi, Project: "solax"})
	is(t, err, errs.ErrInvalid)
	_, err = e.svc.NewACPSession(ctx, e.human, protocol.ACPSetup{Kind: "task", Bot: dgxBot.ID, Project: p1.ID})
	is(t, err, errs.ErrInvalid)
	if err == nil || !strings.Contains(err.Error(), "another machine") {
		t.Fatalf("cross-machine error = %v", err)
	}
}
