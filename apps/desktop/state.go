package main

import (
	"errors"
	"log"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/inbox"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/transcript"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/internal/shell"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

type desktop struct {
	profiles *profile.Store
	store    *local.Store
	rem      *remote.State
	inb      *inbox.State
	sh       *shell.Shell

	pal     paletteState
	confirm widget.Confirm
	viewer  transcript.Viewer

	draft        string
	sending      bool
	chatStopping bool
	chatList     ui.ListState

	grouping     string
	closedGroups []string
	lastOpenedID string
	followTask   string
	followDraft  string
	taskStopping bool
	taskList     ui.ListState

	wf wfState

	form     agentForm
	pform    projectForm
	instr    instrDraft
	pairCode string

	setName, setServer, setToken string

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
	d := &desktop{profiles: profiles, store: store, inb: inbox.New(store), localErr: profile.ErrNoLocal}
	d.rem = remote.New(d.update)
	d.sh = shell.New(d.rem, d.inb, store)
	d.viewer = transcript.Viewer{Task: d.rem.Task, Run: d.workflowRun}
	register(d)
	d.loadPrefs()
	d.reset()
	return d
}

func (d *desktop) update(fn func()) { d.sh.Update(fn) }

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
	if errors.Is(err, profile.ErrNoProfile) {
		d.rem.Disconnect()
		d.store.SetProfile("", "")
		d.inb.Reload()
		d.sh.SwitchProfile(route.Settings())
		d.reset()
		return
	}
	if name, server := d.store.Profile(); name != p.Name || server != p.Server {
		d.switchProfile(p.Name, p.Server)
	}
	if err != nil {
		d.rem.Disconnect()
		d.sh.Replace(route.Settings())
		d.sh.ReportError(shell.ErrorText(err))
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
	d.sh.SwitchProfile(d.sh.SavedLocation())
	d.reset()
}

func (d *desktop) reset() {
	var gp groupPrefs
	d.store.ReadProfile(closedSection, &gp)
	d.closedGroups, d.lastOpenedID = gp.ClosedGroups, ""
	d.confirm = widget.Confirm{}
	d.draft, d.followTask, d.followDraft, d.pairCode = "", "", "", ""
	d.chatList, d.taskList = ui.ListState{}, ui.ListState{}
	d.viewer.Reset()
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
		d.update(func() { d.sh.ReportError(locales.SettingsError(shell.ErrorText(err))) })
		return
	}
	d.update(func() { d.sh.Push(route.Chat()) })
	d.connect()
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
