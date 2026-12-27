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

type connector struct {
	profiles  *profile.Store
	store     *local.Store
	rem       *remote.State
	inb       *inbox.State
	sh        *shell.Shell
	settings  *settings.Page
	resets    []func()
	readLocal func() (profile.Local, error)
}

func newConnector(profiles *profile.Store, store *local.Store, readLocal func() (profile.Local, error)) *connector {
	var names []string
	for _, p := range profiles.List() {
		names = append(names, p.Name)
	}
	store.KeepProfiles(names)
	if p, ok := profiles.Active(); ok {
		store.SetProfile(p.Name, p.Server)
	}
	cn := &connector{profiles: profiles, store: store, inb: inbox.New(store), readLocal: readLocal}
	cn.rem = remote.New(cn.update)
	cn.sh = shell.New(cn.rem, cn.inb, store)
	return cn
}

func (cn *connector) update(fn func()) { cn.sh.Update(fn) }

func (cn *connector) onSwitch(reset func()) { cn.resets = append(cn.resets, reset) }

func (cn *connector) connect() {
	local, lerr := cn.checkLocal()
	if lerr == nil {
		if _, err := cn.profiles.AdoptLocal(local); err != nil {
			log.Printf("solax: use local setup: %v", err)
		}
		if _, err := cn.profiles.SyncLocal(local); err != nil {
			log.Printf("solax: sync local token: %v", err)
		}
	}
	p, token, err := cn.profiles.Current()
	cn.update(func() { cn.connected(p, token, err) })
}

func (cn *connector) connected(p profile.Profile, token string, err error) {
	cn.markSeen()
	if errors.Is(err, profile.ErrNoProfile) {
		cn.rem.Disconnect()
		cn.store.SetProfile("", "")
		cn.inb.Reload()
		cn.sh.SwitchProfile()
		cn.sh.OpenSettings("")
		cn.reset()
		return
	}
	if name, server := cn.store.Profile(); name != p.Name || server != p.Server {
		cn.switchProfile(p.Name, p.Server)
	}
	if err != nil {
		cn.rem.Disconnect()
		cn.sh.OpenSettings("")
		cn.sh.ReportError(errorText(err))
		return
	}
	cn.rem.Connect(p.Server, token)
}

func (cn *connector) markSeen() {
	if cn.rem.Loaded() {
		cn.inb.SetSeenAt(time.Now())
	}
}

func (cn *connector) switchProfile(name, server string) {
	cn.store.SetProfile(name, server)
	cn.inb.Reload()
	cn.sh.SwitchProfile()
	cn.reset()
}

func (cn *connector) reset() {
	for _, reset := range cn.resets {
		reset()
	}
}

func (cn *connector) checkLocal() (profile.Local, error) {
	l, err := cn.readLocal()
	cn.update(func() {
		if cn.settings != nil {
			cn.settings.SetLocal(l, err)
		}
	})
	return l, err
}

func (cn *connector) useLocal() {
	cn.changeProfile(func() error {
		l, err := cn.checkLocal()
		if err != nil {
			return err
		}
		return cn.profiles.UseLocal(l)
	})
}

func (cn *connector) changeProfile(edit func() error) {
	go func() {
		err := edit()
		cn.update(func() {
			if err != nil {
				cn.sh.ReportError(locales.SettingsError(errorText(err)))
				return
			}
			cn.sh.Open(route.Projects)
		})
		if err == nil {
			cn.connect()
		}
	}()
}

func (cn *connector) quit() {
	cn.markSeen()
	if err := cn.store.Flush(); err != nil {
		log.Printf("solax: save app.json: %v", err)
	}
}

func errorText(err error) string {
	if errors.Is(err, profile.ErrNoProfile) {
		return locales.ErrNoProfile()
	}
	return shell.ErrorText(err)
}
