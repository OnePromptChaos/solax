package main

import (
	"errors"
	"log"
	"time"

	"github.com/austiecodes/solax/apps/desktop/internal/data/inbox"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/settings"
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

	wf wfState

	settings *settings.Page
	resets   []func()

	readLocal func() (profile.Local, error)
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
	d := &desktop{profiles: profiles, store: store, inb: inbox.New(store)}
	d.rem = remote.New(d.update)
	d.sh = shell.New(d.rem, d.inb, store)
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
	d.wf = wfState{confirm: d.wf.confirm, view: d.wf.view}
	for _, reset := range d.resets {
		reset()
	}
}

func (d *desktop) checkLocal() (profile.Local, error) {
	l, err := profile.Local{}, profile.ErrNoLocal
	if d.readLocal != nil {
		l, err = d.readLocal()
	}
	d.update(func() { d.settings.SetLocal(l, err) })
	return l, err
}

func (d *desktop) useLocal() {
	d.changeProfile(func() error {
		l, err := d.checkLocal()
		if err != nil {
			return err
		}
		return d.profiles.UseLocal(l)
	})
}

func (d *desktop) changeProfile(edit func() error) {
	go func() {
		err := edit()
		d.update(func() {
			if err != nil {
				d.sh.ReportError(locales.SettingsError(shell.ErrorText(err)))
				return
			}
			d.sh.Push(route.Chat())
		})
		if err == nil {
			d.connect()
		}
	}()
}
