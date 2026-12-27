package remote

import (
	"context"
	"errors"
	"time"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

var (
	ErrNoClient     = errors.New("not connected")
	ErrStale        = errors.New("connection changed")
	ErrStreamClosed = errors.New("stream closed")
)

const (
	Disconnected = "disconnected"
	Connecting   = "connecting"
	Connected    = "connected"
)

const timeout = 30 * time.Second

type Conn struct {
	ID     uint64
	State  string
	Server string
	Err    error
}

type liveTopic struct {
	s *State
}

func (l liveTopic) Subscribe(fn func()) func() {
	if l.s == nil {
		return func() {}
	}
	return l.s.liveSubs.Subscribe(fn)
}

type filesTopic struct {
	s *State
}

func (f filesTopic) Subscribe(fn func()) func() {
	if f.s == nil {
		return func() {}
	}
	return f.s.filesSubs.Subscribe(fn)
}

type State struct {
	Version      string
	OnTaskEnded  func(j protocol.Task, notify bool)
	OnRunStopped func(w protocol.Workflow, notify bool)
	OnRunPending func(w protocol.Workflow)
	OnChanged    func()
	OnSynced     func(first bool)
	OnError      func(error)

	post        func(func())
	client      *client.Client
	link        *connection
	ctx         context.Context
	cancel      context.CancelFunc
	drop        context.CancelFunc
	conn        Conn
	data        data
	subs        local.Subs
	liveSubs    local.Subs
	filesSubs   local.Subs
	liveTimer   *time.Timer
	livePending bool
	lastLive    time.Time
}

type data struct {
	loaded  bool
	gen     int
	syncing bool
	held    []func()

	objects              map[string]protocol.ACPObject
	ids                  map[objectKey]string
	cwds                 map[string]acp.AbsolutePath
	tasks                []protocol.Task
	projectRoots         map[string]protocol.Task
	extra                map[string]*entry[protocol.Task]
	bots                 []protocol.Bot
	projects             []protocol.Project
	machines             []protocol.Machine
	workflows            protocol.WorkflowList
	items                map[string]*entry[protocol.WorkflowItem]
	sessions             map[string]*session
	drafts               map[string]*submission
	workspaceFileRoots   map[workspaceRootKey]*workspaceRootCache
	workspaceFileQueries map[workspaceQueryKey]*workspaceQueryCache
	tick                 uint64
}

func newData() data {
	return data{
		objects:              map[string]protocol.ACPObject{},
		cwds:                 map[string]acp.AbsolutePath{},
		drafts:               map[string]*submission{},
		ids:                  map[objectKey]string{},
		extra:                map[string]*entry[protocol.Task]{},
		projectRoots:         map[string]protocol.Task{},
		items:                map[string]*entry[protocol.WorkflowItem]{},
		sessions:             map[string]*session{},
		workspaceFileRoots:   map[workspaceRootKey]*workspaceRootCache{},
		workspaceFileQueries: map[workspaceQueryKey]*workspaceQueryCache{},
	}
}

func New(post func(func())) *State {
	return &State{post: post, conn: Conn{State: Disconnected}, data: newData()}
}

func (s *State) Subscribe(fn func()) func() { return s.subs.Subscribe(fn) }

func (s *State) Live() liveTopic { return liveTopic{s: s} }

func (s *State) Files() filesTopic { return filesTopic{s: s} }

func (s *State) notifyFiles() { s.filesSubs.Notify() }

const liveNotifyInterval = 24 * time.Millisecond

func (s *State) notify() {
	if s.liveTimer != nil {
		s.liveTimer.Stop()
		s.liveTimer = nil
	}
	s.livePending = false
	s.subs.Notify()
	s.liveSubs.Notify()
}

func (s *State) notifyLive() {
	if !s.liveSubs.Has() {
		return
	}
	now := time.Now()
	if !s.livePending && now.Sub(s.lastLive) >= liveNotifyInterval {
		s.lastLive = now
		s.liveSubs.Notify()
		return
	}
	if s.livePending {
		return
	}
	s.livePending = true
	wait := max(liveNotifyInterval-now.Sub(s.lastLive), time.Millisecond)
	id := s.conn.ID
	s.liveTimer = time.AfterFunc(wait, func() {
		s.on(id, func() {
			if !s.livePending {
				return
			}
			s.livePending = false
			s.liveTimer = nil
			s.lastLive = time.Now()
			s.liveSubs.Notify()
		})
	})
}

func (s *State) Connect(server, token string) {
	s.attach(server, token)
	go s.feed(s.ctx, s.client, s.conn.ID)
}

func (s *State) attach(server, token string) {
	s.reset(Conn{State: Connecting, Server: server})
	s.client = client.New(server, token)
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.notify()
}

func (s *State) Disconnect() {
	s.reset(Conn{State: Disconnected})
	s.notify()
}

func (s *State) reset(c Conn) {
	if s.liveTimer != nil {
		s.liveTimer.Stop()
		s.liveTimer = nil
	}
	s.livePending = false
	if s.cancel != nil {
		s.cancel()
	}
	s.unlink()
	s.client, s.ctx, s.cancel, s.drop = nil, nil, nil, nil
	s.data.stopWorkspaceFileTimers()
	c.ID = s.conn.ID + 1
	s.conn = c
	s.data = newData()
}

func (s *State) Conn() Conn { return s.conn }

func (s *State) Loaded() bool { return s.data.loaded }

func (s *State) Do(work func(ctx context.Context, c *client.Client) (apply func(), err error), done func(error)) {
	c := s.client
	s.doWithError(nil, true, func(ctx context.Context) (func(), error) { return work(ctx, c) }, done)
}

func (s *State) DoQuiet(work func(ctx context.Context, c *client.Client) (apply func(), err error), done func(error)) {
	c := s.client
	s.doWithError(nil, false, func(ctx context.Context) (func(), error) { return work(ctx, c) }, done)
}

func (s *State) rpc(work func(context.Context, *client.ACP) (func(), error), done func(error)) {
	link := s.link
	if link == nil {
		s.fail(ErrNoClient)
		if done != nil {
			done(ErrNoClient)
		}
		return
	}
	s.doWithError(link, true, func(ctx context.Context) (func(), error) { return work(ctx, link.wire) }, done)
}

func (s *State) do(link *connection, work func(context.Context) (func(), error), done func(error)) {
	s.doWithError(link, true, work, done)
}

func (s *State) doWithError(link *connection, reportError bool, work func(context.Context) (func(), error), done func(error)) {
	if s.client == nil {
		if reportError {
			s.fail(ErrNoClient)
		}
		if done != nil {
			done(ErrNoClient)
		}
		return
	}
	id, parent := s.conn.ID, s.ctx
	go func() {
		ctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()
		apply, err := work(ctx)
		s.post(func() {
			stale := s.conn.ID != id || (link != nil && s.link != link)
			switch {
			case stale:
				err = ErrStale
			case err != nil:
				if reportError {
					s.fail(err)
				}
			case apply != nil:
				apply()
			}
			if done != nil {
				done(err)
			}
			if !stale && reportError {
				s.notify()
			}
		})
	}()
}

func (s *State) fail(err error) {
	if s.OnError != nil {
		s.OnError(err)
	}
}

func (s *State) on(id uint64, fn func()) {
	s.post(func() {
		if s.conn.ID == id {
			fn()
		}
	})
}

func (s *State) feed(ctx context.Context, c *client.Client, id uint64) {
	server := c.BaseURL
	backoff := time.Second
	for ctx.Err() == nil {
		s.on(id, func() {
			s.conn = Conn{ID: id, State: Connecting, Server: server}
			s.notify()
		})
		attempt, drop := context.WithCancel(ctx)
		link := newConnection()
		err := link.dial(attempt, c, s, id)
		if err == nil {
			backoff = time.Second
			s.on(id, func() {
				s.conn = Conn{ID: id, State: Connected, Server: server}
				s.link, s.drop = link, drop
				s.Reload()
				s.notify()
			})
			err = link.wire.Wait()
		}
		dropped := attempt.Err() != nil
		drop()
		if ctx.Err() != nil {
			return
		}
		s.on(id, func() {
			if !dropped {
				if err == nil {
					err = ErrStreamClosed
				}
				s.conn = Conn{ID: id, State: Disconnected, Server: server, Err: err}
			}
			s.unlink()
			s.notify()
		})
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}
