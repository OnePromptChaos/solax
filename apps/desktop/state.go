package main

import (
	"context"
	"encoding/json"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/austiecodes/solax/apps/desktop/internal/profile"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	pageChat      = "chat"
	pageTasks     = "tasks"
	pageWorkflows = "workflows"
	pageAgents    = "agents"
	pageProjects  = "projects"
	pageMachines  = "machines"
	pageSettings  = "settings"
)

type navPage struct {
	id, action string
	icon       *ui.SVG
}

var navPages = []navPage{
	{pageChat, "nav.chat", sparklesIcon},
	{pageTasks, "nav.tasks", tasksIcon},
	{pageWorkflows, "nav.workflows", workflowIcon},
	{pageAgents, "nav.agents", agentIcon},
	{pageProjects, "nav.projects", folderIcon},
	{pageMachines, "nav.machines", machineIcon},
}

func validPage(id string) bool {
	return id == pageSettings || slices.ContainsFunc(navPages, func(p navPage) bool { return p.id == id })
}

type connState struct {
	State  string
	Server string
	Error  string
}

type desktop struct {
	profiles  *profile.Store
	win       *mygo.Window
	prefs     prefs
	prefsPath string
	sideDrag  float32
	shown     float32
	focused   bool
	notes     notifier
	loaded    bool

	pal     paletteState
	confirm *confirmation

	mu       sync.Mutex
	client   *client.Client
	stopFeed context.CancelFunc

	page   string
	conn   connState
	status string
	md     markdown.Options

	syncGen int
	syncing bool
	held    []protocol.Push

	messages     []protocol.Message
	draft        string
	sending      bool
	stopping     bool
	chatList     ui.ListState
	superBusy    bool
	superWaiting bool
	superSes     string

	tasks       []protocol.Task
	taskSel     string
	unread      map[string]bool
	events      map[string][]ir.Event
	live        map[string]map[string]*liveText
	folds       map[string]*fold
	followDraft string
	taskList    ui.ListState

	wf wfState

	agents     []protocol.Agent
	projects   []protocol.Project
	machines   []protocol.Machine
	agentSel   string
	projectSel string
	machineSel string
	form       agentForm
	pform      projectForm
	instr      instrDraft
	pairCode   string

	setName, setServer, setToken string
	lang                         string

	queue chan func()

	readLocal func() (profile.Local, error)
	local     profile.Local
	localErr  error
}

type agentForm struct {
	Name, Machine, Runtime, Model, Desc, Instructions string
	Super                                             bool
	open                                              bool
	busy                                              bool
}

type instrDraft struct {
	agent      string
	base, text string
	busy       bool
}

func newDesktop(profiles *profile.Store, prefsPath string) *desktop {
	p := loadPrefs(prefsPath)
	unread := map[string]bool{}
	for _, id := range p.Unread {
		unread[id] = true
	}
	return &desktop{
		profiles: profiles, prefs: p, prefsPath: prefsPath, notes: noNotifier{},
		page: p.Page, taskSel: p.Task,
		conn: connState{State: "disconnected"}, focused: true, unread: unread,
		events: map[string][]ir.Event{}, live: map[string]map[string]*liveText{}, folds: map[string]*fold{},
		localErr: profile.ErrNoLocal,
	}
}

func (d *desktop) savePrefs() {
	d.prefs.Page, d.prefs.Task = d.page, d.taskSel
	d.prefs.Unread, d.prefs.SeenAt = d.unreadIDs(), d.seenNow()
	if err := d.prefs.save(d.prefsPath); err != nil {
		log.Printf("solax: save prefs: %v", err)
	}
}

func (d *desktop) update(fn func()) {
	if d.win == nil {
		if d.queue != nil {
			d.queue <- fn
			return
		}
		fn()
		return
	}
	d.win.Update(fn)
}

func (d *desktop) api() (*client.Client, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.client == nil {
		return nil, profile.ErrNoProfile
	}
	return d.client, nil
}

func (d *desktop) do(work func(ctx context.Context, c *client.Client) (func(), error)) {
	c, err := d.api()
	if err != nil {
		d.status = errText(err)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		apply, err := work(ctx, c)
		d.update(func() {
			if err != nil {
				d.status = errText(err)
				return
			}
			d.status = ""
			if apply != nil {
				apply()
			}
		})
	}()
}

