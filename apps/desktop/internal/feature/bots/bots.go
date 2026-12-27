package bots

import (
	"context"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/tasklist"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Page struct {
	rem      *remote.State
	confirm  *widget.Confirm
	open     func(loc string)
	resetSeq *ui.Signal[int]
	embID    *ui.Signal[string]
	embNew   *ui.Signal[bool]
	form     form
	draft    draft
	effort   choice[string]
	limit    choice[int]
}

type form struct {
	name, machine, runtime, model, effort, desc, instructions *ui.Signal[string]
	limit                                                     *ui.Signal[int]
	busy                                                      *ui.Signal[bool]
}

func newForm() form {
	return form{
		name:         ui.NewSignal(""),
		machine:      ui.NewSignal(""),
		runtime:      ui.NewSignal(""),
		model:        ui.NewSignal(""),
		effort:       ui.NewSignal(""),
		desc:         ui.NewSignal(""),
		instructions: ui.NewSignal(""),
		limit:        ui.NewSignal(defaultLimit),
		busy:         ui.NewSignal(false),
	}
}

func (f *form) clear(keepMachine string) {
	f.name.Set("")
	f.machine.Set(keepMachine)
	f.runtime.Set("")
	f.model.Set("")
	f.effort.Set("")
	f.desc.Set("")
	f.instructions.Set("")
	f.limit.Set(defaultLimit)
	f.busy.Set(false)
}

type choice[T comparable] struct {
	bot   string
	base  *ui.Signal[T]
	value *ui.Signal[T]
	busy  *ui.Signal[bool]
}

func newChoice[T comparable]() choice[T] {
	var zero T
	return choice[T]{
		base:  ui.NewSignal(zero),
		value: ui.NewSignal(zero),
		busy:  ui.NewSignal(false),
	}
}

func (ch *choice[T]) reset() {
	var zero T
	ch.bot = ""
	ch.base.Set(zero)
	ch.value.Set(zero)
	ch.busy.Set(false)
}

func (ch *choice[T]) sync(botID string, cur T) {
	if ch.bot != botID || (ch.value.Peek() == ch.base.Peek() && ch.base.Peek() != cur && !ch.busy.Peek()) {
		ch.bot = botID
		ch.base.Set(cur)
		ch.value.Set(cur)
	}
}

type draft struct {
	bot       string
	baseModel *ui.Signal[string]
	model     *ui.Signal[string]
	baseDesc  *ui.Signal[string]
	desc      *ui.Signal[string]
	baseInstr *ui.Signal[string]
	instr     *ui.Signal[string]
	busy      *ui.Signal[bool]
}

func newDraft() draft {
	return draft{
		baseModel: ui.NewSignal(""),
		model:     ui.NewSignal(""),
		baseDesc:  ui.NewSignal(""),
		desc:      ui.NewSignal(""),
		baseInstr: ui.NewSignal(""),
		instr:     ui.NewSignal(""),
		busy:      ui.NewSignal(false),
	}
}

func (d *draft) reset() {
	d.bot = ""
	d.baseModel.Set("")
	d.model.Set("")
	d.baseDesc.Set("")
	d.desc.Set("")
	d.baseInstr.Set("")
	d.instr.Set("")
	d.busy.Set(false)
}

func (d *draft) sync(b protocol.Bot) {
	if d.bot != b.ID {
		d.bot = b.ID
		d.baseModel.Set(b.Model)
		d.model.Set(b.Model)
		d.baseDesc.Set(b.Description)
		d.desc.Set(b.Description)
		d.baseInstr.Set(b.Instructions)
		d.instr.Set(b.Instructions)
		d.busy.Set(false)
		return
	}
	if d.busy.Peek() {
		return
	}
	if d.model.Peek() == d.baseModel.Peek() && d.baseModel.Peek() != b.Model {
		d.baseModel.Set(b.Model)
		d.model.Set(b.Model)
	}
	if d.desc.Peek() == d.baseDesc.Peek() && d.baseDesc.Peek() != b.Description {
		d.baseDesc.Set(b.Description)
		d.desc.Set(b.Description)
	}
	if d.instr.Peek() == d.baseInstr.Peek() && d.baseInstr.Peek() != b.Instructions {
		d.baseInstr.Set(b.Instructions)
		d.instr.Set(b.Instructions)
	}
}

