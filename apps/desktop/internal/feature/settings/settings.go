package settings

import (
	"context"
	"errors"
	"strconv"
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
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
)

const pingTimeout = 10 * time.Second

type Group string

const (
	GroupGeneral   Group = "general"
	GroupWorkspace Group = "workspace"
	GroupHistory   Group = "history"
)

type Panel struct {
	ID       string
	Group    Group
	Icon     *ui.SVG
	Title    func() string
	Keywords func() string
	Badge    func() int
	OnSelect func()
	View     func()
}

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
	panels     *ui.Signal[[]Panel]
	active     *ui.Signal[string]
	query      *ui.Signal[string]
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
		panels:     ui.NewSignalFunc([]Panel(nil), nil),
		active:     ui.NewSignal(route.SettingsAppearance),
		query:      ui.NewSignal(""),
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

func (p *Page) AddPanel(panel Panel) {
	p.panels.Update(func(xs []Panel) []Panel {
		return append(xs, panel)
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
	p.query.Set("")
	p.profileRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (p *Page) allPanels(rev *ui.Signal[uint64]) []Panel {
	base := []Panel{
		{
			ID:    route.SettingsAppearance,
			Group: GroupGeneral,
			Icon:  icon.Sparkles,
			Title: locales.Look,
			Keywords: func() string {
				return "appearance look theme light dark font size language " +
					locales.Theme() + " " + locales.Appearance() + " " + locales.FontSize() + " " + locales.Language()
			},
			View: p.appearanceView,
		},
		{
			ID:    route.SettingsServer,
			Group: GroupGeneral,
			Icon:  icon.Globe,
			Title: locales.SettingsServerProfiles,
			Keywords: func() string {
				return "server profile url token local mac connection " +
					locales.SettingsServer() + " " + locales.SavedProfiles() + " " + locales.LocalServer()
			},
			View: func() { p.serverProfilesView(rev) },
		},
	}
	return append(base, p.panels.Get()...)
}

func (p *Page) View(r *ui.Route) {
	r.Title(locales.Settings())
	rev := widget.Track(p.rem)
	rt := widget.Router()

	querySection := func() string {
		if rt != nil && rt.Path() == route.Settings {
			return rt.Query("section")
		}
		return r.Query("section")
	}

	ui.Watch(querySection, func(sec, _ string) {
		if sec == "" {
			return
		}
		for _, pn := range p.allPanels(rev) {
			if pn.ID == sec {
				p.active.Set(sec)
				if pn.OnSelect != nil {
					pn.OnSelect()
				}
				return
			}
		}
	})

	ui.Column().Key("settings-editor").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		// VS Code-style Settings search bar at the top of the Settings editor tab.
		p.searchBar()

		// Split body: borderless left TOC + scrollable right settings pane.
		ui.Row().Key("settings-body").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
			p.toc(rev, rt)
			p.content(rev)
		})
	})
}

func (p *Page) searchBar() {
	ui.Row().Key("settings-search").Style(
		s.Height(46), s.NoShrink(true), s.Padding(0, 18), s.Gap(8), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Divider),
	).Children(func() {
		ui.Row().Style(
			s.Grow(1), s.MaxWidth(720), s.Height(30), s.Padding(0, 10), s.Gap(8), s.Align(s.Center),
			s.Radius(7), s.Background(theme.Panel), s.BorderWidth(1), s.BorderColor(theme.Divider),
		).Children(func() {
			ui.Icon(icon.Search).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextFaint), s.NoShrink(true))
			in := ui.TextInputBase(p.query).Placeholder(locales.SettingsSearchPlaceholder())
			in.Key("settings-q").Label(locales.SettingsSearchPlaceholder()).Style(
				s.Grow(1), s.MinWidth(0), theme.FontSize(12.5),
			)
			ui.Show(func() bool { return p.query.Get() != "" }, func() {
				widget.IconButton(icon.Close, locales.ClearFilter(), func() { p.query.Set("") })
			})
		})
	})
}

func matchesPanel(pn Panel, q string) bool {
	if q == "" {
		return true
	}
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return true
	}
	hay := strings.ToLower(pn.ID)
	if pn.Title != nil {
		hay += " " + strings.ToLower(pn.Title())
	}
	if pn.Keywords != nil {
		hay += " " + strings.ToLower(pn.Keywords())
	}
	return strings.Contains(hay, q)
}

func (p *Page) chosenPanel(all []Panel, q string) *Panel {
	id := p.active.Get()
	var chosen *Panel
	var firstMatch *Panel
	for i := range all {
		if matchesPanel(all[i], q) {
			if firstMatch == nil {
				firstMatch = &all[i]
			}
			if all[i].ID == id {
				chosen = &all[i]
				break
			}
		}
	}
	if chosen == nil {
		chosen = firstMatch
	}
	return chosen
}