func (d *desktop) connect() {
	local, lerr := d.checkLocal()
	if lerr == nil {
		if _, err := d.profiles.AdoptLocal(local); err != nil {
			log.Printf("solax: use local setup: %v", err)
		}
		if _, err := d.profiles.SyncLocal(local); err != nil {
			log.Printf("solax: sync local token: %v", err)
		}
	}
	p, token, err := d.profiles.Current()
	if err != nil {
		d.update(func() { d.conn = connState{State: "disconnected", Error: errText(err)}; d.page = pageSettings })
		return
	}
	c := client.New(p.Server, token)
	ctx, cancel := context.WithCancel(context.Background())
	d.mu.Lock()
	if d.stopFeed != nil {
		d.stopFeed()
	}
	d.client, d.stopFeed = c, cancel
	d.mu.Unlock()
	d.update(func() {
		d.setName, d.setServer = p.Name, p.Server
		d.messages, d.tasks, d.agents, d.projects, d.machines = nil, nil, nil, nil, nil
		d.wf.list, d.wf.item = protocol.WorkflowList{}, protocol.WorkflowItem{}
		d.loaded = false
		d.events, d.live, d.superSes = map[string][]ir.Event{}, map[string]map[string]*liveText{}, ""
		d.syncGen++
		d.syncing, d.held = false, nil
	})
	go d.feed(ctx, c, p.Server)
}

func (d *desktop) checkLocal() (profile.Local, error) {
	l, err := profile.Local{}, profile.ErrNoLocal
	if d.readLocal != nil {
		l, err = d.readLocal()
	}
	d.update(func() { d.local, d.localErr = l, err })
	return l, err
}

func (d *desktop) useLocal() {
	l, err := d.checkLocal()
	if err == nil {
		err = d.profiles.UseLocal(l)
	}
	if err != nil {
		d.update(func() { d.status = locales.SettingsError(errText(err)) })
		return
	}
	d.update(func() { d.status = ""; d.page = pageChat })
	d.connect()
}

func (d *desktop) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopFeed != nil {
		d.stopFeed()
	}
}