func (d *draft) dirty() bool {
	return d.model.Get() != d.baseModel.Get() ||
		d.desc.Get() != d.baseDesc.Get() ||
		d.instr.Get() != d.baseInstr.Get()
}

func (d *draft) revert() {
	d.model.Set(d.baseModel.Peek())
	d.desc.Set(d.baseDesc.Peek())
	d.instr.Set(d.baseInstr.Peek())
}

func New(rem *remote.State, confirm *widget.Confirm, open func(loc string)) *Page {
	return &Page{
		rem:      rem,
		confirm:  confirm,
		open:     open,
		resetSeq: ui.NewSignal(0),
		embID:    ui.NewSignal(""),
		embNew:   ui.NewSignal(false),
		form:     newForm(),
		draft:    newDraft(),
		effort:   newChoice[string](),
		limit:    newChoice[int](),
	}
}

func (p *Page) Reset() {
	p.form.clear("")
	p.draft.reset()
	p.effort.reset()
	p.limit.reset()
	p.embID.Set("")
	p.embNew.Set(false)
	p.resetSeq.Update(func(n int) int { return n + 1 })
}

type syncKey struct {
	rev   uint64
	reset int
	id    string
}

type viewKey struct {
	id     string
	create bool
}

func (p *Page) View(r *ui.Route) {
	r.Title(locales.NavBots())
	rev := widget.Track(p.rem)
	rt := widget.Router()
	query := func(key string) string {
		if rt != nil && rt.Path() == route.Bots {
			return rt.Query(key)
		}
		return r.Query(key)
	}
	p.watchSync(rev, func() string { return query("id") }, func() {
		if rt != nil {
			rt.Replace(route.Bots)
		}
	})
	ui.Watch(func() string { return query("machine") }, func(machine, _ string) {
		if machine != "" {
			p.form.machine.Set(machine)
		}
	})

	nav := botNav{
		embedded: false,
		toList:   func() { p.open(route.Bots) },
		toNew:    func() { p.open(route.NewBot) },
		toBot:    func(id string) { p.open(route.Bot(id)) },
		afterAdd: func(id string) {
			if rt != nil && ui.Untrack(func() string { return rt.Query("new") }) != "" {
				rt.Replace(route.Bot(id))
			}
		},
		afterRemove: func(id string) {
			if rt != nil && ui.Untrack(func() string { return rt.Query("id") }) == id {
				rt.Replace(route.Bots)
			}
		},
		leaveNew: func() {
			if rt != nil && rt.CanGoBack() {
				rt.Back()
				return
			}
			p.open(route.Bots)
		},
	}

	ui.DynamicOn(func() viewKey {
		return viewKey{id: query("id"), create: query("new") != ""}
	}, func(k viewKey) {
		switch {
		case k.create:
			p.newView(rev, nav)
		case k.id != "":
			p.botView(rev, k.id, nav)
		default:
			p.listView(rev, nav)
		}
	})
}

func (p *Page) EmbeddedView() {
	rev := widget.Track(p.rem)
	p.watchSync(rev, p.embID.Get, func() { p.embID.Set("") })
	nav := botNav{
		embedded: true,
		toList: func() {
			p.embNew.Set(false)
			p.embID.Set("")
		},
		toNew: func() {
			p.embID.Set("")
			p.embNew.Set(true)
		},
		toBot: func(id string) {
			p.embNew.Set(false)
			p.embID.Set(id)
		},
		afterAdd: func(id string) {
			p.embNew.Set(false)
			p.embID.Set(id)
		},
		afterRemove: func(id string) {
			if p.embID.Peek() == id {
				p.embID.Set("")
			}
		},
		leaveNew: func() {
			p.embNew.Set(false)
		},
	}

	ui.DynamicOn(func() viewKey {
		return viewKey{id: p.embID.Get(), create: p.embNew.Get()}
	}, func(k viewKey) {
		switch {
		case k.create:
			p.newView(rev, nav)
		case k.id != "":
			p.botView(rev, k.id, nav)
		default:
			p.listView(rev, nav)
		}
	})
}

