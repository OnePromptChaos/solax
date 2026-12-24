package projects

import (
	"cmp"
	"hash/fnv"
	"math"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (p *Page) SidebarSubtitle() string {
	return text.Count(len(p.rem.Projects()))
}

func (p *Page) SidebarActions() {
	widget.IconButton(icon.FolderPlus, locales.NewProject(), func() { p.OpenAddDialog("") })
	widget.IconButton(icon.Plus, locales.ProjectNewSession(), func() { p.NewSession("") })
}

func (p *Page) Sidebar(shown func(loc string) bool) {
	rev := widget.Track(p.rem)
	groups := ui.NewMemoFunc(func() []machineProjectGroup {
		_ = rev.Get()
		return p.machineGroups(true)
	}, machineGroupsEqual)
	sessions := ui.NewMemoFunc(func() []protocol.Task {
		_ = rev.Get()
		return p.rem.ProjectSessions("")
	}, slices.Equal)
	children := ui.NewMemoFunc(func() map[string][]protocol.Task {
		_ = rev.Get()
		out := map[string][]protocol.Task{}
		for _, j := range sessions.Get() {
			if kids := p.rem.ChildTasks(j.ID); len(kids) > 0 {
				out[j.ID] = kids
			}
		}
		return out
	}, taskGroupsEqual)
	ui.Dynamic(func() {
		_ = p.resetSeq.Get()
		list := groups.Get()
		if len(list) == 0 {
			widget.Note(locales.ProjectsEmpty())
			return
		}
		byProject := sessionsByProject(sessions.Get())
		byParent := children.Get()
		for i, group := range list {
			g := group
			expanded := func() bool { return !p.collapsedMachines.Has(g.key) }
			ui.Column().Key("machine-"+g.key).Style(s.Gap(0), s.NoShrink(true)).Children(func() {
				p.sideHead(g, i == 0, expanded)
				ui.Show(expanded, func() {
					ui.Column().Key("mgroup-"+g.key).Style(s.Gap(0), s.Padding(3, 0, 6, 0)).Children(func() {
						if len(g.projects) == 0 {
							ui.Text(locales.MachineNoProjects()).Style(
								theme.FontSize(11.5), s.TextColor(theme.TextFaint),
								s.Padding(4, 10, 4, 22), s.SingleLine(true), s.Ellipsis("…"),
							)
							return
						}
						for j, pr := range g.projects {
							p.sideRow(pr, byProject[pr.ID], byParent, j == len(g.projects)-1, shown)
						}
					})
				})
			})
		}
	})
}

func machineGroupsEqual(a, b []machineProjectGroup) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].key != b[i].key || a[i].id != b[i].id || a[i].name != b[i].name ||
			a[i].approved != b[i].approved || a[i].online != b[i].online ||
			!slices.Equal(a[i].projects, b[i].projects) {
			return false
		}
	}
	return true
}

func taskGroupsEqual(a, b map[string][]protocol.Task) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		if vb, ok := b[k]; !ok || !slices.Equal(va, vb) {
			return false
		}
	}
	return true
}

const (
	treeOuterW = 18
	treeOuterX = 9.5
	treeInnerW = 24
	treeInnerX = 13.5
	treeChildW = 24
	treeChildX = 13.5
)

var projectAccentPalette = []s.Color{
	s.Hex("#8b5cf6"),
	s.Hex("#3b82f6"),
	s.Hex("#14b8a6"),
	s.Hex("#22c55e"),
	s.Hex("#f97316"),
	s.Hex("#ec4899"),
	s.Hex("#eab308"),
	s.Hex("#06b6d4"),
}

func projectAccent(name string) s.Color {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(name))))
	return projectAccentPalette[int(h.Sum32())%len(projectAccentPalette)]
}

func projectMark(name string) {
	accent := projectAccent(name)
	ui.Box().Style(
		s.Width(18), s.Height(18), s.Radius(5), s.BorderWidth(1),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			fillAlpha := float32(0.14)
			borderAlpha := float32(0.28)
			glyph := accent.Mix(pal.Text, 0.22)
			if pal.Dark {
				fillAlpha = 0.18
				borderAlpha = 0.34
				glyph = accent.Mix(pal.Text, 0.32)
			}
			return s.Of(
				s.Background(accent.Alpha(fillAlpha)),
				s.BorderColor(accent.Alpha(borderAlpha)),
				s.TextColor(glyph),
			)
		}),
	).Children(func() {
		ui.Icon(icon.Folder).Style(s.Width(11), s.Height(11))
	})
}