func (d *desktop) feed(ctx context.Context, c *client.Client, server string) {
	backoff := time.Second
	for ctx.Err() == nil {
		d.update(func() { d.conn = connState{State: "connecting", Server: server} })
		err := c.StreamReady(ctx, func() {
			backoff = time.Second
			d.update(func() {
				d.conn = connState{State: "connected", Server: server}
				d.reloadAll()
			})
		}, func(p protocol.Push) {
			d.update(func() {
				if ctx.Err() == nil {
					d.push(p)
				}
			})
		})
		if ctx.Err() != nil {
			return
		}
		msg := locales.StreamClosed()
		if err != nil {
			msg = err.Error()
		}
		d.update(func() { d.conn = connState{State: "disconnected", Server: server, Error: msg} })
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

type snapshot struct {
	messages  []protocol.Message
	tasks     []protocol.Task
	agents    []protocol.Agent
	projects  []protocol.Project
	machines  []protocol.Machine
	workflows protocol.WorkflowList
}

func (d *desktop) reloadAll() {
	c, err := d.api()
	if err != nil {
		d.status = errText(err)
		return
	}
	d.syncGen++
	gen := d.syncGen
	d.syncing, d.held = true, nil
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		s, err := readSnapshot(ctx, c)
		d.update(func() { d.synced(gen, s, err) })
	}()
}

func readSnapshot(ctx context.Context, c *client.Client) (snapshot, error) {
	var (
		s   snapshot
		err error
	)
	if s.messages, err = c.SuperMessages(ctx, 0); err != nil {
		return s, err
	}
	if s.tasks, err = c.Tasks(ctx, 100); err != nil {
		return s, err
	}
	if s.agents, err = c.Agents(ctx); err != nil {
		return s, err
	}
	if s.projects, err = c.Projects(ctx); err != nil {
		return s, err
	}
	if s.machines, err = c.Machines(ctx); err != nil {
		return s, err
	}
	s.workflows, err = c.Workflows(ctx)
	return s, err
}

func (d *desktop) synced(gen int, s snapshot, err error) {
	if gen != d.syncGen {
		return
	}
	if err != nil {
		d.status = errText(err)
	} else {
		d.status = ""
		d.messages, d.agents, d.projects, d.machines, d.wf.list = s.messages, s.agents, s.projects, s.machines, s.workflows
		d.setTasks(s.tasks)
		if sa := d.superAgent(); sa != nil && sa.SessionID != "" {
			d.superSes = sa.SessionID
			d.loadSession(sa.SessionID)
		}
		if d.taskSel != "" {
			d.loadEvents(d.taskSel)
		}
		if d.wf.sel != "" {
			d.loadWorkflow(d.wf.sel)
		}
	}
	held := d.held
	d.syncing, d.held = false, nil
	for _, p := range held {
		d.apply(p)
	}
}

func (d *desktop) push(p protocol.Push) {
	if d.syncing {
		d.held = append(d.held, p)
		return
	}
	d.apply(p)
}

func (d *desktop) reloadSetup() {
	d.do(func(ctx context.Context, c *client.Client) (func(), error) {
		agents, err := c.Agents(ctx)
		if err != nil {
			return nil, err
		}
		projects, err := c.Projects(ctx)
		if err != nil {
			return nil, err
		}
		machines, err := c.Machines(ctx)
		return func() { d.agents, d.projects, d.machines = agents, projects, machines }, err
	})
}

func (d *desktop) apply(p protocol.Push) {
	switch p.Event {
	case "super.message":
		var m protocol.Message
		if json.Unmarshal(p.Payload, &m) == nil {
			d.addMessage(m)
		}
	case "task":
		var j protocol.Task
		if json.Unmarshal(p.Payload, &j) == nil {
			d.upsertTask(j)
			d.workflowTask(j)
		}
	case "workflow":
		var w protocol.Workflow
		if json.Unmarshal(p.Payload, &w) == nil {
			d.upsertWorkflow(w)
		}
	case "session.event":
		var n protocol.SessionEventNote
		if json.Unmarshal(p.Payload, &n) == nil {
			d.sessionEvent(n)
		}
	case "agents.changed", "projects.changed", "machines.changed":
		d.reloadSetup()
	}
}

func (d *desktop) addMessage(m protocol.Message) {
	for _, old := range d.messages {
		if old.ID == m.ID {
			return
		}
	}
	d.messages = append(d.messages, m)
	sort.SliceStable(d.messages, func(i, j int) bool { return d.messages[i].Seq < d.messages[j].Seq })
}

func (d *desktop) upsertTask(j protocol.Task) {
	for i := range d.tasks {
		if d.tasks[i].ID == j.ID {
			if d.tasks[i].UpdatedAt.After(j.UpdatedAt) {
				return
			}
			ended := taskLive(d.tasks[i].State) && !taskLive(j.State)
			d.tasks[i] = j
			if ended {
				d.taskEnded(j, true)
			}
			return
		}
	}
	d.tasks = append([]protocol.Task{j}, d.tasks...)
}

func (d *desktop) watching(id string) bool {
	return d.focused && d.page == pageTasks && d.taskSel == id
}

func (d *desktop) task(id string) (protocol.Task, bool) {
	for _, j := range d.tasks {
		if j.ID == id {
			return j, true
		}
	}
	return protocol.Task{}, false
}

func (d *desktop) sessionEvent(n protocol.SessionEventNote) {
	e := n.Event
	if n.Super {
		if n.SessionID != "" && d.superSes != n.SessionID {
			d.superSes = n.SessionID
			d.loadSession(n.SessionID)
		}
		switch e.Type {
		case ir.TurnStarted:
			d.superBusy = true
		case ir.TurnCompleted, ir.SessionExitedEvent:
			d.superBusy, d.superWaiting = false, false
		}
	}
	if e.Type == ir.ItemDelta && e.Delta != nil {
		m := d.live[n.SessionID]
		if m == nil {
			m = map[string]*liveText{}
			d.live[n.SessionID] = m
		}
		l := m[e.Delta.ItemID]
		if l == nil {
			l = &liveText{kind: e.Delta.Kind}
			m[e.Delta.ItemID] = l
		}
		l.text += e.Delta.Text
		return
	}
	if e.Type == ir.ItemCompleted && e.Item != nil {
		delete(d.live[n.SessionID], e.Item.ID)
	}
	evs := d.events[n.SessionID]
	if len(evs) > 0 && evs[len(evs)-1].Seq >= e.Seq {
		return
	}
	d.events[n.SessionID] = append(evs, e)
}

func (d *desktop) loadEvents(taskID string) {
	if j, ok := d.task(taskID); ok {
		d.loadSession(j.SessionID)
	}
}

func (d *desktop) loadSession(id string) {
	d.do(func(ctx context.Context, c *client.Client) (func(), error) {
		evs, err := c.SessionEvents(ctx, id, 0)
		return func() {
			var last uint64
			if len(evs) > 0 {
				last = evs[len(evs)-1].Seq
			}
			for _, e := range d.events[id] {
				if e.Seq > last {
					evs = append(evs, e)
				}
			}
			d.events[id] = evs
		}, err
	})
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