func (p *Page) watchSync(rev *ui.Signal[uint64], getID func() string, onMissing func()) {
	ui.Watch(func() syncKey {
		return syncKey{rev: rev.Get(), reset: p.resetSeq.Get(), id: getID()}
	}, func(sk, _ syncKey) {
		if sk.id == "" {
			return
		}
		b, ok := p.rem.BotByID(sk.id)
		if !ok {
			if p.rem.Loaded() && onMissing != nil {
				onMissing()
			}
			return
		}
		p.draft.sync(b)
		p.effort.sync(b.ID, b.Effort)
		p.limit.sync(b.ID, limitOf(b))
	})
}

type botNav struct {
	embedded    bool
	toList      func()
	toNew       func()
	toBot       func(id string)
	afterAdd    func(id string)
	afterRemove func(id string)
	leaveNew    func()
}

func limitOf(b protocol.Bot) int { return max(b.MaxConcurrent, 1) }

const (
	modelW   = 140
	machineW = 120
	loadW    = 72
)

func (p *Page) listView(rev *ui.Signal[uint64], nav botNav) {
	narrow := ui.NewMemo(widget.Narrow)
	widget.RenderPage(nav.embedded, widget.PageSpec{
		Icon: icon.Bot, Title: locales.NavBots(), Sub: locales.RosterHelp(),
		Count: func() string { _ = rev.Get(); return text.Count(len(p.rem.Bots())) },
		Actions: func() {
			widget.IconButton(icon.Reload, locales.Refresh(), p.rem.ReloadSetup)
			widget.Button(locales.NewBot(), widget.PrimaryButton, false, nav.toNew)
		},
	}, func() {
		ui.Dynamic(func() {
			_ = rev.Get()
			bots := p.rem.Bots()
			if len(bots) == 0 {
				widget.Card(func() { widget.Note(locales.BotsEmpty()) })
				return
			}
			load := p.load()
			wide := !narrow.Get()
			cols := []widget.Caption{{Text: locales.FieldModel(), W: modelW}}
			if wide {
				cols = append(cols, widget.Caption{Text: locales.FieldMachine(), W: machineW})
			}
			cols = append(cols, widget.Caption{Text: locales.ColRunning(), W: loadW, End: true})

			widget.Group("bots", widget.GroupSpec{Title: locales.FieldName(), Cols: cols}, func() {
				for _, b := range bots {
					p.item(b, load, wide, nav)
				}
			})
		})
	})
}

type work struct{ running, queued int }

func (p *Page) load() map[string]work {
	out := map[string]work{}
	for _, j := range p.rem.Tasks() {
		id := p.taskBotID(j)
		if id == "" {
			continue
		}
		w := out[id]
		switch j.State {
		case protocol.TaskRunning:
			w.running++
		case protocol.TaskQueued:
			w.queued++
		default:
			continue
		}
		out[id] = w
	}
	return out
}

func (p *Page) item(b protocol.Bot, load map[string]work, wide bool, nav botNav) {
	label := p.rem.BotLabel(b)
	widget.Item(b.ID, label, func() { nav.toBot(b.ID) }, func() {
		widget.Emblem(icon.Runtime(b.Runtime), b.Online, widget.EmblemRow)
		name := b.Name
		if !wide {
			name = label
		}
		widget.Lines(name, nil, b.Description, locales.NoDescription())
		widget.Cell(modelW, false, func() {
			widget.ModelTextFor(
				protocol.RuntimeModel{Runtime: b.Runtime, Model: b.Model, Effort: b.Effort},
				p.rem.RuntimeModels(b.MachineID, b.Machine, b.Runtime),
			)
		})
		if wide {
			widget.Cell(machineW, false, func() {
				ui.Icon(icon.Machine).Style(s.Width(12), s.Height(12), s.TextColor(theme.TextFaint), s.NoShrink(true))
				widget.CellText(strings.TrimSuffix(machineLabel(p.rem.Machines(), b.MachineID), ".local"), true)
			})
		}
		widget.Cell(loadW, true, func() {
			if !b.Online {
				widget.CellText(locales.Offline(), true)
			} else {
				w, limit := load[b.ID], limitOf(b)
				widget.Slots(limit, w.running, false)
				widget.CellText(fmt.Sprintf("%d/%d", w.running, limit), false).Style(s.FontFeatures("tnum"))
			}
		})
	})
}

