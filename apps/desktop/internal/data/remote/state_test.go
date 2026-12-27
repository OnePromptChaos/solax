package remote

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/client/clienttest"
	"github.com/austiecodes/solax/pkg/protocol"
)

type loop struct {
	t    *testing.T
	ch   chan func()
	done chan struct{}
}

func newLoop(t *testing.T) *loop {
	l := &loop{t: t, ch: make(chan func(), 64), done: make(chan struct{})}
	t.Cleanup(func() { close(l.done) })
	return l
}

func (l *loop) post(fn func()) {
	select {
	case l.ch <- fn:
	case <-l.done:
	}
}

func (l *loop) until(what string, cond func() bool) {
	l.t.Helper()
	limit := time.After(5 * time.Second)
	for !cond() {
		select {
		case fn := <-l.ch:
			fn()
		case <-limit:
			l.t.Fatalf("timed out: %s", what)
		}
	}
}

func (l *loop) idle() {
	l.t.Helper()
	select {
	case <-l.ch:
		l.t.Fatal("a goroutine posted work")
	case <-time.After(50 * time.Millisecond):
	}
}

type record struct {
	calls []string
	errs  []error
}

func (r *record) hook(s *State) {
	s.OnTaskEnded = func(j protocol.Task, notify bool) {
		r.calls = append(r.calls, fmt.Sprintf("ended %s %v", j.ID, notify))
	}
	s.OnSynced = func(first bool) { r.calls = append(r.calls, fmt.Sprintf("synced %v", first)) }
	s.OnError = func(err error) { r.errs = append(r.errs, err) }
}

func (r *record) take() []string {
	c := r.calls
	r.calls = nil
	return c
}

type server struct {
	*httptest.Server
	mu         sync.Mutex
	snap       Snapshot
	tasks      map[string]protocol.Task
	items      map[string]protocol.WorkflowItem
	events     map[string][]protocol.Event
	inputs     map[string][]protocol.PendingInput
	hits       map[string]int
	resumes    []acp.ResumeSessionRequest
	prompts    []acp.PromptRequest
	taskReply  protocol.Task
	dropPrompt bool
	closed     []acp.SessionID
	stopped    []acp.SessionID
	setup      []protocol.ACPSetup
	setConfig  func(acp.SetSessionConfigOptionRequestID) ([]acp.SessionConfigOption, error)
	fails      map[string]int
	gates      map[string]chan struct{}
	ws         chan *clienttest.Connection
	done       chan struct{}
}

func newServer(t *testing.T, init func(sv *server)) *server {
	t.Helper()
	sv := &server{
		tasks: map[string]protocol.Task{}, items: map[string]protocol.WorkflowItem{},
		events: map[string][]protocol.Event{}, inputs: map[string][]protocol.PendingInput{}, hits: map[string]int{}, fails: map[string]int{},
		gates: map[string]chan struct{}{}, ws: make(chan *clienttest.Connection, 8), done: make(chan struct{}),
	}
	if init != nil {
		init(sv)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/tasks", sv.list(func() any { return sv.snap.Tasks }))
	mux.HandleFunc("GET /v1/bots", sv.list(func() any { return sv.snap.Bots }))
	mux.HandleFunc("GET /v1/projects", sv.list(func() any { return sv.snap.Projects }))
	mux.HandleFunc("GET /v1/machines", sv.list(func() any { return sv.snap.Machines }))
	mux.HandleFunc("GET /v1/workflows", sv.list(func() any { return sv.snap.Workflows }))
	mux.HandleFunc("GET /v1/tasks/{id}", sv.one(func(r *http.Request) (any, bool) {
		j, ok := sv.tasks[r.PathValue("id")]
		return j, ok
	}))
	mux.HandleFunc("GET /v1/workflows/{ref}", sv.one(func(r *http.Request) (any, bool) {
		it, ok := sv.items[r.PathValue("ref")]
		return it, ok
	}))
	mux.HandleFunc("GET /v1/sessions/{id}/inputs", sv.one(func(r *http.Request) (any, bool) {
		out := sv.inputs[r.PathValue("id")]
		if out == nil {
			out = []protocol.PendingInput{}
		}
		return out, true
	}))
	mux.Handle("GET /v1/acp", clienttest.Agent{
		Connected: func(c *clienttest.Connection) { sv.with(func() { sv.hits["/v1/acp"]++ }); sv.ws <- c },
		Call:      sv.call, Notify: sv.note,
	})
	sv.Server = httptest.NewServer(mux)
	t.Cleanup(func() {
		close(sv.done)
		for len(sv.ws) > 0 {
			(<-sv.ws).Close()
		}
		sv.Close()
	})
	return sv
}

func (sv *server) list(get func() any) http.HandlerFunc {
	return sv.one(func(*http.Request) (any, bool) { return get(), true })
}

func (sv *server) one(get func(r *http.Request) (any, bool)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sv.mu.Lock()
		path := r.URL.Path
		sv.hits[path]++
		gate := sv.gates[path]
		sv.mu.Unlock()
		if gate != nil {
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			case <-sv.done:
				return
			}
		}
		sv.mu.Lock()
		defer sv.mu.Unlock()
		if sv.fails[path] > 0 {
			sv.fails[path]--
			http.Error(w, `{"error":"broken"}`, http.StatusInternalServerError)
			return
		}
		v, ok := get(r)
		if !ok {
			http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.MarshalWrite(w, v)
	}
}