func (p *Page) sideRow(pr protocol.Project, sessions []protocol.Task, byParent map[string][]protocol.Task, lastProject bool, shown func(loc string) bool) {
	limit := p.sideLimits[pr.ID]
	if limit == nil {
		limit = ui.NewSignal(sidebarBatch)
		p.sideLimits[pr.ID] = limit
	}
	target := route.Project(pr.ID)
	ui.Row().Key("project-"+pr.ID).Style(s.Align(s.Stretch), s.MinHeight(34), s.NoShrink(true)).Children(func() {
		treeBranch("pbr-"+pr.ID, lastProject, treeOuterW, treeOuterX)
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(2), s.Padding(2, 0)).Children(func() {
			ui.Row().Key("pill-"+pr.ID).Style(
				s.Grow(1), s.MinWidth(0), s.Height(30), s.Padding(0, 7, 0, 4), s.Gap(4), s.Align(s.Center),
				s.Radius(7), s.BorderWidth(1), s.NoShrink(true),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond}, Colors: true}),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					if shown(target) {
						return s.Of(s.Background(pal.RowSelected), s.BorderColor(pal.Accent.Alpha(0.45)))
					}
					bg := pal.Chip.Alpha(0.75)
					border := pal.Divider.Alpha(0.42)
					if pal.Dark {
						bg = pal.Chip.Alpha(0.62)
						border = pal.Divider.Alpha(0.45)
					}
					return s.Of(
						s.Background(bg),
						s.BorderColor(border),
						s.Hover(s.Background(pal.RowHover), s.BorderColor(pal.Divider.Alpha(0.75))),
					)
				}),
			).Children(func() {
				if len(sessions) > 0 {
					disclosure(pr.Name, limit)
				} else {
					ui.Box().Style(s.Width(16), s.Height(22), s.NoShrink(true))
				}
				row := ui.ButtonBase().Key("proj-"+pr.ID).Label(pr.Name).Tooltip(locales.DirOn(pr.Path, pr.Machine)).Style(
					s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Gap(7), s.Align(s.Center),
					s.Background(s.Transparent),
				)
				row.Children(func() {
					projectMark(pr.Name)
					ui.Text(pr.Name).Style(
						theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Text),
						s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Grow(1),
					)
					if !pr.Online {
						ui.Text(locales.Offline()).Style(theme.FontSize(10.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.NoShrink(true))
					} else if len(sessions) > 0 {
						ui.Text(text.Count(len(sessions))).Style(
							theme.FontSize(10.5), s.FontWeight(500), s.TextColor(theme.TextMuted),
							s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
							s.Padding(1, 5), s.Radius(5),
							s.Dynamic(func() s.Attr {
								pal := theme.For()
								return s.Background(pal.Chrome.Alpha(0.75))
							}),
						)
					}
				})
				row.OnClick(func() { p.open(target) })
			})
			widget.IconButton(icon.Plus, locales.ProjectSessionHere(pr.Name), func() { p.NewSession(pr.ID) })
		})
	})
	if len(sessions) == 0 {
		return
	}
	ui.Dynamic(func() {
		n := min(limit.Get(), len(sessions))
		if n == 0 {
			return
		}
		hasMore := len(sessions) > sidebarBatch
		ui.Row().Key("sblock-"+pr.ID).Style(s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			treeTrunk("ptrunk-"+pr.ID, !lastProject, treeOuterW, treeOuterX)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
				for i, j := range sessions[:n] {
					isLast := i == n-1 && !hasMore
					kids := byParent[j.ID]
					var expanded *ui.Signal[bool]
					if len(kids) > 0 {
						if p.childExpanded == nil {
							p.childExpanded = map[string]*ui.Signal[bool]{}
						}
						expanded = p.childExpanded[j.ID]
						if expanded == nil {
							expanded = ui.NewSignal(true)
							p.childExpanded[j.ID] = expanded
						}
					}
					ui.Row().Key("srow-"+j.ID).Style(s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
						treeBranch("sbr-"+j.ID, isLast, treeInnerW, treeInnerX)
						ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Padding(1, 0)).Children(func() {
							p.sideSession(j, len(kids), expanded, shown)
						})
					})
					if len(kids) > 0 {
						exp := expanded
						ui.Show(exp.Get, func() {
							ui.Row().Key("cblock-"+j.ID).Style(s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
								treeTrunk("ctrunk-"+j.ID, !isLast, treeInnerW, treeInnerX)
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
									for k, ch := range kids {
										ui.Row().Key("crow-"+ch.ID).Style(s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
											treeBranch("cbr-"+ch.ID, k == len(kids)-1, treeChildW, treeChildX)
											ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Padding(1, 0)).Children(func() {
												p.sideChildSession(ch, shown)
											})
										})
									}
								})
							})
						})
					}
				}
				if hasMore {
					ui.Row().Key("smore-"+pr.ID).Style(s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
						treeBranch("sbr-more-"+pr.ID, true, treeInnerW, treeInnerX)
						ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
							historyMore(limit, len(sessions), sidebarBatch)
						})
					})
				}
			})
		})
	})
}