func (p *Page) botView(rev *ui.Signal[uint64], id string, nav botNav) {
	bot := func() protocol.Bot {
		_ = rev.Get()
		b, _ := p.rem.BotByID(id)
		return b
	}
	label := func() string { return p.rem.BotLabel(bot()) }

	type botEffortKey struct {
		rev        uint64
		model      string
		baseModel  string
		baseEffort string
	}
	ui.Watch(func() botEffortKey {
		return botEffortKey{
			rev:        rev.Get(),
			model:      strings.TrimSpace(p.draft.model.Get()),
			baseModel:  strings.TrimSpace(p.draft.baseModel.Get()),
			baseEffort: p.effort.base.Get(),
		}
	}, func(k, _ botEffortKey) {
		if p.effort.busy.Peek() {
			return
		}
		b, ok := p.rem.BotByID(id)
		if !ok {
			return
		}
		next := k.baseEffort
		if k.model != k.baseModel {
			models := p.rem.RuntimeModels(b.MachineID, b.Machine, b.Runtime)
			next = reconcileBotEffort(b.Runtime, models, k.model, k.baseEffort)
		}
		if p.effort.value.Peek() != next {
			p.effort.value.Set(next)
		}
	})

	widget.RenderPage(nav.embedded, widget.PageSpec{
		Icon: icon.Bot, TitleFunc: label, Parent: locales.NavBots(), ToParent: nav.toList,
		Lead: func() {
			ui.Dynamic(func() {
				b := bot()
				widget.Emblem(icon.Runtime(b.Runtime), b.Online, widget.EmblemPage)
			})
		},
		Facts: func() {
			ui.Dynamic(func() {
				b := bot()
				facts := []func(){
					func() { widget.Fact(icon.Runtime(b.Runtime), string(b.Runtime), false) },
					func() { widget.FactLink(icon.Machine, b.Machine, func() { p.open(route.Machine(b.MachineID)) }) },
				}
				widget.Facts(b.Online, facts...)
			})
		},
		Float: func() {
			ui.Show(p.draft.dirty, func() {
				widget.SaveBar(p.draft.busy.Get, p.draft.revert, func() { p.saveDraft(bot()) })
			})
		},
	}, func() {
		p.nowView(rev, bot)
		widget.Section("routing", widget.SectionSpec{Title: locales.SectionRouting()}, func() {
			widget.StackRow("desc", locales.FieldDesc(), locales.FieldDescHelp(), func() {
				widget.TextArea(p.draft.desc, locales.FieldDescPlaceholder(), 52)
			})
		})

		widget.Section("session", widget.SectionSpec{Title: locales.SectionSession(), Note: locales.SessionNote()}, func() {
			widget.Row("model", locales.FieldModel(), "", func() {
				ui.Row().Style(s.Width(widget.FieldW)).Children(func() {
					ui.Dynamic(func() {
						b := bot()
						models := p.rem.RuntimeModels(b.MachineID, b.Machine, b.Runtime)
						widget.ModelField(p.draft.model, models, widget.DefaultModelLabel(models))
					})
				})
			})
			ui.Show(func() bool {
				b := bot()
				if b.Runtime == "" {
					return false
				}
				models := p.rem.RuntimeModels(b.MachineID, b.Machine, b.Runtime)
				return protocol.ModelSupportsEffort(b.Runtime, models, strings.TrimSpace(p.draft.model.Get()))
			}, func() {
				widget.Row("effort", locales.FieldEffort(), "", func() {
					ui.Dynamic(func() {
						b := bot()
						models := p.rem.RuntimeModels(b.MachineID, b.Machine, b.Runtime)
						curModel := strings.TrimSpace(p.draft.model.Get())
						keepCur := ""
						if curModel == strings.TrimSpace(p.draft.baseModel.Get()) {
							keepCur = p.effort.base.Get()
						}
						ui.Row().Style(s.Width(widget.FieldW)).Children(func() {
							widget.Choose(p.effort.value, effortChoices(b.Runtime, models, curModel, keepCur), effortLabelFor(models, curModel), func(next string) {
								if next != p.effort.base.Peek() && !p.effort.busy.Peek() {
									p.saveEffort(bot())
								}
							})
						})
					})
				})
			})
			widget.StackRow("instructions", locales.FieldInstructions(), locales.FieldInstructionsHelp(), func() {
				widget.TextArea(p.draft.instr, locales.FieldInstructionsPlaceholder(), 120)
			})
		})

		ui.Dynamic(func() {
			_ = rev.Get()
			_, ended := tasklist.Split(p.tasksOf(id))
			tasklist.Recent(ended, projectTag, p.open)
		})

		widget.Section("remove", widget.SectionSpec{}, func() {
			ui.Dynamic(func() {
				name := label()
				widget.Row("remove", locales.RemoveTitle(name), locales.BotRemoveDetail(name), func() {
					widget.Button(locales.BotRemove(), widget.RemoveButton, false, func() { p.askRemove(id, name, nav) })
				})
			})
		})
	})
}