func (p *Page) toc(rev *ui.Signal[uint64], rt *ui.Router) {
	ui.ScrollView().Key("settings-toc").Style(
		s.Width(206), s.NoShrink(true),
		s.Padding(12, 10, 16, 10), s.Gap(2),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(theme.Divider),
	).Children(func() {
		ui.Dynamic(func() {
			_ = rev.Get()
			q := p.query.Get()
			all := p.allPanels(rev)
			activeID := ""
			if chosen := p.chosenPanel(all, q); chosen != nil {
				activeID = chosen.ID
			}
			groups := []struct {
				id    Group
				title string
			}{
				{GroupGeneral, locales.SettingsGroupGeneral()},
				{GroupWorkspace, locales.SettingsGroupWorkspace()},
				{GroupHistory, locales.SettingsGroupHistory()},
			}
			shownAny := false
			for _, g := range groups {
				var items []Panel
				for _, pn := range all {
					if pn.Group == g.id && matchesPanel(pn, q) {
						items = append(items, pn)
					}
				}
				if len(items) == 0 {
					continue
				}
				shownAny = true
				ui.Text(g.title).Style(
					theme.FontSize(11), s.FontWeight(600), s.TextColor(theme.TextFaint),
					s.Padding(10, 8, 4, 8), s.SingleLine(true),
				)
				for _, pn := range items {
					cur := pn
					selected := func() bool { return activeID == cur.ID }
					label := cur.ID
					if cur.Title != nil {
						label = cur.Title()
					}
					row := widget.SideRow("toc-"+cur.ID, selected).Label(label).Style(
						s.Height(30), s.Padding(0, 8), s.Gap(8), s.Align(s.Center),
					)
					row.Children(func() {
						if cur.Icon != nil {
							ui.Icon(cur.Icon).Style(
								s.Width(14), s.Height(14), s.NoShrink(true),
								s.TextColor(func() s.Color {
									pal := theme.For()
									if selected() {
										return pal.Text
									}
									return pal.TextMuted
								}),
							)
						}
						ui.Text(label).Style(
							theme.FontSize(12.5), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
							s.TextColor(func() s.Color {
								pal := theme.For()
								if selected() {
									return pal.Text
								}
								return pal.TextMuted
							}),
						)
						if cur.ID == route.SettingsServer {
							ui.Box().Style(
								s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true),
								s.Background(func() s.Color {
									pal := theme.For()
									switch p.rem.Conn().State {
									case remote.Connected:
										return pal.Success
									case remote.Connecting:
										return pal.Attention
									default:
										return pal.Danger
									}
								}),
							)
						} else if cur.Badge != nil {
							if n := cur.Badge(); n > 0 {
								ui.Row().Style(
									s.MinWidth(16), s.Height(16), s.Padding(0, 4), s.Radius(8),
									s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
									s.Dynamic(func() s.Attr {
										col := theme.For().Attention
										return s.Of(s.Background(col.Alpha(0.16)), s.TextColor(col))
									}),
								).Children(func() {
									ui.Text(strconv.Itoa(n)).Style(
										theme.FontSize(10.5), s.FontWeight(600), s.FontFeatures("tnum"), s.SingleLine(true),
									)
								})
							}
						}
					})
					row.OnClick(func() {
						p.active.Set(cur.ID)
						if cur.OnSelect != nil {
							cur.OnSelect()
						}
						if rt != nil && ui.Untrack(rt.Path) == route.Settings {
							rt.Replace(route.SettingsSection(cur.ID))
						}
					})
				}
			}
			if !shownAny {
				widget.Note(locales.SettingsSearchEmpty())
			}
		})
	})
}

func (p *Page) content(rev *ui.Signal[uint64]) {
	ui.ScrollView().Key("settings-pane").Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0)).Children(func() {
		ui.Row().Style(s.Justify(s.Center), s.Padding(20, 24, 40, 24)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(720), s.Gap(24)).Children(func() {
				ui.Dynamic(func() {
					q := p.query.Get()
					all := p.allPanels(rev)
					chosen := p.chosenPanel(all, q)
					if chosen == nil {
						widget.Note(locales.SettingsSearchEmpty())
						return
					}
					if chosen.View != nil {
						chosen.View()
					}
				})
			})
		})
	})
}

func (p *Page) appearanceView() {
	widget.EmbeddedPage(widget.PageSpec{
		Icon: icon.Sparkles, Title: locales.Look(),
	}, func() {
		ui.Dynamic(func() {
			secs := p.sections.Get()
			for _, sec := range secs {
				sc := sec
				spec := widget.SectionSpec{TitleFunc: sc.title}
				if sc.key == "look" && len(secs) == 1 {
					spec.TitleFunc = nil
				}
				widget.Section(sc.key, spec, sc.view)
			}
		})
	})
}

func (p *Page) serverProfilesView(rev *ui.Signal[uint64]) {
	widget.EmbeddedPage(widget.PageSpec{
		Icon: icon.Globe, Title: locales.SettingsServerProfiles(), Sub: locales.ServerHelp(),
	}, func() {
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
		Title: locales.SettingsServer(),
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