func treeLineColor(pal *theme.Palette) s.Color {
	if pal.Dark {
		return pal.TextFaint.Alpha(0.42)
	}
	return pal.TextFaint.Alpha(0.38)
}

func snapPixel(v float32) float32 {
	return float32(math.Floor(float64(v))) + 0.5
}

func treeBranch(key string, isLast bool, width, trunkX float32) {
	box := ui.Box().Key(key).PassThrough(true).Style(s.Width(width), s.NoShrink(true))
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		col := treeLineColor(theme.Peek(p.Theme()))
		x := snapPixel(r.X + trunkX)
		cy := snapPixel(r.Y + r.H/2)
		if isLast {
			p.Line(x, r.Y, x, cy+0.5, 1, col)
		} else {
			p.Line(x, r.Y, x, r.Y+r.H, 1, col)
		}
		p.Line(x+0.5, cy, r.X+r.W-2, cy, 1, col)
	})
}

func treeTrunk(key string, draw bool, width, trunkX float32) {
	box := ui.Box().Key(key).PassThrough(true).Style(s.Width(width), s.NoShrink(true))
	if !draw {
		return
	}
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		col := treeLineColor(theme.Peek(p.Theme()))
		x := snapPixel(r.X + trunkX)
		p.Line(x, r.Y, x, r.Y+r.H, 1, col)
	})
}

func disclosure(project string, limit *ui.Signal[int]) {
	label := func() string {
		if limit.Get() > 0 {
			return locales.ProjectSessionsCollapse(project)
		}
		return locales.ProjectSessionsExpand(project)
	}
	ui.ButtonBase().Label(label).Tooltip(label).Style(
		s.Width(16), s.Height(22), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Radius(5),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(s.TextColor(pal.TextMuted), s.Hover(s.Background(pal.Text.Alpha(0.09)), s.TextColor(pal.Text)))
		}),
	).Children(func() {
		ui.Icon(icon.Chevron).Style(s.Width(10), s.Height(10), s.Rotate(func() float32 {
			if limit.Get() > 0 {
				return 90
			}
			return 0
		}))
	}).OnClick(func() {
		if limit.Peek() > 0 {
			limit.Set(0)
		} else {
			limit.Set(sidebarBatch)
		}
	})
}

func sessionDisclosure(title string, expanded *ui.Signal[bool]) {
	label := func() string {
		if expanded.Get() {
			return locales.SessionChildrenCollapse(title)
		}
		return locales.SessionChildrenExpand(title)
	}
	ui.ButtonBase().Label(label).Tooltip(label).Style(
		s.Width(16), s.Height(22), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Radius(5),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(s.TextColor(pal.TextMuted), s.Hover(s.Background(pal.Text.Alpha(0.09)), s.TextColor(pal.Text)))
		}),
	).Children(func() {
		ui.Icon(icon.Chevron).Style(s.Width(10), s.Height(10), s.Rotate(func() float32 {
			if expanded.Get() {
				return 90
			}
			return 0
		}))
	}).OnClick(func() {
		expanded.Set(!expanded.Peek())
	})
}