func (sv *server) with(fn func()) {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	fn()
}

func (sv *server) count(path string) int {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	return sv.hits[path]
}

func (sv *server) hold(path string) (release func()) {
	gate := make(chan struct{})
	sv.with(func() { sv.gates[path] = gate })
	var once sync.Once
	return func() {
		once.Do(func() {
			sv.with(func() { delete(sv.gates, path) })
			close(gate)
		})
	}
}

func (sv *server) conn(t *testing.T) *clienttest.Connection {
	t.Helper()
	select {
	case c := <-sv.ws:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("no stream connection")
		return nil
	}
}

func send(t *testing.T, conn *clienttest.Connection, p protocol.Push) {
	t.Helper()
	if err := conn.Notify(protocol.ACPPushMethod, p); err != nil {
		t.Fatal(err)
	}
}

func push(t *testing.T, event string, v any) protocol.Push {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return protocol.Push{Event: event, Payload: b}
}

func connected(t *testing.T, sv *server) (*State, *loop, *record) {
	t.Helper()
	l := newLoop(t)
	s := New(l.post)
	t.Cleanup(s.Disconnect)
	r := &record{}
	r.hook(s)
	s.Connect(sv.URL, "")
	l.until("first snapshot", func() bool { return s.Loaded() && !s.data.syncing })
	r.take()
	return s, l, r
}

func TestDoWithoutClient(t *testing.T) {
	l := newLoop(t)
	s := New(l.post)
	r := &record{}
	r.hook(s)
	var ran atomic.Bool
	var got []error
	work := func(context.Context, *client.Client) (func(), error) {
		ran.Store(true)
		return nil, nil
	}
	s.Do(work, func(err error) { got = append(got, err) })
	s.Seed(Snapshot{})
	s.Do(work, nil)
	if len(got) != 1 || !errors.Is(got[0], ErrNoClient) {
		t.Fatalf("done = %v, want one ErrNoClient at once", got)
	}
	if len(r.errs) != 2 || !errors.Is(r.errs[1], ErrNoClient) {
		t.Fatalf("OnError = %v", r.errs)
	}
	l.idle()
	if ran.Load() {
		t.Fatal("work ran without a client")
	}
}

func TestDoQuietWithoutClient(t *testing.T) {
	l := newLoop(t)
	s := New(l.post)
	r := &record{}
	r.hook(s)
	var got error
	s.DoQuiet(func(context.Context, *client.Client) (func(), error) {
		t.Fatal("quiet work ran without a client")
		return nil, nil
	}, func(err error) { got = err })
	if !errors.Is(got, ErrNoClient) || len(r.errs) != 0 {
		t.Fatalf("done = %v, OnError = %v", got, r.errs)
	}
}

func TestDoResult(t *testing.T) {
	sv := newServer(t, nil)
	s, l, r := connected(t, sv)
	var order []string
	s.Do(func(context.Context, *client.Client) (func(), error) {
		return func() { order = append(order, "apply") }, nil
	}, func(err error) { order = append(order, fmt.Sprint("done ", err)) })
	l.until("success", func() bool { return len(order) == 2 })
	if !slices.Equal(order, []string{"apply", "done <nil>"}) || len(r.errs) != 0 {
		t.Fatalf("order = %q errors = %v", order, r.errs)
	}

	boom := errors.New("boom")
	order = nil
	s.Do(func(context.Context, *client.Client) (func(), error) {
		return func() { order = append(order, "apply") }, boom
	}, func(err error) { order = append(order, fmt.Sprint("done ", err)) })
	l.until("failure", func() bool { return len(order) == 1 })
	if order[0] != "done boom" || len(r.errs) != 1 || r.errs[0] != boom {
		t.Fatalf("order = %q errors = %v", order, r.errs)
	}
}

