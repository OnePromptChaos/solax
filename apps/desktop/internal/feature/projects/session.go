package projects

import (
	"cmp"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type sessionOption struct {
	key      string
	name     string
	detail   string
	isBot    bool
	online   bool
	target   remote.SessionTarget
	defaults widget.RuntimeModel
}

func (o sessionOption) label() string {
	if o.name == "" {
		return locales.ProjectSessionTarget()
	}
	if o.isBot {
		out := locales.SessionBotTag() + " · " + o.name
		if o.defaults.Runtime != "" {
			out += " (" + string(o.defaults.Runtime) + ")"
		}
		if !o.online {
			out += " · " + locales.Offline()
		}
		return out
	}
	out := o.name
	if o.detail != "" {
		out += " · " + o.detail
	}
	if !o.online {
		out += " · " + locales.Offline()
	}
	return out
}

func sessionOptions(pr protocol.Project, machines []protocol.Machine, bots []protocol.Bot) []sessionOption {
	if pr.MachineID == "" {
		return nil
	}
	var out []sessionOption
	for _, m := range machines {
		if m.ID != pr.MachineID {
			continue
		}
		for _, rt := range m.Runtimes {
			if !rt.OK {
				continue
			}
			out = append(out, sessionOption{
				key:      "runtime:" + string(rt.Kind),
				name:     string(rt.Kind),
				detail:   rt.Version,
				online:   m.Online && m.State == protocol.MachineApproved,
				target:   remote.SessionTarget{Runtime: rt.Kind},
				defaults: widget.RuntimeModel{Runtime: rt.Kind},
			})
		}
		break
	}
	for _, b := range bots {
		if b.ID == "" || b.MachineID != pr.MachineID {
			continue
		}
		detail := string(b.Runtime)
		if b.Model != "" {
			if detail != "" {
				detail += " · " + b.Model
			} else {
				detail = b.Model
			}
		}
		out = append(out, sessionOption{
			key:      "bot:" + b.ID,
			name:     b.Name,
			detail:   detail,
			isBot:    true,
			online:   b.Online,
			target:   remote.SessionTarget{BotID: b.ID},
			defaults: widget.RuntimeModel{Runtime: b.Runtime, Model: b.Model, Effort: remote.Effort(b)},
		})
	}
	return out
}

type startSession func(projectID string, target remote.SessionTarget, body string, done func(protocol.Task, error))

type sessionProject struct {
	protocol.Project
	connected bool
}

// NewSessionView renders a direct conversation canvas in the Center Pane so
// users start chatting immediately with any machine runtime or optional bot
// without going through a modal dialog.
func (p *Page) NewSessionView(r *ui.Route) {
	r.Title(locales.ProjectNewSession())
	rt := widget.Router()
	queryProject := func() string {
		if rt != nil && rt.Path() == route.NewSession {
			return rt.Query("project")
		}
		return r.Query("project")
	}
	p.renderNewSession(queryProject, rt, p.rem.StartProjectSession)
}

func (p *Page) renderNewSession(queryProject func() string, rt *ui.Router, start startSession) {
	active := true
	ui.OnCleanup(func() { active = false })
	rev := widget.Track(p.rem)

	projSig := ui.NewSignal(ui.Untrack(queryProject))
	chosenKey := ui.NewSignal("")
	modelOverride := ui.NewSignal("")
	effortOverride := ui.NewSignal("")
	body := ui.NewSignal("")
	busy := ui.NewSignal(false)
	failed := ui.NewSignal(false)
	targetMenuOpen := ui.NewSignal(false)
	projectMenuOpen := ui.NewSignal(false)

	ui.Watch(queryProject, func(next, _ string) {
		if next != "" && next != projSig.Peek() {
			projSig.Set(next)
		}
	})
	ui.Watch(p.resetSeq.Get, func(_, _ int) {
		busy.Set(false)
		failed.Set(false)
		body.Set("")
		modelOverride.Set("")
		effortOverride.Set("")
		targetMenuOpen.Set(false)
		projectMenuOpen.Set(false)
	})
	type targetSelection struct {
		project, key string
	}
	ui.Watch(func() targetSelection {
		return targetSelection{project: projSig.Get(), key: chosenKey.Get()}
	}, func(next, prev targetSelection) {
		if next != prev {
			modelOverride.Set("")
			effortOverride.Set("")
		}
	})

	allProjects := ui.NewMemoFunc(func() []protocol.Project {
		_ = rev.Get()
		return slices.Clone(p.rem.Projects())
	}, slices.Equal)

	type projSync struct {
		rev uint64
		cur string
	}
	ui.Watch(func() projSync {
		return projSync{rev: rev.Get(), cur: projSig.Get()}
	}, func(ps, _ projSync) {
		list := allProjects.Peek()
		if len(list) == 0 {
			return
		}
		if _, ok := find(list, ps.cur); ok {
			return
		}
		for _, pr := range list {
			if pr.Online {
				projSig.Set(pr.ID)
				return
			}
		}
		projSig.Set(list[0].ID)
	})

	targetProj := ui.NewMemo(func() sessionProject {
		_ = rev.Get()
		pr, _ := find(allProjects.Get(), projSig.Get())
		return sessionProject{Project: pr, connected: p.rem.Conn().State == remote.Connected}
	})

	options := ui.NewMemoFunc(func() []sessionOption {
		_ = rev.Get()
		return sessionOptions(targetProj.Get().Project, p.rem.Machines(), p.rem.Bots())
	}, slices.Equal)

	// Automatically pick the first ready direct runtime (or first available option).
	type optSync struct {
		rev uint64
		cur string
	}
	ui.Watch(func() optSync {
		return optSync{rev: rev.Get(), cur: projSig.Get()}
	}, func(_, _ optSync) {
		opts := options.Peek()
		cur := chosenKey.Peek()
		for _, o := range opts {
			if o.key == cur {
				return
			}
		}
		for _, o := range opts {
			if o.online {
				chosenKey.Set(o.key)
				return
			}
		}
		if len(opts) > 0 {
			chosenKey.Set(opts[0].key)
		} else {
			chosenKey.Set("")
		}
	})

	selected := ui.NewMemo(func() sessionOption {
		key := chosenKey.Get()
		for _, choice := range options.Get() {
			if choice.key == key {
				return choice
			}
		}
		return sessionOption{}
	})

	quotes := ui.NewMemoFunc(func() []widget.CodeQuote {
		_ = p.quoteRev.Get()
		return p.quotesForProject(targetProj.Get().ID)
	}, slices.Equal)

	canSend := ui.NewMemo(func() bool {
		pr := targetProj.Get()
		hasContent := strings.TrimSpace(body.Get()) != "" || len(quotes.Get()) > 0
		return !busy.Get() && pr.connected && pr.ID != "" && pr.Online && selected.Get().online && hasContent
	})
	inputBlocked := func() bool {
		pr := targetProj.Get()
		return busy.Get() || !pr.connected || pr.ID == "" || !pr.Online || !selected.Get().online
	}

	submit := func() {
		if !ui.Untrack(canSend.Get) {
			return
		}
		projectID := targetProj.Peek().ID
		before := body.Peek()
		attached := slices.Clone(ui.Untrack(quotes.Get))
		payload := widget.FormatCodeQuotes(attached, before)
		if payload == "" {
			return
		}
		busy.Set(true)
		failed.Set(false)
		targetMenuOpen.Set(false)
		projectMenuOpen.Set(false)
		target := selected.Peek().target
		target.Model = modelOverride.Peek()
		target.Effort = effortOverride.Peek()
		start(projectID, target, payload, func(j protocol.Task, err error) {
			if !active {
				return
			}
			busy.Set(false)
			if err != nil || j.ID == "" {
				failed.Set(true)
				return
			}
			if body.Peek() == before {
				body.Set("")
			}
			p.clearSubmittedQuotes(projectID, attached)
			p.openSession(j.ID)
		})
	}

	selectProject := func(id string) {
		projSig.Set(id)
		projectMenuOpen.Set(false)
		if rt != nil && ui.Untrack(rt.Path) == route.NewSession {
			rt.Replace(route.NewSessionIn(id))
		}
	}

	ui.Column().Key("new-session-page").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		// Upper empty conversation canvas.
		ui.ScrollView().Key("new-session-canvas").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.MinHeight(s.Percent(100)),
				s.Align(s.Center), s.Justify(s.Center),
				s.Padding(32, widget.Gutter, 24, widget.Gutter),
			).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.MaxWidth(460), s.Align(s.Center), s.Gap(14)).Children(func() {
					ui.Box().Style(
						s.Width(40), s.Height(40), s.Radius(11),
						s.Align(s.Center), s.Justify(s.Center),
						s.Background(theme.Panel), s.BorderWidth(1), s.BorderColor(theme.Divider),
					).Children(func() {
						ui.Icon(icon.Folder).Style(s.Width(18), s.Height(18), s.TextColor(theme.TextMuted))
					})

					ui.Dynamic(func() {
						pr := targetProj.Get()
						switch {
						case !pr.connected:
							ui.Column().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
								ui.Text(locales.OfflineTitle()).Style(theme.FontSize(16), s.FontWeight(600), s.TextColor(theme.Text), s.TextAlign(s.Center))
								widget.Button(locales.OpenSettings(), widget.PlainButton, false, func() {
									p.open(route.SettingsSection(route.SettingsServer))
								})
							})
						case pr.ID == "":
							ui.Column().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
								ui.Text(locales.ProjectsEmpty()).Style(theme.FontSize(15), s.FontWeight(500), s.TextColor(theme.TextMuted), s.TextAlign(s.Center))
								widget.Button(locales.ProjectAdd(), widget.PrimaryButton, false, func() {
									p.open(route.NewProject)
								})
							})
						default:
							ui.Column().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
								ui.Text(pr.Name).Style(theme.FontSize(18), s.FontWeight(600), s.TextColor(theme.Text), s.TextAlign(s.Center))
								sub := pr.Path
								if pr.Machine != "" {
									if sub != "" {
										sub += " · " + pr.Machine
									} else {
										sub = pr.Machine
									}
								}
								if sub != "" {
									ui.Text(sub).Style(s.Font("monospace"), theme.FontSize(12), s.TextColor(theme.TextFaint), s.TextAlign(s.Center))
								}
							})
							if !pr.Online {
								ui.Row().Style(s.Padding(6, 0, 0, 0)).Children(func() {
									widget.Note(locales.ProjectFilesOfflineTitle())
								})
							} else if len(options.Get()) == 0 {
								ui.Column().Style(s.Align(s.Center), s.Gap(8), s.Padding(6, 0, 0, 0)).Children(func() {
									widget.Note(locales.SessionNoRuntimes())
									widget.Button(locales.OpenMachinesInSettings(), widget.PlainButton, busy.Get, func() {
										p.open(route.SettingsSection(route.SettingsMachines))
									})
								})
							}
						}
					})
				})
			})
		})

		// Error notice above composer when launch fails.
		ui.Show(failed.Get, func() {
			ui.Row().Style(s.Justify(s.Center), s.Padding(0, widget.Gutter, 8, widget.Gutter), s.NoShrink(true)).Children(func() {
				ui.Text(locales.ProjectSessionFailed()).Style(theme.FontSize(12.5), s.TextColor(theme.Danger))
			})
		})

		// Direct chat composer (matches widget.Composer visual language).
		ui.Row().Key("new-session-composer").Style(
			s.Justify(s.Center), s.Padding(0, widget.Gutter, 16, widget.Gutter), s.NoShrink(true),
		).Children(func() {
			box := ui.Column().Style(
				s.Grow(1), s.MinWidth(0), s.MaxWidth(widget.ReadW), s.Radius(20), s.Cursor(s.CursorText),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Shadow: true}),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					base := []s.BoxShadow{{Spread: 1, Color: pal.Text.Alpha(0.1), Inset: true}}
					focused := []s.BoxShadow{{Spread: 1, Color: pal.Text.Alpha(0.18), Inset: true}}
					if !pal.Dark {
						outer := []s.BoxShadow{
							{Y: 4, Blur: 16, Color: s.RGBA(0, 0, 0, 0.05)},
							{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.03)},
						}
						base = append(base, outer...)
						focused = append(focused, outer...)
					}
					return s.Of(
						s.Background(pal.Composer),
						s.Shadow(base),
						s.FocusWithin(s.Shadow(focused)),
					)
				}),
			)
			size := box.Size()
			showMachine := ui.NewMemo(func() bool { return size.Get().Width >= 560 })
			box.Children(func() {
				widget.CodeQuoteStrip(quotes.Get, func(q widget.CodeQuote) {
					loc := route.FileTabAt(q.MachineID, q.FilePath, q.StartLine, 1)
					if p.openTab != nil {
						p.openTab(loc)
						return
					}
					if p.open != nil {
						p.open(loc)
					}
				}, func(quoteID string) {
					p.removeQuote(targetProj.Peek().ID, quoteID)
				})
				in := ui.TextAreaBase(body).Lines(1, 9).Placeholder(locales.ProjectSessionPrompt()).ReadOnly(busy.Get).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter && (k.Mods == 0 || k.Mods == ui.Cmd) {
							if !ui.Untrack(inputBlocked) {
								submit()
							}
							return true
						}
						return false
					})
				in.Key("in").Label(locales.ProjectSessionPrompt()).Style(
					s.Padding(14, 16, 6, 16), theme.FontSize(13), s.LineHeight(1.5),
				)
				in.AutoFocus()

				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(2, 8, 8, 12)).Children(func() {
					// Left: Runtime/Bot picker pill + Project picker pill + Machine indicator.
					ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0), s.Shrink(1), s.Overflow(s.Clip)).Children(func() {
						p.targetPill(options, selected, chosenKey, targetMenuOpen, busy)
						p.projectPill(allProjects, targetProj, projectMenuOpen, busy, selectProject)
						ui.Show(func() bool { return showMachine.Get() && targetProj.Get().Machine != "" }, func() {
							widget.MetaItem(
								func() *ui.SVG { return icon.Machine },
								func() string { return targetProj.Get().Machine },
								s.MaxWidth(180),
							)
						})
					})

					ui.Spacer()

					// Right: separate Model and Effort pickers + round Send button.
					widget.SessionConfigChip(widget.SessionConfigSpec{
						Model: func() widget.RuntimeModel {
							sel := selected.Get()
							def := sel.defaults
							if def.Runtime == "" {
								return widget.RuntimeModel{}
							}
							modOv := modelOverride.Get()
							effOv := effortOverride.Get()
							return widget.RuntimeModel{
								Runtime:        def.Runtime,
								Model:          cmp.Or(modOv, def.Model),
								Effort:         cmp.Or(effOv, def.Effort),
								DefaultModel:   def.Model,
								DefaultEffort:  def.Effort,
								ModelOverride:  modOv != "",
								EffortOverride: effOv != "",
							}
						},
						Models: func() []protocol.ModelInfo {
							_ = rev.Get()
							pr := targetProj.Get()
							sel := selected.Get()
							if pr.ID == "" || sel.defaults.Runtime == "" {
								return nil
							}
							return p.rem.RuntimeModels(pr.MachineID, pr.Machine, sel.defaults.Runtime)
						},
						Editable: func() bool {
							pr := targetProj.Get()
							sel := selected.Get()
							return !busy.Get() && pr.connected && pr.ID != "" && sel.defaults.Runtime.SupportsSessionConfig()
						},
						Apply: func(configID acp.SessionConfigID, value string, done func(error)) {
							switch configID {
							case protocol.ConfigModel:
								modelOverride.Set(value)
								if curEff := effortOverride.Peek(); curEff != "" {
									pr := targetProj.Peek()
									sel := selected.Peek()
									models := p.rem.RuntimeModels(pr.MachineID, pr.Machine, sel.defaults.Runtime)
									effModel := cmp.Or(value, sel.defaults.Model)
									if nextEff, changed := protocol.ReconcileEffort(models, effModel, curEff); changed {
										effortOverride.Set(nextEff)
									}
								}
							case protocol.ConfigEffort:
								effortOverride.Set(value)
							}
							if done != nil {
								done(nil)
							}
						},
						HideNote: true,
					})
					newSessionSendButton(canSend.Get, busy.Get, submit)
				})
			})
		})
	})
}