func (p *Page) sideSession(j protocol.Task, childCount int, expanded *ui.Signal[bool], shown func(loc string) bool) {
	target := route.Task(j.ID)
	title := cmp.Or(j.Title, locales.SessionUntitled())
	label := p.rem.TaskTargetLabel(j)
	status := text.StateWord(string(j.State))
	tip := j.Label(title)
	if label != "" {
		tip += " · " + label
	}
	tip += " · " + status
	active := j.State.Active()
	ui.Row().Key("spill-"+j.ID).Style(
		s.Grow(1), s.MinWidth(0), s.Height(40), s.Padding(4, 8, 4, 4), s.Gap(4), s.Align(s.Center),
		s.Radius(7), s.BorderWidth(1), s.NoShrink(true),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond}, Colors: true}),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if shown(target) {
				return s.Of(s.Background(pal.RowSelected), s.BorderColor(pal.Accent.Alpha(0.35)))
			}
			return s.Of(
				s.Background(s.Transparent),
				s.BorderColor(s.Transparent),
				s.Hover(s.Background(pal.RowHover)),
			)
		}),
	).Children(func() {
		if childCount > 0 && expanded != nil {
			sessionDisclosure(title, expanded)
		} else {
			ui.Box().Style(s.Width(16), s.Height(22), s.NoShrink(true))
		}
		row := ui.ButtonBase().Key("session-"+j.ID).Label(title).Tooltip(tip).Style(
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Gap(7), s.Align(s.Center),
			s.Background(s.Transparent),
		)
		row.Children(func() {
			widget.StatusIcon(string(j.State), false, 11)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(title).Style(
					theme.FontSize(12.5), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
					s.Dynamic(func() s.Attr {
						pal := theme.For()
						if shown(target) || active {
							return s.Of(s.FontWeight(500), s.TextColor(pal.Text))
						}
						return s.Of(s.FontWeight(400), s.TextColor(pal.Text.Alpha(0.84)))
					}),
				)
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					ui.Text(label).Style(theme.FontSize(11), s.TextColor(theme.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
					if childCount > 0 {
						ui.Row().Style(
							s.Gap(3), s.Align(s.Center), s.Padding(0, 4), s.Radius(4), s.NoShrink(true),
							s.Background(theme.Chip),
						).Children(func() {
							ui.Icon(icon.Agent).Style(s.Width(9), s.Height(9), s.TextColor(theme.TextFaint))
							ui.Text(text.Count(childCount)).Style(theme.FontSize(10), s.TextColor(theme.TextMuted), s.FontFeatures("tnum"))
						})
					}
					if at := cmp.Or(j.UpdatedAt, j.CreatedAt); !at.IsZero() {
						ui.Text(text.Since(at)).Style(theme.FontSize(11), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
					}
				})
			})
		})
		row.OnClick(func() { p.openSession(j.ID) })
	})
}

func (p *Page) sideChildSession(j protocol.Task, shown func(loc string) bool) {
	target := route.Task(j.ID)
	code := ""
	if j.Number > 0 {
		code = j.Code()
	}
	title := cmp.Or(j.Title, p.rem.TaskTargetLabel(j), code, locales.SessionUntitled())
	label := p.rem.TaskTargetLabel(j)
	status := text.StateWord(string(j.State))
	tip := j.Label(title)
	if label != "" {
		tip += " · " + label
	}
	tip += " · " + status
	active := j.State.Active()
	row := ui.ButtonBase().Key("child-session-"+j.ID).Label(j.Label(title)).Tooltip(tip).Style(
		s.Grow(1), s.MinWidth(0), s.Height(30), s.Padding(3, 7), s.Gap(6), s.Align(s.Center),
		s.Radius(6), s.BorderWidth(1), s.NoShrink(true),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond}, Colors: true}),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if shown(target) {
				return s.Of(s.Background(pal.RowSelected), s.BorderColor(pal.Accent.Alpha(0.35)))
			}
			if active {
				return s.Of(
					s.Background(pal.Accent.Alpha(0.08)),
					s.BorderColor(pal.Accent.Alpha(0.22)),
					s.Hover(s.Background(pal.Accent.Alpha(0.14))),
				)
			}
			return s.Of(
				s.Background(s.Transparent),
				s.BorderColor(s.Transparent),
				s.Hover(s.Background(pal.RowHover)),
			)
		}),
	)
	row.Children(func() {
		widget.StatusIcon(string(j.State), false, 10)
		if code != "" {
			ui.Text(code).Style(
				s.Font("monospace"), theme.FontSize(10.5), s.FontWeight(500),
				s.SingleLine(true), s.NoShrink(true), s.Padding(1, 4), s.Radius(4),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					if active {
						return s.Of(s.Background(pal.Accent.Alpha(0.16)), s.TextColor(pal.Accent))
					}
					return s.Of(s.Background(pal.Chip), s.TextColor(pal.TextMuted))
				}),
			)
		}
		ui.Text(title).Style(
			theme.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Grow(1),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				if shown(target) || active {
					return s.Of(s.FontWeight(500), s.TextColor(pal.Text))
				}
				return s.Of(s.FontWeight(400), s.TextColor(pal.TextMuted))
			}),
		)
	})
	row.OnClick(func() { p.openSession(j.ID) })
}

