package settings

import (
	"context"
	"errors"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
)

const pingTimeout = 10 * time.Second

type Actions struct {
	ChangeProfile func(edit func() error)
	UseLocal      func()
	CheckLocal    func()
}

type localState struct {
	local profile.Local
	err   error
}

type Page struct {
	rem      *remote.State
	profiles *profile.Store
	errText  func(error) string
	acts     Actions

	sections   *ui.Signal[[]section]
	profileRev *ui.Signal[uint64]
	name       *ui.Signal[string]
	server     *ui.Signal[string]
	token      *ui.Signal[string]
	local      *ui.Signal[localState]
}

type section struct {
	key   string
	title func() string
	view  func()
}

func New(rem *remote.State, profiles *profile.Store, errText func(error) string, acts Actions) *Page {
	p := &Page{
		rem: rem, profiles: profiles, errText: errText, acts: acts,
		sections:   ui.NewSignalFunc([]section(nil), nil),
		profileRev: ui.NewSignal[uint64](0),
		name:       ui.NewSignal(""),
		server:     ui.NewSignal(""),
		token:      ui.NewSignal(""),
		local:      ui.NewSignalFunc(localState{err: profile.ErrNoLocal}, nil),
	}
	p.Reset()
	return p
}

func (p *Page) AddSection(key string, title func() string, view func()) {
	p.sections.Update(func(xs []section) []section {
		return append(xs, section{key: key, title: title, view: view})
	})
}

func (p *Page) SetLocal(l profile.Local, err error) {
	p.local.Set(localState{local: l, err: err})
}

func (p *Page) Reset() {
	active, _ := p.profiles.Active()
	p.name.Set(active.Name)
	p.server.Set(active.Server)
	p.token.Set("")
	p.profileRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (p *Page) View(r *ui.Route) {
	r.Title(locales.Settings())
	rev := widget.Track(p.rem)
	widget.ShowPage(widget.PageSpec{Icon: icon.Gear, Title: locales.Settings(), Sub: locales.SettingsSubtitle()}, func() {
		ui.Dynamic(func() {
			for _, sec := range p.sections.Get() {
				sc := sec
				widget.Section(sc.key, widget.SectionSpec{TitleFunc: sc.title}, sc.view)
			}
		})
		p.localView()
		p.serverView(rev)
		p.profilesView()
	})
}

func (p *Page) serverView(rev *ui.Signal[uint64]) {
	ready := func() bool {
		return strings.TrimSpace(p.name.Get()) != "" && strings.TrimSpace(p.server.Get()) != ""
	}
	widget.Section("server", widget.SectionSpec{
		Title: locales.SettingsServer(), Desc: locales.ServerHelp(),
		Actions: func() { p.connChip(rev) },
		Footer: func() {
			widget.Button(locales.SaveConnect(), widget.PrimaryButton, func() bool { return !ready() }, p.save)
		},
	}, func() {
		widget.Row("profile", locales.FieldProfile(), locales.ProfileHelp(), func() {
			ui.Row().Style(s.Width(widget.FieldW)).Children(func() { widget.TextField(p.name, "local") })
		})
		widget.Row("url", locales.FieldServerURL(), "", func() {
			ui.Row().Style(s.Width(widget.FieldW)).Children(func() { widget.TextField(p.server, "http://127.0.0.1:8740") })
		})
		widget.Row("token", locales.FieldToken(), locales.TokenHelp(), func() {
			ui.Row().Style(s.Width(widget.FieldW)).Children(func() { widget.TextField(p.token, "sxc_…").Password(true) })
		})
	})
}

func (p *Page) connChip(rev *ui.Signal[uint64]) {
	conn := ui.NewMemo(func() remote.Conn {
		_ = rev.Get()
		return p.rem.Conn()
	})
	mark := func() widget.Mark {
		switch conn.Get().State {
		case remote.Connected:
			return widget.MarkGood
		case remote.Connecting:
			return widget.MarkWarn
		}
		return widget.MarkBad
	}
	ui.Row().Key("conn").Tooltip(func() string {
		cn := conn.Get()
		return strings.TrimSpace(cn.Server + "\n" + p.errText(cn.Err))
	}).Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		widget.DotDynamic(mark)
		ui.Text(func() string { return text.StateWord(conn.Get().State) }).Style(
			theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true),
		)
	})
}

func (p *Page) save() {
	st, pr, token := p.profiles, profile.Profile{Name: p.name.Peek(), Server: p.server.Peek()}, p.token.Peek()
	p.token.Set("")
	p.acts.ChangeProfile(func() error { return saveServer(st, pr, token) })
}

func saveServer(st *profile.Store, pr profile.Profile, token string) error {
	if err := st.Save(pr, token); err != nil {
		return err
	}
	if err := st.Use(strings.TrimSpace(pr.Name)); err != nil {
		return err
	}
	if _, tok, err := st.Current(); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), pingTimeout)
		defer cancel()
		return client.New(strings.TrimRight(pr.Server, "/"), tok).Ping(ctx)
	}
	return nil
}

func (p *Page) profilesView() {
	ui.Dynamic(func() {
		_ = p.profileRev.Get()
		ps := p.profiles.List()
		if len(ps) == 0 {
			return
		}
		widget.Section("profiles", widget.SectionSpec{Title: locales.SavedProfiles(), Count: text.Count(len(ps))}, func() {
			for _, pr := range ps {
				name := pr.Name
				widget.Row(name, name, pr.Server, func() {
					widget.Button(locales.Use(), widget.PlainButton, false, func() {
						st := p.profiles
						p.acts.ChangeProfile(func() error { return st.Use(name) })
					})
				})
			}
		})
	})
}

func (p *Page) localView() {
	widget.Section("local", widget.SectionSpec{Title: locales.ThisMac()}, func() {
		ui.Dynamic(func() {
			st := p.local.Get()
			if st.err != nil {
				help := locales.LocalHint()
				if !errors.Is(st.err, profile.ErrNoLocal) {
					help += " " + st.err.Error()
				}
				widget.Row("setup", locales.LocalNotSetUp(), help, func() {
					widget.Button(locales.CheckAgain(), widget.PlainButton, false, p.acts.CheckLocal)
				})
				return
			}
			if !st.local.Loopback() {
				widget.Row("remote", locales.AnotherHost(), locales.LocalRemote(st.local.Server), nil)
				return
			}
			srv := st.local.Server
			inUse := func() bool { return p.name.Get() == profile.LocalName && p.server.Get() == srv }
			label := func() string {
				if inUse() {
					return locales.InUse()
				}
				return locales.UseThisServer()
			}
			widget.Row("local", locales.LocalServer(), locales.LocalRuns(srv), func() {
				widget.Button(label, widget.PlainButton, inUse, p.acts.UseLocal)
			})
		})
	})
}
