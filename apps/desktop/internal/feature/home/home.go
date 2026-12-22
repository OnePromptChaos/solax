package home

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/actions"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

type Actions struct {
	NewSession func()
	AddProject func()
	Open       func(loc string)
	Run        func(actionID string) bool
}

type Page struct {
	rem  *remote.State
	acts Actions
}

func New(rem *remote.State, acts Actions) *Page {
	return &Page{rem: rem, acts: acts}
}

func (p *Page) View(r *ui.Route) {
	r.Title(locales.NavHome())
	rev := widget.Track(p.rem)

	type viewState struct {
		connected bool
		projects  int
		pending   int
	}
	state := ui.NewMemo(func() viewState {
		_ = rev.Get()
		return viewState{
			connected: p.rem.Conn().State == remote.Connected,
			projects:  len(p.rem.Projects()),
			pending:   p.rem.PendingMachines(),
		}
	})

	ui.ScrollView().Key("home-page").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(
			s.Width(s.Fill), s.MinHeight(s.Percent(100)),
			s.Align(s.Center), s.Justify(s.Center),
			s.Padding(40, 28, 56, 28),
		).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(420), s.Align(s.Center), s.Gap(24)).Children(func() {
				// Brand emblem + concise welcome copy.
				ui.Column().Style(s.Align(s.Center), s.Gap(12)).Children(func() {
					ui.Box().Style(
						s.Width(44), s.Height(44), s.Radius(12),
						s.Align(s.Center), s.Justify(s.Center),
						s.Background(theme.Panel), s.BorderWidth(1), s.BorderColor(theme.Divider),
					).Children(func() {
						ui.Icon(icon.Brand).Style(s.Width(24), s.Height(24), s.TextColor(theme.TextMuted))
					})

					ui.Dynamic(func() {
						st := state.Get()
						title, sub := locales.HomeTitle(), locales.HomeSubtitle()
						switch {
						case !st.connected:
							title, sub = locales.HomeOfflineTitle(), locales.HomeOfflineSubtitle()
						case st.projects == 0:
							title, sub = locales.HomeEmptyTitle(), locales.HomeEmptySubtitle()
						}
						ui.Column().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Text(title).Style(
								theme.FontSize(20), s.FontWeight(600), s.TextColor(theme.Text), s.TextAlign(s.Center),
							)
							ui.Text(sub).Style(
								theme.FontSize(13), s.LineHeight(1.5), s.TextColor(theme.TextMuted), s.TextAlign(s.Center),
							)
						})
					})
				})

				// Primary actions (at most 2 clean buttons).
				ui.Dynamic(func() {
					st := state.Get()
					ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						switch {
						case !st.connected:
							widget.Button(locales.OpenSettings(), widget.PrimaryButton, false, func() {
								p.acts.Open(route.SettingsSection(route.SettingsServer))
							})
						case st.projects == 0:
							widget.Button(locales.ProjectAdd(), widget.PrimaryButton, false, p.acts.AddProject)
							widget.Button(locales.Settings(), widget.PlainButton, false, func() {
								p.acts.Open(route.Settings)
							})
						default:
							widget.Button(locales.ProjectNewSession(), widget.PrimaryButton, false, p.acts.NewSession)
							widget.Button(locales.ProjectAdd(), widget.PlainButton, false, p.acts.AddProject)
						}
					})
				})

				// Subtle keyboard shortcut reference.
				run := func(id string) func() {
					if p.acts.Run == nil {
						return nil
					}
					return func() { p.acts.Run(id) }
				}
				ui.Column().Style(s.Width(s.Fill), s.MaxWidth(300), s.Gap(2), s.Padding(8, 0, 0, 0)).Children(func() {
					shortcutRow("session.new", p.acts.NewSession)
					shortcutRow("palette.open", run("palette.open"))
					shortcutRow("sidebar.toggle", run("sidebar.toggle"))
					shortcutRow("settings.open", func() { p.acts.Open(route.Settings) })
				})

				// Quiet pending-machine nudge, shown only when a machine waits for approval.
				ui.Show(func() bool { return state.Get().pending > 0 }, func() {
					ui.ButtonBase().Key("home-pending").Label(locales.HomeReviewInSettings()).Style(
						s.Padding(7, 12), s.Radius(8), s.Gap(8), s.Align(s.Center),
						s.Dynamic(func() s.Attr {
							col := theme.For().Attention
							return s.Of(
								s.Background(col.Alpha(0.09)),
								s.BorderWidth(1), s.BorderColor(col.Alpha(0.22)),
								s.Hover(s.Background(col.Alpha(0.15))),
							)
						}),
					).OnClick(func() {
						p.acts.Open(route.SettingsSection(route.SettingsMachines))
					}).Children(func() {
						ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(theme.Attention), s.NoShrink(true))
						ui.Text(func() string { return locales.HomePendingMachines(state.Get().pending) }).Style(
							theme.FontSize(12), s.TextColor(theme.Text), s.SingleLine(true),
						)
						ui.Text("·").Style(theme.FontSize(12), s.TextColor(theme.TextFaint), s.SingleLine(true))
						ui.Text(locales.HomeReviewInSettings()).Style(
							theme.FontSize(12), s.FontWeight(500), s.TextColor(theme.Attention), s.SingleLine(true),
						)
					})
				})
			})
		})
	})
}

func shortcutRow(actionID string, onClick func()) {
	a, ok := actions.Find(actionID)
	if !ok {
		return
	}
	keys := actions.Glyphs(a.Keys)
	label := text.ActionTitle(actionID)
	if onClick != nil {
		btn := ui.ButtonBase().Key("sc-"+actionID).Label(label).Style(
			s.Height(28), s.Padding(0, 8), s.Radius(6), s.Align(s.Center), s.Justify(s.SpaceBetween),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				return s.Of(s.Hover(s.Background(pal.RowHover)))
			}),
		).OnClick(onClick)
		btn.Children(func() {
			ui.Text(label).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true))
			if keys != "" {
				widget.Kbd(keys)
			}
		})
		return
	}
	ui.Row().Key("sc-"+actionID).Style(
		s.Height(28), s.Padding(0, 8), s.Radius(6), s.Align(s.Center), s.Justify(s.SpaceBetween),
	).Children(func() {
		ui.Text(label).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true))
		if keys != "" {
			widget.Kbd(keys)
		}
	})
}