func TestDoStale(t *testing.T) {
	sv := newServer(t, nil)
	s, l, r := connected(t, sv)
	release := make(chan struct{})
	applied, finished := false, false
	var got error
	s.Do(func(context.Context, *client.Client) (func(), error) {
		<-release
		return func() { applied = true }, errors.New("late failure")
	}, func(err error) { got, finished = err, true })
	id := s.Conn().ID
	s.attach(sv.URL, "")
	if s.Conn().ID == id {
		t.Fatal("connID did not change")
	}
	close(release)
	l.until("stale done", func() bool { return finished })
	if !errors.Is(got, ErrStale) || applied || len(r.errs) != 0 {
		t.Fatalf("done(%v) applied %v errors %v", got, applied, r.errs)
	}
}

func TestConnect(t *testing.T) {
	now := time.Now()
	sv := newServer(t, func(sv *server) {
		sv.snap = Snapshot{
			Tasks: []protocol.Task{
				{ID: "t1", State: "running", UpdatedAt: now},
				{ID: "t2", State: "done", UpdatedAt: now},
			},
			Bots: []protocol.Bot{{ID: "b1", Name: "coder", SessionID: "ses_s"}},
		}
	})
	l := newLoop(t)
	s := New(l.post)
	t.Cleanup(s.Disconnect)
	r := &record{}
	r.hook(s)

	s.Connect(sv.URL, "tok")
	if c := s.Conn(); c.State != Connecting || c.Server != sv.URL || s.Loaded() {
		t.Fatalf("after Connect: %+v loaded %v", c, s.Loaded())
	}
	l.until("first snapshot", s.Loaded)
	if c := s.Conn(); c.State != Connected {
		t.Fatalf("conn = %+v", c)
	}
	if got := r.take(); !slices.Equal(got, []string{"ended t2 false", "synced true"}) {
		t.Fatalf("hooks = %q", got)
	}
	if sv.count(acp.AgentMethodsSessionNew) != 0 {
		t.Fatalf("connect created a session")
	}

	conn := sv.conn(t)
	send(t, conn, push(t, "task", protocol.Task{ID: "t1", State: "done", UpdatedAt: now.Add(time.Second)}))
	l.until("task push", func() bool { j, _ := s.Task("t1"); return j.State == protocol.TaskDone })
	if got := r.take(); !slices.Equal(got, []string{"ended t1 true"}) {
		t.Fatalf("hooks = %q", got)
	}

	conn.Close()
	l.until("stream end", func() bool { return s.Conn().State == Disconnected })
	if s.Conn().Err == nil || !s.Loaded() {
		t.Fatalf("after the stream ended: %+v loaded %v", s.Conn(), s.Loaded())
	}
	l.until("resync", func() bool { return len(r.calls) > 0 })
	if got := r.take(); !slices.Equal(got, []string{"synced false"}) {
		t.Fatalf("hooks after resync = %q", got)
	}
	if s.Conn().State != Connected {
		t.Fatalf("conn after resync = %+v", s.Conn())
	}

	id := s.Conn().ID
	s.Disconnect()
	if c := s.Conn(); c.State != Disconnected || c.ID == id || s.Loaded() || s.Tasks() != nil {
		t.Fatalf("after Disconnect: %+v loaded %v tasks %v", c, s.Loaded(), s.Tasks())
	}
}

func TestFirstSnapshotFails(t *testing.T) {
	sv := newServer(t, func(sv *server) { sv.fails["/v1/bots"] = 1 })
	l := newLoop(t)
	s := New(l.post)
	t.Cleanup(s.Disconnect)
	r := &record{}
	r.hook(s)

	s.Connect(sv.URL, "")
	l.until("failed snapshot", func() bool { return len(r.errs) > 0 })
	var ce *client.Error
	if c := s.Conn(); c.State != Disconnected || !errors.As(c.Err, &ce) || ce.Status != http.StatusInternalServerError || s.Loaded() {
		t.Fatalf("after a failed first snapshot: %+v loaded %v", c, s.Loaded())
	}
	l.until("retry", s.Loaded)
	if c := s.Conn(); c.State != Connected || sv.count("/v1/acp") != 2 {
		t.Fatalf("after the retry: %+v streams %d", c, sv.count("/v1/acp"))
	}
}