func (p *Page) targetPill(
	options *ui.Memo[[]sessionOption],
	selected *ui.Memo[sessionOption],
	chosenKey *ui.Signal[string],
	open *ui.Signal[bool],
	busy *ui.Signal[bool],
) {
	ui.Show(func() bool { return len(options.Get()) > 0 }, func() {
		trigger := ui.ButtonBase().Key("target-pill").Label(func() string {
			return selected.Get().label()
		}).Disabled(busy.Get).Style(
			s.Height(24), s.Padding(0, 7), s.Radius(6), s.Gap(5), s.Align(s.Center),
			s.NoShrink(true), s.MaxWidth(220), s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				if open.Get() {
					return s.Background(pal.RowSelected)
				}
				return s.Of(s.Hover(s.Background(pal.RowHover)), s.Pressed(s.Background(pal.RowSelected)))
			}),
		).OnClick(func() {
			open.Set(!open.Peek())
		})
		trigger.Children(func() {
			ui.Icon(func() *ui.SVG {
				sel := selected.Get()
				if sel.defaults.Runtime != "" {
					return icon.Runtime(sel.defaults.Runtime)
				}
				return icon.Bot
			}).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(theme.TextMuted))
			ui.Text(func() string {
				sel := selected.Get()
				if sel.name == "" {
					return locales.ProjectSessionTarget()
				}
				return sel.name
			}).Style(
				theme.FontSize(12), s.FontWeight(500), s.TextColor(theme.Text),
				s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
			ui.Icon(icon.Chevron).Style(
				s.Width(9), s.Height(9), s.TextColor(theme.TextFaint), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					if open.Get() {
						return s.Rotate(90)
					}
					return s.Rotate(-90)
				}),
			)
		})

		ui.PopoverBase(trigger, open, func(panel ui.Element) {
			panel.Key("target-popover").Label(locales.ProjectSessionTarget()).Style(
				s.Width(296), s.Padding(8), s.Gap(4), s.Radius(12),
				s.Background(theme.Popover), theme.Floating(),
			)
			ui.Dynamic(func() {
				opts := options.Get()
				curKey := chosenKey.Get()
				var runtimes, bots []sessionOption
				for _, o := range opts {
					if o.isBot {
						bots = append(bots, o)
					} else {
						runtimes = append(runtimes, o)
					}
				}
				if len(runtimes) > 0 {
					popoverGroupTitle(locales.FieldAgentCLIs())
					for _, o := range runtimes {
						opt := o
						popoverOptionRow(opt.key, opt.label(), icon.Runtime(opt.defaults.Runtime), opt.name, opt.detail, opt.online, curKey == opt.key, func() {
							chosenKey.Set(opt.key)
							open.Set(false)
						})
					}
				}
				if len(bots) > 0 {
					popoverGroupTitle(locales.NavBots())
					for _, o := range bots {
						opt := o
						svg := icon.Bot
						if opt.defaults.Runtime != "" {
							svg = icon.Runtime(opt.defaults.Runtime)
						}
						popoverOptionRow(opt.key, opt.label(), svg, opt.name, opt.detail, opt.online, curKey == opt.key, func() {
							chosenKey.Set(opt.key)
							open.Set(false)
						})
					}
				}
				ui.Box().Style(s.Height(1), s.Margin(4, 4), s.Background(theme.Divider))
				ui.ButtonBase().Key("popover-manage-bots").Label(locales.ManageBots()).Style(
					s.Height(28), s.Padding(0, 8), s.Radius(7), s.Gap(8), s.Align(s.Center), s.Justify(s.Start), s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						pal := theme.For()
						return s.Of(s.TextColor(pal.TextMuted), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)))
					}),
				).OnClick(func() {
					open.Set(false)
					p.open(route.SettingsSection(route.SettingsBots))
				}).Children(func() {
					ui.Icon(icon.Gear).Style(s.Width(12), s.Height(12), s.NoShrink(true))
					ui.Text(locales.ManageBots()).Style(theme.FontSize(12), s.SingleLine(true))
				})
			})
		})
	})
}