const sidebarPrefsSection = "projects_sidebar"

type sidebarPrefs struct {
	CollapsedMachines []string `json:"collapsedMachines,omitempty"`
}

func (p *Page) loadSidebarPrefs() {
	if p.collapsedMachines == nil {
		p.collapsedMachines = ui.NewSet[string]()
	}
	if p.store == nil {
		p.collapsedMachines.Clear()
		return
	}
	var saved sidebarPrefs
	if !p.store.ReadProfile(sidebarPrefsSection, &saved) {
		p.collapsedMachines.Clear()
		return
	}
	p.collapsedMachines.Replace(saved.CollapsedMachines...)
}

func (p *Page) saveSidebarPrefs() {
	if p.store == nil || p.collapsedMachines == nil {
		return
	}
	keys := p.collapsedMachines.PeekKeys()
	slices.Sort(keys)
	p.store.WriteProfile(sidebarPrefsSection, sidebarPrefs{
		CollapsedMachines: keys,
	})
}

func (p *Page) toggleMachine(machine string) {
	if p.collapsedMachines == nil {
		p.collapsedMachines = ui.NewSet[string]()
	}
	p.collapsedMachines.Toggle(machine)
	p.saveSidebarPrefs()
}

func (p *Page) expandMachine(machine string) {
	if machine == "" || p.collapsedMachines == nil || !p.collapsedMachines.PeekHas(machine) {
		return
	}
	p.collapsedMachines.Delete(machine)
	p.saveSidebarPrefs()
}

func (p *Page) sideHead(g machineProjectGroup, first bool, expanded func() bool) {
	label := func() string {
		if expanded() {
			return locales.MachineProjectsCollapse(g.name)
		}
		return locales.MachineProjectsExpand(g.name)
	}
	topMargin := float32(6)
	if first {
		topMargin = 2
	}
	ui.Row().Key("phead-row-"+g.key).Style(
		s.Margin(topMargin, 0, 0, 0), s.Gap(2), s.Align(s.Center), s.NoShrink(true),
	).Children(func() {
		btn := ui.ButtonBase().Key("phead-"+g.key).Label(label).Tooltip(label).Expanded(expanded).Style(
			s.Grow(1), s.MinWidth(0), s.Height(26), s.Padding(0, 7, 0, 4), s.Gap(5),
			s.Align(s.Center), s.Justify(s.Start), s.Radius(6), s.BorderWidth(1),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond}, Colors: true}),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				bg := pal.RowHover.Alpha(0.7)
				if pal.Dark {
					bg = pal.Chip.Alpha(0.45)
				}
				return s.Of(
					s.Background(bg),
					s.BorderColor(pal.Divider.Alpha(0.5)),
					s.TextColor(pal.TextMuted),
					s.Hover(s.Background(pal.RowHover), s.BorderColor(pal.Divider.Alpha(0.8)), s.TextColor(pal.Text)),
				)
			}),
		)
		btn.Children(func() {
			ui.Icon(icon.Chevron).Style(
				s.Width(10), s.Height(10), s.NoShrink(true),
				s.Rotate(func() float32 {
					if expanded() {
						return 90
					}
					return 0
				}),
			)
			ui.Icon(icon.Machine).Style(s.Width(12), s.Height(12), s.TextColor(theme.TextFaint), s.NoShrink(true))
			ui.Text(g.name).Style(theme.FontSize(11.5), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			ui.Textf("%d", len(g.projects)).Style(
				theme.FontSize(10.5), s.FontWeight(500), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
				s.NoShrink(true), s.Padding(1, 6), s.Radius(8), s.Background(theme.Chip),
			)
		})
		btn.OnClick(func() { p.toggleMachine(g.key) })

		if g.approved {
			machineRef := cmp.Or(g.id, g.name)
			widget.IconButton(icon.FolderPlus, locales.ProjectAddOn(g.name), func() {
				p.OpenAddDialog(machineRef)
			})
		}
	})
}
