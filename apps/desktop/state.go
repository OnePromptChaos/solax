package main

import (
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/austiecodes/solax/apps/desktop/internal/data/inbox"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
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

type desktop struct {
	profiles *profile.Store
	store    *local.Store
	rem      *remote.State
	inb      *inbox.State

	win      *mygo.Window
	look     lookPrefs
	sideDrag float32
	shown    float32
	focused  bool
	notes    notifier

	pal     paletteState
	confirm *confirmation

	page   string
	status string
	md     markdown.Options

	draft        string
	sending      bool
	chatStopping bool
	chatList     ui.ListState

	taskSel      string
	grouping     string
	closedGroups []string
	folds        map[string]*fold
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
	d.status, d.confirm = "", nil
	d.draft, d.followDraft, d.pairCode = "", "", ""
	d.chatList, d.taskList, d.folds = ui.ListState{}, ui.ListState{}, map[string]*fold{}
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

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
