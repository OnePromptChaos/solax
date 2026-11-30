package main

import (
	"errors"
	"log"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/inbox"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/transcript"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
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
	{pageChat, "nav.chat", icon.Sparkles},
	{pageTasks, "nav.tasks", icon.Tasks},
	{pageWorkflows, "nav.workflows", icon.Workflow},
	{pageAgents, "nav.agents", icon.Agent},
	{pageProjects, "nav.projects", icon.Folder},
	{pageMachines, "nav.machines", icon.Machine},
}

func validPage(id string) bool {
	return id == pageSettings || slices.ContainsFunc(navPages, func(p navPage) bool { return p.id == id })
}

type desktop struct {
	profiles *profile.Store
	store    *local.Store
	rem      *remote.State
	inb      *inbox.State

	win      *mygo.Window
	look     lookPrefs
	sideDrag float32
	focused  bool
	notes    notifier

	pal     paletteState
	confirm widget.Confirm
	viewer  transcript.Viewer

	page   string
	status string

	draft        string
	sending      bool
	chatStopping bool
	chatList     ui.ListState

	taskSel      string
	grouping     string
	closedGroups []string
	followDraft  string
	taskStopping bool
	taskList     ui.ListState

	wf wfState

	agentSel   string
	projectSel string
	machineSel string
	form       agentForm
	pform      projectForm
	instr      instrDraft
	pairCode   string

	setName, setServer, setToken string
	lang                         string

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

func newDesktop(profiles *profile.Store, store *local.Store) *desktop {
	var names []string
	for _, p := range profiles.List() {
		names = append(names, p.Name)
	}
	store.KeepProfiles(names)
	if p, ok := profiles.Active(); ok {
		store.SetProfile(p.Name, p.Server)
	}
	d := &desktop{
		profiles: profiles, store: store, inb: inbox.New(store), notes: noNotifier{},
		focused: true, localErr: profile.ErrNoLocal,
	}
	d.rem = remote.New(d.update)
	d.viewer = transcript.Viewer{Task: d.rem.Task, Run: d.workflowRun, OpenTask: d.openTask, OpenWorkflow: d.openWorkflow}
	d.rem.OnTaskEnded = d.taskEnded
	d.rem.OnSynced = d.tasksSynced
	d.rem.OnError = d.reportError
	d.loadPrefs()
	d.openProfile()
	return d
}

func (d *desktop) update(fn func()) {
	if d.win == nil {
		fn()
		return
	}
	d.win.Update(fn)
}

func (d *desktop) reportError(err error) {
	if !errors.Is(err, remote.ErrStale) {
		d.status = errText(err)
	}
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
	d.update(func() { d.connected(p, token, err) })
}

func (d *desktop) connected(p profile.Profile, token string, err error) {
	d.markSeen()
	if p.Name != "" {
		d.setName, d.setServer = p.Name, p.Server
	}
	if name, server := d.store.Profile(); name != p.Name || server != p.Server {
		d.switchProfile(p.Name, p.Server)
	}
	if err != nil {
		d.rem.Disconnect()
		d.goTo(pageSettings)
		if !errors.Is(err, profile.ErrNoProfile) {
			d.status = errText(err)
		}
		return
	}
	d.rem.Connect(p.Server, token)
}

func (d *desktop) markSeen() {
	if d.rem.Loaded() {
		d.inb.SetSeenAt(time.Now())
	}
}

func (d *desktop) switchProfile(name, server string) {
	d.store.SetProfile(name, server)
	d.inb.Reload()
	d.openProfile()
}

func (d *desktop) openProfile() {
	var (
		pl place
		gp groupPrefs
	)
	d.store.ReadProfile(shellSection, &pl)
	d.store.ReadProfile(closedSection, &gp)
	if !validPage(pl.Page) {
		pl.Page = pageChat
	}
	d.page, d.taskSel, d.closedGroups = pl.Page, pl.Task, gp.ClosedGroups
	d.status, d.confirm = "", widget.Confirm{}
	d.draft, d.followDraft, d.pairCode = "", "", ""
	d.chatList, d.taskList = ui.ListState{}, ui.ListState{}
	d.viewer.Reset()
	d.agentSel, d.projectSel, d.machineSel = "", "", ""
	d.form, d.pform, d.instr = agentForm{}, projectForm{}, instrDraft{}
	d.wf = wfState{view: d.wf.view}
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
	d.update(func() { d.goTo(pageChat) })
	d.connect()
}

func (d *desktop) watching(id string) bool {
	return d.focused && d.page == pageTasks && d.taskSel == id
}

func liveItems(m map[string]remote.Live) map[string]transcript.Live {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]transcript.Live, len(m))
	for id, l := range m {
		out[id] = transcript.Live(l)
	}
	return out
}