func (p *Page) taskBotID(j protocol.Task) string {
	if j.TargetKind == protocol.TargetDirect && j.BotID == "" && j.Bot == "" {
		return ""
	}
	if j.BotID != "" {
		return j.BotID
	}
	if j.Bot != "" {
		b, _ := p.rem.BotByName(j.Bot)
		return b.ID
	}
	return ""
}

func (p *Page) tasksOf(id string) []protocol.Task {
	return slices.DeleteFunc(slices.Clone(p.rem.Tasks()), func(j protocol.Task) bool { return p.taskBotID(j) != id })
}

func projectTag(j protocol.Task) (string, *ui.SVG) { return j.Project, icon.Folder }

func (p *Page) nowView(rev *ui.Signal[uint64], bot func() protocol.Bot) {
	active := func() []protocol.Task {
		_ = rev.Get()
		list, _ := tasklist.Split(p.tasksOf(bot().ID))
		return list
	}
	running := ui.NewMemo(func() bool { return tasklist.Running(active()) })
	tick := widget.Ticking(running.Get)

	widget.Section("now", widget.SectionSpec{Title: locales.SectionNow()}, func() {
		ui.Row().Key("load").Style(s.Gap(14), s.Align(s.Center), s.Padding(14, widget.SectionPad)).Children(func() {
			ui.Dynamic(func() {
				var w work
				for _, j := range active() {
					if j.State == protocol.TaskRunning {
						w.running++
					} else {
						w.queued++
					}
				}
				limit := p.limit.value.Get()
				widget.Slots(limit, w.running, true)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(locales.RunningOf(w.running, limit)).Style(theme.FontSize(13.5), s.FontWeight(600), s.TextColor(theme.Text), s.FontFeatures("tnum"))
					if w.queued > 0 {
						ui.Text(locales.QueuedTasks(w.queued)).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted))
					}
				})
			})
			ui.Text(locales.FieldMaxConcurrent()).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true), s.NoShrink(true))
			widget.Stepper(p.limit.value, 1, max(maxLimit, p.limit.base.Peek()), p.limit.busy.Get, func(int) {
				p.saveMaxConcurrent(bot())
			})
		})
		ui.Dynamic(func() { tasklist.Rows(active(), projectTag, tick, p.open) })
	})
}

func (p *Page) askRemove(id, name string, nav botNav) {
	p.confirm.Ask(widget.Question{
		Title: locales.BotRemoveQuestion(name), Detail: locales.BotRemoveDetail(name),
		Action: locales.BotRemove(), Destroy: true,
		Run: func() {
			p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
				return func() {
					if nav.afterRemove != nil {
						nav.afterRemove(id)
					}
					p.rem.ReloadSetup()
				}, c.DeleteBot(ctx, id)
			}, nil)
		},
	})
}

func (p *Page) saveEffort(b protocol.Bot) {
	ef := &p.effort
	id, value := b.ID, ef.value.Peek()
	ef.busy.Set(true)
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		updated, err := c.UpdateBot(ctx, id, protocol.UpdateBotRequest{Effort: &value})
		return func() {
			p.rem.UpsertBot(updated)
			if p.effort.bot == id {
				p.effort.base.Set(value)
				p.effort.value.Set(value)
			}
		}, err
	}, func(err error) {
		if p.effort.bot != id {
			return
		}
		p.effort.busy.Set(false)
		if err != nil {
			p.effort.value.Set(p.effort.base.Peek())
		}
	})
}