func (sv *server) call(ctx context.Context, conn *clienttest.Connection, method string, raw jsontext.Value) (any, error) {
	var gate chan struct{}
	sv.with(func() { sv.hits[method]++; gate = sv.gates[method] })
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	switch method {
	case acp.AgentMethodsInitialize:
		return acp.InitializeResponse{ProtocolVersion: 2}, nil
	case acp.AgentMethodsSessionList:
		var req acp.ListSessionsRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		var page acp.ListSessionsResponse
		sv.with(func() {
			page.Sessions = slices.Clone(sv.snap.roots)
			if len(page.Sessions) > 1 {
				if req.Cursor == nil {
					cursor := acp.SessionListCursor("second")
					page.Sessions = page.Sessions[:1]
					page.NextCursor = &cursor
				} else {
					page.Sessions = page.Sessions[1:]
				}
			}
		})
		return page, nil
	case acp.AgentMethodsSessionNew:
		var req acp.NewSessionRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		setup, _, err := req.Meta.Get[protocol.ACPSetup](protocol.ACPSetupKey)
		if err != nil {
			return nil, err
		}
		sv.with(func() { sv.setup = append(sv.setup, setup) })
		out := acp.NewSessionResponse{SessionID: "workflow/w_new"}
		if setup.Kind == "task" {
			sv.with(func() {
				out.SessionID = acp.SessionID("root-" + sv.taskReply.ID)
				_ = out.Meta.Set(protocol.ACPObjectKey, protocol.ACPObject{
					Kind: "task", ID: sv.taskReply.ID, RootID: string(out.SessionID), ProjectID: setup.Project,
				})
			})
		}
		return out, nil
	case acp.AgentMethodsSessionResume:
		var req acp.ResumeSessionRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		if req.ReplayFrom == nil || req.ReplayFrom.Tag() != "start" {
			return nil, errors.New("expected full replay")
		}
		var events []protocol.Event
		sv.with(func() {
			sv.resumes = append(sv.resumes, req)
			events = slices.Clone(sv.events[string(req.SessionID)])
		})
		events = append(events, ev(0, acp.SessionUpdateReplayComplete{}))
		for _, e := range events {
			if e.SessionID == "" {
				e.SessionID = req.SessionID
			}
			if err := conn.Notify(acp.ClientMethodsSessionUpdate, e); err != nil {
				return nil, err
			}
		}
		return acp.ResumeSessionResponse{}, nil
	case acp.AgentMethodsSessionPrompt:
		var req acp.PromptRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		var drop bool
		sv.with(func() {
			sv.prompts = append(sv.prompts, req)
			drop, sv.dropPrompt = sv.dropPrompt, false
		})
		if drop {
			conn.Close()
			return nil, ErrStreamClosed
		}
		out := acp.PromptResponse{MessageID: "m_new"}
		if req.SessionID == "workflow/w_new" {
			_ = out.Meta.Set(protocol.ACPResultKey, protocol.ACPResult{Workflow: &protocol.Workflow{ID: "w_new", State: protocol.WorkflowRunning}})
		}
		sv.with(func() {
			if req.SessionID == acp.SessionID("root-"+sv.taskReply.ID) {
				_ = out.Meta.Set(protocol.ACPResultKey, protocol.ACPResult{Task: &sv.taskReply})
			}
		})
		return out, nil
	case acp.AgentMethodsSessionClose:
		var req acp.CloseSessionRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		sv.with(func() { sv.closed = append(sv.closed, req.SessionID) })
		return acp.CloseSessionResponse{}, nil
	case acp.AgentMethodsSessionSetConfigOption:
		var req acp.SetSessionConfigOptionRequestID
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		var fn func(acp.SetSessionConfigOptionRequestID) ([]acp.SessionConfigOption, error)
		sv.with(func() { fn = sv.setConfig })
		if fn == nil {
			return acp.SetSessionConfigOptionResponse{}, nil
		}
		opts, err := fn(req)
		if err != nil {
			return nil, err
		}
		return acp.SetSessionConfigOptionResponse{ConfigOptions: opts}, nil
	}
	return nil, fmt.Errorf("unexpected method %s", method)
}

func (sv *server) note(method string, raw jsontext.Value) error {
	if method == acp.AgentMethodsSessionCancel {
		var note acp.CancelSessionNotification
		if err := json.Unmarshal(raw, &note); err != nil {
			return err
		}
		sv.with(func() { sv.stopped = append(sv.stopped, note.SessionID) })
	}
	return nil
}

func TestLiveTopicDoesNotWakeStructuralSubscribers(t *testing.T) {
	s := New(func(fn func()) { fn() })
	var structural, live int
	unsubStruct := s.Subscribe(func() { structural++ })
	defer unsubStruct()
	unsubLive := s.Live().Subscribe(func() { live++ })
	defer unsubLive()

	s.notifyLive()
	if structural != 0 || live != 1 {
		t.Fatalf("after notifyLive: structural=%d live=%d, want 0 and 1", structural, live)
	}
	s.notify()
	if structural != 1 || live != 2 {
		t.Fatalf("after notify: structural=%d live=%d, want 1 and 2", structural, live)
	}
}