func (p *Page) projectPill(
	allProjects *ui.Memo[[]protocol.Project],
	targetProj *ui.Memo[sessionProject],
	open *ui.Signal[bool],
	busy *ui.Signal[bool],
	onPick func(id string),
) {
	ui.Show(func() bool { return targetProj.Get().ID != "" }, func() {
		ui.Show(func() bool { return len(allProjects.Get()) > 1 }, func() {
			trigger := ui.ButtonBase().Key("project-pill").Label(func() string {
				return targetProj.Get().Name
			}).Disabled(busy.Get).Style(
				s.Height(24), s.Padding(0, 7), s.Radius(6), s.Gap(5), s.Align(s.Center),
				s.NoShrink(true), s.MaxWidth(180), s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					if open.Get() {
						return s.Background(pal.RowSelected)
					}
					return s.Of(s.Hover(s.Background(pal.RowHover)), s.Pressed(s.Background(pal.RowSelected)))
				}),
			).OnClick(func() {
				open.Set(!open.Peek())
			})
			trigger.Children(func() {
				ui.Icon(icon.Folder).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(theme.TextMuted))
				ui.Text(func() string { return targetProj.Get().Name }).Style(
					theme.FontSize(12), s.TextColor(theme.TextMuted),
					s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
				)
				ui.Icon(icon.Chevron).Style(
					s.Width(9), s.Height(9), s.TextColor(theme.TextFaint), s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						if open.Get() {
							return s.Rotate(90)
						}
						return s.Rotate(-90)
					}),
				)
			})

			ui.PopoverBase(trigger, open, func(panel ui.Element) {
				panel.Key("project-popover").Label(locales.TaskFieldProject()).Style(
					s.Width(280), s.Padding(8), s.Gap(2), s.Radius(12),
					s.Background(theme.Popover), theme.Floating(),
				)
				ui.Dynamic(func() {
					curID := targetProj.Get().ID
					popoverGroupTitle(locales.NavProjects())
					for _, pr := range allProjects.Get() {
						item := pr
						label := item.Name
						if !item.Online {
							label += " · " + locales.Offline()
						}
						popoverOptionRow("proj-"+item.ID, label, icon.Folder, item.Name, item.Machine, item.Online, curID == item.ID, func() {
							onPick(item.ID)
						})
					}
				})
			})
		}, func() {
			widget.MetaItem(
				func() *ui.SVG { return icon.Folder },
				func() string { return targetProj.Get().Name },
				s.MaxWidth(180),
			)
		})
	})
}