func (p *Page) saveMaxConcurrent(b protocol.Bot) {
	lim := &p.limit
	id, n := b.ID, lim.value.Peek()
	if n == lim.base.Peek() || lim.busy.Peek() {
		return
	}
	lim.busy.Set(true)
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		updated, err := c.UpdateBot(ctx, id, protocol.UpdateBotRequest{MaxConcurrent: &n})
		return func() {
			p.rem.UpsertBot(updated)
			if p.limit.bot == id {
				p.limit.base.Set(n)
				p.limit.value.Set(n)
			}
		}, err
	}, func(err error) {
		if p.limit.bot != id {
			return
		}
		p.limit.busy.Set(false)
		if err != nil {
			p.limit.value.Set(p.limit.base.Peek())
		}
	})
}

func (p *Page) saveDraft(b protocol.Bot) {
	ed := &p.draft
	id := b.ID
	model := strings.TrimSpace(ed.model.Peek())
	desc := strings.TrimSpace(ed.desc.Peek())
	instr := strings.TrimSpace(ed.instr.Peek())
	var req protocol.UpdateBotRequest
	if ed.model.Peek() != ed.baseModel.Peek() {
		req.Model = &model
		models := p.rem.RuntimeModels(b.MachineID, b.Machine, b.Runtime)
		eff := reconcileBotEffort(b.Runtime, models, model, p.effort.base.Peek())
		if eff != p.effort.base.Peek() {
			req.Effort = &eff
		}
	}
	if ed.desc.Peek() != ed.baseDesc.Peek() {
		req.Description = &desc
	}
	if ed.instr.Peek() != ed.baseInstr.Peek() {
		req.Instructions = &instr
	}
	ed.busy.Set(true)
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		updated, err := c.UpdateBot(ctx, id, req)
		return func() {
			p.rem.UpsertBot(updated)
			if p.draft.bot == id {
				p.draft.baseModel.Set(updated.Model)
				p.draft.model.Set(updated.Model)
				p.draft.baseDesc.Set(updated.Description)
				p.draft.desc.Set(updated.Description)
				p.draft.baseInstr.Set(updated.Instructions)
				p.draft.instr.Set(updated.Instructions)
			}
			if p.effort.bot == id && req.Effort != nil {
				p.effort.base.Set(updated.Effort)
				p.effort.value.Set(updated.Effort)
			}
			p.rem.ReloadSetup()
		}, err
	}, func(error) { p.draft.busy.Set(false) })
}

type formKey struct {
	rev                     uint64
	machine, runtime, model string
}

