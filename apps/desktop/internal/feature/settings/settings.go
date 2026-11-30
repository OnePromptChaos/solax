package settings

import (
	"context"
	"errors"
	"strings"
	"time"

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

type Page struct {
	rem      *remote.State
	profiles *profile.Store
	errText  func(error) string
	acts     Actions

	sections            []section
	name, server, token string
	local               profile.Local
	localErr            error
}

type section struct {
	key   string
	title func() string
	view  func(c *ui.Context)
}

func New(rem *remote.State, profiles *profile.Store, errText func(error) string, acts Actions) *Page {
	p := &Page{rem: rem, profiles: profiles, errText: errText, acts: acts, localErr: profile.ErrNoLocal}
	p.Reset()
	return p
}

func (p *Page) AddSection(key string, title func() string, view func(c *ui.Context)) {
	p.sections = append(p.sections, section{key: key, title: title, view: view})
}

func (p *Page) SetLocal(l profile.Local, err error) { p.local, p.localErr = l, err }

func (p *Page) Reset() {
	active, _ := p.profiles.Active()
	p.name, p.server, p.token = active.Name, active.Server, ""
}

func (p *Page) View(c *ui.Context, r *ui.Route) {
	r.Title(locales.Settings())
	widget.ShowPage(c, widget.PageSpec{Icon: icon.Gear, Title: locales.Settings(), Sub: locales.SettingsSubtitle()}, func() {
		for _, s := range p.sections {
			widget.Section(c, s.key, widget.SectionSpec{Title: s.title()}, func() { s.view(c) })
		}
		p.localView(c)
		p.serverView(c)
		p.profilesView(c)
	})
}

func (p *Page) serverView(c *ui.Context) {
	ready := strings.TrimSpace(p.name) != "" && strings.TrimSpace(p.server) != ""
	widget.Section(c, "server", widget.SectionSpec{
		Title: locales.SettingsServer(), Desc: locales.ServerHelp(),
		Actions: func() { p.connChip(c) },
		Footer: func() {
			if widget.Button(c, "save", locales.SaveConnect(), widget.PrimaryButton, !ready) {
				p.save()
			}
		},
	}, func() {
		widget.Row(c, "profile", locales.FieldProfile(), locales.ProfileHelp(), func() {
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.TextField(c, "profile", &p.name, "local") })
		})
		widget.Row(c, "url", locales.FieldServerURL(), "", func() {
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.TextField(c, "url", &p.server, "http://127.0.0.1:8740") })
		})
		widget.Row(c, "token", locales.FieldToken(), locales.TokenHelp(), func() {
			ui.Row(c).Width(widget.FieldW).Children(func() { widget.TextField(c, "token", &p.token, "sxc_…").Password() })
		})
	})
}

func (p *Page) connChip(c *ui.Context) {
	conn := p.rem.Conn()
	m := widget.MarkBad
	switch conn.State {
	case remote.Connected:
		m = widget.MarkGood
	case remote.Connecting:
		m = widget.MarkWarn
	}
	ui.Row(c.Key("conn")).Gap(6).AlignItems(ui.Center).Tooltip(strings.TrimSpace(conn.Server + "\n" + p.errText(conn.Err))).Children(func() {
		widget.Dot(c, m)
		ui.Text(c, text.StateWord(conn.State)).FontSize(12.5).TextColor(theme.For(c).TextMuted).SingleLine()
	})
}

func (p *Page) save() {
	st, pr, token := p.profiles, profile.Profile{Name: p.name, Server: p.server}, p.token
	p.token = ""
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

func (p *Page) profilesView(c *ui.Context) {
	ps := p.profiles.List()
	if len(ps) == 0 {
		return
	}
	widget.Section(c, "profiles", widget.SectionSpec{Title: locales.SavedProfiles(), Count: text.Count(len(ps))}, func() {
		for _, pr := range ps {
			widget.Row(c, pr.Name, pr.Name, pr.Server, func() {
				if widget.Button(c, "use", locales.Use(), widget.PlainButton, false) {
					st, name := p.profiles, pr.Name
					p.acts.ChangeProfile(func() error { return st.Use(name) })
				}
			})
		}
	})
}

func (p *Page) localView(c *ui.Context) {
	widget.Section(c, "local", widget.SectionSpec{Title: locales.ThisMac()}, func() {
		if p.localErr != nil {
			help := locales.LocalHint()
			if !errors.Is(p.localErr, profile.ErrNoLocal) {
				help += " " + p.localErr.Error()
			}
			widget.Row(c, "setup", locales.LocalNotSetUp(), help, func() {
				if widget.Button(c, "local-check", locales.CheckAgain(), widget.PlainButton, false) {
					p.acts.CheckLocal()
				}
			})
			return
		}
		if !p.local.Loopback() {
			widget.Row(c, "remote", locales.AnotherHost(), locales.LocalRemote(p.local.Server), nil)
			return
		}
		inUse := p.name == profile.LocalName && p.server == p.local.Server
		label := locales.UseThisServer()
		if inUse {
			label = locales.InUse()
		}
		widget.Row(c, "local", locales.LocalServer(), locales.LocalRuns(p.local.Server), func() {
			if widget.Button(c, "local-use", label, widget.PlainButton, inUse) {
				p.acts.UseLocal()
			}
		})
	})
}