func popoverGroupTitle(title string) {
	ui.Text(title).Style(
		theme.FontSize(11), s.FontWeight(600), s.TextColor(theme.TextFaint),
		s.Padding(4, 8, 2, 8), s.SingleLine(true),
	)
}

func popoverOptionRow(key, label string, svg *ui.SVG, name, detail string, online, selected bool, onClick func()) {
	ui.ButtonBase().Key(key).Label(label).Style(
		s.MinHeight(30), s.Padding(4, 8), s.Radius(7), s.Gap(8), s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if selected {
				return s.Of(s.Background(pal.RowSelected), s.TextColor(pal.Text))
			}
			return s.Of(s.TextColor(pal.Text), s.Hover(s.Background(pal.RowHover)))
		}),
	).OnClick(onClick).Children(func() {
		ui.Icon(svg).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextMuted), s.NoShrink(true))
		ui.Text(name).Style(
			theme.FontSize(12.5), s.FontWeight(500), s.TextColor(theme.Text),
			s.SingleLine(true), s.Ellipsis("…"), s.NoShrink(true), s.MaxWidth(150),
		)
		if detail != "" {
			ui.Text(detail).Style(
				theme.FontSize(11.5), s.TextColor(theme.TextFaint),
				s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			)
		} else {
			ui.Spacer()
		}
		if !online {
			ui.Text(locales.Offline()).Style(theme.FontSize(11), s.TextColor(theme.TextFaint), s.SingleLine(true), s.NoShrink(true))
		}
		if selected {
			widget.Dot(widget.MarkAccent)
		}
	})
}

func newSessionSendButton(ready, busy func() bool, send func()) {
	b := ui.ButtonBase().Key("send").Label(locales.ProjectSessionStart()).Tooltip(locales.SendTip()).
		Disabled(func() bool { return !ready() }).Style(
		s.Width(28), s.Height(28), s.Radius(14), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true}),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if ready() {
				return s.Of(
					s.Background(pal.Primary), s.TextColor(pal.OnPrimary),
					s.Hover(s.Background(pal.Primary.Mix(pal.Card, 0.15))),
				)
			}
			return s.Of(s.Background(pal.Chip), s.TextColor(pal.TextFaint))
		}),
	).Children(func() {
		ui.Show(busy, func() {
			widget.StatusIcon("running", false, 13)
		}, func() {
			ui.Icon(icon.Send).Style(s.Width(13), s.Height(13))
		})
	})
	b.OnClick(func() {
		if ready() {
			send()
		}
	})
}