func (p *Page) newView(rev *ui.Signal[uint64], nav botNav) {
	f := &p.form
	ui.Watch(func() formKey {
		return formKey{rev: rev.Get(), machine: f.machine.Get(), runtime: f.runtime.Get(), model: f.model.Get()}
	}, func(fk, _ formKey) {
		machines := approved(p.rem.Machines())
		machine := fk.machine
		if !slices.Contains(machines, machine) && len(machines) > 0 {
			machine = machines[0]
			f.machine.Set(machine)
		}
		runtimes := readyRuntimes(probesOf(p.rem.Machines(), machine))
		rt := protocol.Kind(fk.runtime)
		if !slices.Contains(runtimes, rt) && len(runtimes) > 0 {
			rt = runtimes[0]
			f.runtime.Set(string(rt))
		}
		models := p.rem.RuntimeModels(machine, "", rt)
		if next := reconcileBotEffort(rt, models, fk.model, f.effort.Peek()); next != f.effort.Peek() {
			f.effort.Set(next)
		}
	})
	ready := func() bool {
		return !f.busy.Get() && strings.TrimSpace(f.name.Get()) != "" && f.machine.Get() != "" && f.runtime.Get() != ""
	}
	leave := func() {
		f.clear(f.machine.Peek())
		if nav.leaveNew != nil {
			nav.leaveNew()
		}
	}

	widget.RenderPage(nav.embedded, widget.PageSpec{
		Icon: icon.Bot, Title: locales.NewBot(), Sub: locales.NewBotHelp(),
		Parent: locales.NavBots(), ToParent: nav.toList,
	}, func() {
		widget.Section("bot", widget.SectionSpec{}, func() {
			widget.Row("name", locales.FieldName(), locales.FieldNameHelp(), func() {
				ui.Row().Style(s.Width(widget.FieldW)).Children(func() { widget.TextField(f.name, "reviewer") })
			})
			widget.StackRow("desc", locales.FieldDesc(), locales.FieldDescHelp(), func() {
				widget.TextArea(f.desc, locales.FieldDescPlaceholder(), 52)
			})
		})

		widget.Section("where", widget.SectionSpec{Title: locales.WhereItRuns()}, func() {
			widget.Row("machine", locales.FieldMachine(), "", func() {
				ui.Dynamic(func() {
					_ = rev.Get()
					machines := approved(p.rem.Machines())
					if len(machines) == 0 {
						widget.ValueText(locales.NoMachinesYet(), false)
						return
					}
					ui.Row().Style(s.Width(widget.FieldW)).Children(func() {
						widget.Choose(f.machine, machines, func(id string) string {
							return machineLabel(p.rem.Machines(), id)
						})
					})
				})
			})
			widget.StackRow("runtime", locales.FieldRuntime(), locales.FieldRuntimeHelp(), func() {
				ui.Row().Key("runtimes").Style(s.Gap(8)).Children(func() {
					ui.Dynamic(func() {
						_ = rev.Get()
						for _, pr := range probesOf(p.rem.Machines(), f.machine.Get()) {
							runtimeTile(f.runtime, pr)
						}
					})
				})
			})
			widget.Row("max-concurrent", locales.FieldMaxConcurrent(), locales.FieldMaxConcurrentHelp(), func() {
				widget.Stepper(f.limit, 1, maxLimit, nil, nil)
			})
		})

		widget.Section("session", widget.SectionSpec{Title: locales.SectionSession(), Footer: func() {
			widget.Button(locales.Cancel(), widget.PlainButton, false, leave)
			widget.Button(locales.BotAdd(), widget.PrimaryButton, func() bool { return !ready() }, func() { p.add(nav) })
		}}, func() {
			widget.Row("model", locales.FieldModel(), locales.FieldModelHelp(), func() {
				ui.Row().Style(s.Width(widget.FieldW)).Children(func() {
					ui.Dynamic(func() {
						_ = rev.Get()
						models := p.rem.RuntimeModels(f.machine.Get(), "", protocol.Kind(f.runtime.Get()))
						widget.ModelField(f.model, models, widget.DefaultModelLabel(models))
					})
				})
			})
			ui.Show(func() bool {
				_ = rev.Get()
				k := protocol.Kind(f.runtime.Get())
				if k == "" {
					return false
				}
				models := p.rem.RuntimeModels(f.machine.Get(), "", k)
				return protocol.ModelSupportsEffort(k, models, strings.TrimSpace(f.model.Get()))
			}, func() {
				widget.Row("effort", locales.FieldEffort(), "", func() {
					ui.Dynamic(func() {
						_ = rev.Get()
						k := protocol.Kind(f.runtime.Get())
						models := p.rem.RuntimeModels(f.machine.Get(), "", k)
						curModel := strings.TrimSpace(f.model.Get())
						ui.Row().Style(s.Width(widget.FieldW)).Children(func() {
							widget.Choose(f.effort, effortChoices(k, models, curModel, ""), effortLabelFor(models, curModel))
						})
					})
				})
			})
			widget.StackRow("instructions", locales.FieldInstructions(), locales.FieldInstructionsHelp(), func() {
				widget.TextArea(f.instructions, locales.FieldInstructionsPlaceholder(), 72)
			})
		})
	})
}

func runtimeTile(value *ui.Signal[string], pr protocol.RuntimeProbe) {
	k := string(pr.Kind)
	note := pr.Version
	if !pr.OK {
		note = pr.Problem
	}
	picked := func() bool { return value.Get() == k }
	b := ui.ButtonBase().Key(k).Label(k).Role(ui.RoleRadio).Checked(picked).Disabled(!pr.OK).Style(
		s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(10), s.Padding(8, 10), s.Radius(10), s.Align(s.Center),
		s.Disabled(s.Opacity(0.5)),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			ring := s.BoxShadow{Spread: 1, Color: pal.Divider, Inset: true}
			if picked() {
				ring = s.BoxShadow{Spread: 1.5, Color: pal.Text, Inset: true}
			}
			return s.Of(s.Shadow(ring), s.Hover(s.Background(pal.RowHover)))
		}),
	).Children(func() {
		widget.Emblem(icon.Runtime(pr.Kind), false, widget.EmblemSmall)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(k).Style(theme.FontSize(13), s.FontWeight(500), s.TextColor(theme.Text), s.SingleLine(true))
			if note != "" {
				attrs := []s.Attr{theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0)}
				if pr.OK {
					attrs = append(attrs, s.Font("monospace"))
				}
				ui.Text(note).Style(attrs...)
			}
		})
	})
	if pr.OK {
		b.OnClick(func() { value.Set(k) })
	}
}

