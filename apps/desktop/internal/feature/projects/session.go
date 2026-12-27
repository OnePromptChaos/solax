package projects

import (
	"cmp"
	"slices"
	"strings"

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
	defaults protocol.RuntimeModel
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
	var (
		out      []sessionOption
		runtimes map[protocol.Kind][]protocol.ModelInfo
	)
	for _, m := range machines {
		if m.ID != pr.MachineID {
			continue
		}
		runtimes = make(map[protocol.Kind][]protocol.ModelInfo, len(m.Runtimes))
		for _, rt := range m.Runtimes {
			runtimes[rt.Kind] = rt.Models
			if !rt.OK {
				continue
			}
			out = append(out, sessionOption{
				key:      "runtime:" + string(rt.Kind),
				name:     string(rt.Kind),
				detail:   rt.Version,
				online:   m.Online && m.State == protocol.MachineApproved,
				target:   remote.SessionTarget{Runtime: rt.Kind},
				defaults: protocol.RuntimeModel{Runtime: rt.Kind},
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
			modelLabel := b.Model
			if info, ok := protocol.FindModel(runtimes[b.Runtime], b.Model); ok && info.Name != "" {
				modelLabel = info.Name
			}
			if detail != "" {
				detail += " · " + modelLabel
			} else {
				detail = modelLabel
			}
		}
		out = append(out, sessionOption{
			key:      "bot:" + b.ID,
			name:     b.Name,
			detail:   detail,
			isBot:    true,
			online:   b.Online,
			target:   remote.SessionTarget{BotID: b.ID},
			defaults: protocol.RuntimeModel{Runtime: b.Runtime, Model: b.Model, Effort: b.Effort},
		})
	}
	return out
}

type startSession func(projectID string, target remote.SessionTarget, body string, images []acp.ContentBlockImage, done func(protocol.Task, error))

type sessionProject struct {
	protocol.Project
	connected bool
}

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
	filesRev := widget.Track(p.rem.Files())
	images := p.images
	if images == nil {
		images = widget.NewImageStore()
	}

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
		images.ClearAll()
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
		_ = p.quotes.Rev()
		return p.quotesForProject(targetProj.Get().ID)
	}, slices.Equal)
	hasImages := ui.NewMemo(func() bool {
		_ = images.Rev()
		return images.Has(targetProj.Get().ID)
	})

	targetReady := func() bool {
		pr := targetProj.Get()
		return pr.connected && pr.ID != "" && pr.Online && selected.Get().online
	}
	canSend := ui.NewMemo(func() bool {
		hasContent := strings.TrimSpace(body.Get()) != "" || len(quotes.Get()) > 0 || hasImages.Get()
		return !busy.Get() && targetReady() && hasContent
	})

	submit := func() {
		if !ui.Untrack(canSend.Get) {
			return
		}
		projectID := targetProj.Peek().ID
		before := body.Peek()
		attached := slices.Clone(ui.Untrack(quotes.Get))
		pendingImgs := images.List(projectID)
		imageBlocks := images.Blocks(projectID)
		payload := widget.FormatCodeQuotes(attached, before)
		if payload == "" && len(imageBlocks) == 0 {
			return
		}
		busy.Set(true)
		failed.Set(false)
		targetMenuOpen.Set(false)
		projectMenuOpen.Set(false)
		sel := selected.Peek()
		target := sel.target
		target.Model = modelOverride.Peek()
		target.Effort = effortOverride.Peek()
		if sel.defaults.Runtime != "" && target.Effort != "" {
			pr := targetProj.Peek()
			models := p.rem.RuntimeModels(pr.MachineID, pr.Machine, sel.defaults.Runtime)
			effModel := cmp.Or(target.Model, sel.defaults.Model)
			if nextEff, changed := protocol.ReconcileEffort(models, effModel, target.Effort); changed {
				target.Effort = nextEff
			}
		}
		start(projectID, target, payload, imageBlocks, func(j protocol.Task, err error) {
			if err == nil && j.ID != "" {
				p.clearSubmittedQuotes(projectID, attached)
				images.RemoveSent(projectID, pendingImgs)
			}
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
									p.OpenAddDialog("")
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

		ui.Show(failed.Get, func() {
			ui.Row().Style(s.Justify(s.Center), s.Padding(0, widget.Gutter, 8, widget.Gutter), s.NoShrink(true)).Children(func() {
				ui.Text(locales.ProjectSessionFailed()).Style(theme.FontSize(12.5), s.TextColor(theme.Danger))
			})
		})

		widget.Composer{
			Key:         "new-session-composer",
			Placeholder: locales.ProjectSessionPrompt(),
			SendLabel:   locales.ProjectSessionStart(),
			Draft:       body,
			Mentions: &widget.MentionSource{
				Items: func(query string) ([]widget.MentionItem, bool, string) {
					pr := targetProj.Get()
					if !pr.connected || pr.ID == "" || pr.MachineID == "" || pr.Path == "" {
						return nil, false, ""
					}
					if !pr.Online {
						return nil, false, locales.FilesLspOffline()
					}
					_ = filesRev.Get()
					entries, loading, errText := p.rem.WorkspaceFiles(pr.MachineID, pr.Path, query)
					return widget.MentionItemsFromWorkspace(entries), loading, errText
				},
			},
			MentionsEnabled: func() bool {
				pr := targetProj.Get()
				return pr.connected && pr.ID != "" && pr.MachineID != "" && pr.Path != ""
			},
			ReadOnly:      busy.Get,
			Busy:          busy.Get,
			Ready:         targetReady,
			Focus:         true,
			AllowCmdEnter: true,
			Quotes:        quotes.Get,
			OnOpenQuote: func(q widget.CodeQuote) {
				widget.OpenCodeQuote(q, p.openTab, p.open)
			},
			OnRemoveQuote: func(quoteID string) {
				p.removeQuote(targetProj.Peek().ID, quoteID)
			},
			Images:   images,
			ImageKey: func() string { return targetProj.Get().ID },
			Leading: func(size ui.Reader[ui.Size]) {
				showMachine := ui.NewMemo(func() bool { return size.Get().Width >= 560 })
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
			},
			Config: widget.SessionConfigSpec{
				Model: func() protocol.RuntimeModel {
					_ = rev.Get()
					sel := selected.Get()
					def := sel.defaults
					if def.Runtime == "" {
						return protocol.RuntimeModel{}
					}
					pr := targetProj.Get()
					var models []protocol.ModelInfo
					if pr.ID != "" {
						models = p.rem.RuntimeModels(pr.MachineID, pr.Machine, def.Runtime)
					}
					modOv := modelOverride.Get()
					effOv := effortOverride.Get()
					effModel := cmp.Or(modOv, def.Model)
					effEffort := cmp.Or(effOv, def.Effort)
					defEffort := def.Effort
					if nextEff, changed := protocol.ReconcileEffort(models, effModel, effEffort); changed {
						effEffort = nextEff
					}
					if nextDef, changed := protocol.ReconcileEffort(models, effModel, defEffort); changed {
						defEffort = nextDef
					}
					return protocol.RuntimeModel{
						Runtime:        def.Runtime,
						Model:          effModel,
						Effort:         effEffort,
						DefaultModel:   def.Model,
						DefaultEffort:  defEffort,
						ModelOverride:  modOv != "",
						EffortOverride: effOv != "" && effEffort != "",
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
							if !protocol.ModelSupportsEffort(sel.defaults.Runtime, models, effModel) {
								effortOverride.Set("")
							} else if nextEff, changed := protocol.ReconcileEffort(models, effModel, curEff); changed {
								effDef, _ := protocol.ReconcileEffort(models, effModel, sel.defaults.Effort)
								if nextEff == "" || nextEff == effDef {
									effortOverride.Set("")
								} else {
									effortOverride.Set(nextEff)
								}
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
			},
			Send: func(string) { submit() },
		}.View()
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