func (p *Page) add(nav botNav) {
	f := &p.form
	rt := protocol.Kind(f.runtime.Peek())
	model := strings.TrimSpace(f.model.Peek())
	models := p.rem.RuntimeModels(f.machine.Peek(), "", rt)
	effort := reconcileBotEffort(rt, models, model, f.effort.Peek())
	req := protocol.CreateBotRequest{
		Machine: f.machine.Peek(), Name: strings.TrimSpace(f.name.Peek()), Runtime: rt,
		Model: model, Effort: effort,
		Description: strings.TrimSpace(f.desc.Peek()), MaxConcurrent: f.limit.Peek(),
		Instructions: strings.TrimSpace(f.instructions.Peek()),
	}
	f.busy.Set(true)
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		b, err := c.CreateBot(ctx, req)
		return func() {
			f.clear(req.Machine)
			p.rem.UpsertBot(b)
			if nav.afterAdd != nil {
				nav.afterAdd(b.ID)
			}
			p.rem.ReloadSetup()
		}, err
	}, func(error) { f.busy.Set(false) })
}

const (
	defaultLimit = 4
	maxLimit     = 8
)

func reconcileBotEffort(rt protocol.Kind, models []protocol.ModelInfo, model, effort string) string {
	effort = strings.TrimSpace(effort)
	if effort == "" {
		return ""
	}
	if !protocol.ModelSupportsEffort(rt, models, model) {
		return ""
	}
	if next, changed := protocol.ReconcileEffort(models, model, effort); changed {
		effort = next
	}
	if effort != "" && !slices.Contains(protocol.ModelEfforts(rt, models, model), effort) {
		return ""
	}
	return effort
}

func effortChoices(runtime protocol.Kind, models []protocol.ModelInfo, model, cur string) []string {
	out := append([]string{""}, protocol.ModelEfforts(runtime, models, model)...)
	if cur != "" && !slices.Contains(out, cur) {
		out = append(out, cur)
	}
	return out
}

func effortLabelFor(models []protocol.ModelInfo, model string) func(string) string {
	def := protocol.ModelDefaultEffort(models, model)
	return func(v string) string {
		if v == "" {
			if def != "" {
				return locales.SessionConfigDefaultOf(def)
			}
			return locales.EffortDefault()
		}
		return v
	}
}

func approved(machines []protocol.Machine) []string {
	var out []string
	for _, m := range machines {
		if m.State == protocol.MachineApproved {
			out = append(out, m.ID)
		}
	}
	return out
}

func machineLabel(machines []protocol.Machine, id string) string {
	for _, m := range machines {
		if m.ID == id {
			if slices.ContainsFunc(machines, func(other protocol.Machine) bool {
				return other.ID != id && other.Name == m.Name && other.State == protocol.MachineApproved
			}) {
				return m.Name + " · " + id
			}
			return m.Name
		}
	}
	return id
}

func probesOf(machines []protocol.Machine, machineID string) []protocol.RuntimeProbe {
	for _, m := range machines {
		if m.ID == machineID && len(m.Runtimes) > 0 {
			return m.Runtimes
		}
	}
	out := make([]protocol.RuntimeProbe, len(protocol.BuiltinKinds))
	for i, k := range protocol.BuiltinKinds {
		out[i] = protocol.RuntimeProbe{Kind: k, OK: true}
	}
	return out
}

func readyRuntimes(probes []protocol.RuntimeProbe) []protocol.Kind {
	var out []protocol.Kind
	for _, pr := range probes {
		if pr.OK {
			out = append(out, pr.Kind)
		}
	}
	return out
}
