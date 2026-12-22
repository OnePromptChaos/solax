package workflows

import (
	"encoding/json"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
	"github.com/austiecodes/solax/pkg/workflowplan"
)

const (
	argsModeForm = "form"
	argsModeJSON = "json"
)

type previewSpec struct {
	Key            string
	Meta           protocol.WorkflowMeta
	Source         string
	InitialArgs    json.RawMessage
	PendingBanner  string
	PrimaryLabel   string
	SecondaryLabel string
	OnLaunch       func(args json.RawMessage)
	OnSecondary    func()
	Runs           []protocol.Workflow
}

type botStatus struct {
	Found   bool
	Online  bool
	Dynamic bool
	Direct  bool
	Runtime protocol.Kind
	Machine string
	Bot     protocol.Bot
}

type crewSummary struct {
	Total   int
	Online  int
	Offline int
	Missing int
	Dynamic int
}

func (p *Page) resolveTarget(botRef, rtRef, machineRef string, dynamic bool) botStatus {
	if dynamic {
		return botStatus{Dynamic: true}
	}
	if rtRef != "" {
		rt := protocol.Kind(rtRef)
		online := false
		for _, m := range p.rem.Machines() {
			if m.State != protocol.MachineApproved {
				continue
			}
			if machineRef != "" && m.ID != machineRef && m.Name != machineRef {
				continue
			}
			if !m.Online {
				continue
			}
			for _, pr := range m.Runtimes {
				if pr.Kind == rt && pr.OK {
					online = true
					break
				}
			}
		}
		return botStatus{Found: true, Online: online, Direct: true, Runtime: rt, Machine: machineRef}
	}
	b, ok := p.rem.BotByID(botRef)
	if !ok {
		b, ok = p.rem.BotByName(botRef)
	}
	return botStatus{Found: ok, Online: b.Online, Bot: b, Runtime: b.Runtime, Machine: b.Machine}
}

func stepTargetLabel(st workflowplan.Step) string {
	if st.Bot != "" {
		return st.Bot
	}
	return st.Runtime
}

func crewLabel(c workflowplan.CrewMember) string {
	if c.Bot != "" {
		return c.Bot
	}
	return c.Runtime
}

func (p *Page) summarizeCrew(crew []workflowplan.CrewMember) crewSummary {
	var out crewSummary
	for _, c := range crew {
		out.Total++
		st := p.resolveTarget(c.Bot, c.Runtime, c.Machine, c.Dynamic)
		switch {
		case st.Dynamic:
			out.Dynamic++
		case !st.Found:
			out.Missing++
		case st.Online:
			out.Online++
		default:
			out.Offline++
		}
	}
	return out
}

func (p *Page) blueprintPage(spec func() previewSpec, rev *ui.Signal[uint64], rt *ui.Router) {
	scroll := ui.NewScrollState()
	push := func(loc string) {
		if rt != nil {
			rt.Push(loc)
		} else if p.open != nil {
			p.open(loc)
		}
	}

	widget.ShowPage(widget.PageSpec{
		Icon: icon.Workflow,
		TitleFunc: func() string {
			sp := spec()
			if sp.Meta.Name != "" {
				return sp.Meta.Name
			}
			return sp.Key
		},
		SubFunc: func() string {
			return spec().Meta.Description
		},
		Wide: true,
	}, func() {
		// Re-analyze when the workflow item or agent list changes.
		ui.Dynamic(func() {
			_ = rev.Get()
			sp := spec()
			plan := workflowplan.Analyze(sp.Meta, sp.Source)
			crew := p.summarizeCrew(plan.Crew)

			if sp.PendingBanner != "" {
				p.pendingBanner(sp.PendingBanner)
			}
			p.blueprintHero(sp, plan, crew)
			p.blueprintSection(plan, scroll)
			if len(plan.Crew) > 0 {
				p.crewSection(plan.Crew)
			}
			p.launchConsole(sp, plan, crew)
			if len(sp.Runs) > 0 {
				runs := sp.Runs
				widget.Section("runs", widget.SectionSpec{
					Title:     locales.WorkflowRuns(),
					CountFunc: func() string { return text.Count(len(runs)) },
				}, func() { runList(push, func() []protocol.Workflow { return runs }) })
			}
			if sp.Source != "" {
				p.scriptDisclosure(sp.Source)
			}
		})
	})
}

func (p *Page) pendingBanner(msg string) {
	ui.Row().Key("pending-banner").Style(
		s.Gap(10), s.Align(s.Center), s.Padding(12, 14), s.Radius(12), s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(
				s.Background(pal.Attention.Alpha(0.09)),
				s.BorderColor(pal.Attention.Alpha(0.35)),
			)
		}),
	).Children(func() {
		widget.Avatar(icon.Workflow, widget.MarkWarn)
		ui.Text(msg).Selectable().Style(theme.FontSize(13), s.LineHeight(1.45), s.TextColor(theme.Text), s.Grow(1), s.MinWidth(0))
	})
}

func (p *Page) blueprintHero(sp previewSpec, plan workflowplan.Plan, crew crewSummary) {
	name := plan.Name
	if name == "" {
		name = sp.Key
	}
	ui.Column().Key("hero").Style(
		s.Radius(14), s.BorderWidth(1), s.BorderColor(theme.Divider),
		s.Background(theme.Panel), s.Overflow(s.Clip),
	).Draw(func(pt *ui.Painter, r ui.Rect) {
		pal := theme.Peek(pt.Theme())
		// Subtle architectural radial highlight in top-left corner and hairline top bar.
		pt.FillRadialGradient(r, ui.RadialGradient{
			Center: ui.Point{X: 0.08, Y: 0},
			Radius: 0.85,
			Stops: []ui.GradientStop{
				{Color: pal.Accent.Alpha(0.065), At: 0},
				{Color: pal.Accent.Alpha(0), At: 1},
			},
		}, 14)
		topBar := ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}
		pt.FillGradient(topBar, ui.LinearGradient{
			Angle: 90,
			Stops: []ui.GradientStop{
				{Color: pal.Accent.Alpha(0.65), At: 0},
				{Color: pal.Accent.Alpha(0.18), At: 0.45},
				{Color: pal.Accent.Alpha(0), At: 1},
			},
		}, 0)
	}).Children(func() {
		ui.Column().Style(s.Padding(14, 14, 12, 14), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Box().Style(
					s.Width(34), s.Height(34), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						pal := theme.For()
						return s.Of(
							s.Background(pal.Accent.Alpha(0.13)),
							s.BorderWidth(1), s.BorderColor(pal.Accent.Alpha(0.24)),
							s.TextColor(pal.Accent),
						)
					}),
				).Children(func() {
					ui.Icon(icon.Workflow).Style(s.Width(16), s.Height(16))
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
						ui.Text(name).Selectable().Style(
							theme.FontSize(15.5), s.FontWeight(600), s.TextColor(theme.Text),
							s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
						)
						if crew.Total > 0 {
							crewStatusPill(crew)
						}
					})
					if plan.Description != "" {
						ui.Text(plan.Description).Selectable().Style(
							theme.FontSize(12.5), s.LineHeight(1.4), s.TextColor(theme.TextMuted),
						)
					}
				})
			})

			if plan.WhenToUse != "" {
				ui.Row().Style(
					s.Gap(8), s.Align(s.Center), s.Padding(6, 10), s.Radius(8),
					s.Background(theme.Card), s.BorderWidth(1), s.BorderColor(theme.Divider),
				).Children(func() {
					ui.Box().Style(s.Width(3), s.Height(14), s.Radius(1.5), s.NoShrink(true), s.Background(func() s.Color {
						return theme.For().Accent.Alpha(0.6)
					}))
					ui.Text(locales.WorkflowWhen()).Style(theme.FontSize(11.5), s.FontWeight(600), s.TextColor(theme.TextFaint), s.NoShrink(true))
					ui.Text(plan.WhenToUse).Selectable().Style(theme.FontSize(12.5), s.TextColor(theme.Text), s.Grow(1), s.MinWidth(0))
				})
			}
		})

		// Compact tabular telemetry strip along the bottom edge of the hero card.
		ui.Row().Style(
			s.Padding(8, 14), s.Gap(12), s.Wrap(true), s.Align(s.Center),
			s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Divider),
		).Children(func() {
			if plan.Stats.Phases > 0 {
				telemetryMetric(icon.Workflow, locales.WorkflowPhaseCount(plan.Stats.Phases), widget.MarkQuiet)
			}
			if plan.Stats.Steps > 0 {
				telemetryMetric(icon.Tasks, locales.WorkflowStepCount(plan.Stats.Steps), widget.MarkQuiet)
			}
			if plan.Stats.Loops > 0 {
				telemetryMetric(icon.Reload, locales.WorkflowLoopCount(plan.Stats.Loops), widget.MarkAccent)
			}
			if plan.Stats.Parallels > 0 {
				telemetryMetric(icon.All, locales.WorkflowFanOutCount(plan.Stats.Parallels), widget.MarkAccent)
			}
			if plan.Stats.Gates > 0 {
				telemetryMetric(icon.Question, locales.WorkflowGateCount(plan.Stats.Gates), widget.MarkWarn)
			}
		})
	})
}

func crewStatusPill(crew crewSummary) {
	mark := widget.MarkGood
	label := locales.WorkflowCrewReady(crew.Online)
	switch {
	case crew.Missing > 0:
		mark = widget.MarkWarn
		label = locales.WorkflowCrewMissing(crew.Missing)
	case crew.Offline > 0:
		mark = widget.MarkWarn
		label = locales.WorkflowCrewOffline(crew.Offline)
	case crew.Online == 0 && crew.Dynamic > 0:
		mark = widget.MarkAccent
		label = locales.WorkflowDynamicBot()
	}
	ui.Row().Style(
		s.Gap(6), s.Align(s.Center), s.Padding(3, 9), s.Radius(10), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			col := mark.Color(pal)
			return s.Of(s.Background(col.Alpha(0.13)), s.BorderWidth(1), s.BorderColor(col.Alpha(0.28)))
		}),
	).Children(func() {
		widget.Dot(mark)
		ui.Text(label).Style(
			theme.FontSize(11.5), s.FontWeight(600), s.FontFeatures("tnum"), s.SingleLine(true),
			s.TextColor(func() s.Color { return mark.Color(theme.For()) }),
		)
	})
}

func telemetryMetric(svg *ui.SVG, label string, mark widget.Mark) {
	ui.Row().Style(s.Gap(5), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.Icon(svg).Style(s.Width(12), s.Height(12), s.TextColor(func() s.Color {
			pal := theme.For()
			if mark == widget.MarkQuiet {
				return pal.TextFaint
			}
			return mark.Color(pal)
		}))
		ui.Text(label).Style(
			theme.FontSize(12), s.FontWeight(500), s.FontFeatures("tnum"), s.SingleLine(true),
			s.TextColor(func() s.Color {
				pal := theme.For()
				if mark == widget.MarkQuiet {
					return pal.TextMuted
				}
				return mark.Color(pal)
			}),
		)
	})
}

func (p *Page) blueprintSection(plan workflowplan.Plan, scroll *ui.ScrollState) {
	layout := layoutBlueprint(plan)
	widget.Section("blueprint", widget.SectionSpec{
		Title: locales.WorkflowBlueprint(),
		Desc:  locales.WorkflowBlueprintHint(),
		Actions: func() {
			segs := []widget.Segment{
				{Value: viewGraph, Label: locales.WorkflowGraph()},
				{Value: viewRail, Label: locales.WorkflowRail()},
			}
			widget.Segmented(p.view, segs, p.setView)
		},
	}, func() {
		ui.Column().Dividers(s.Rule{Width: 1, Color: s.Palette.Border}).Children(func() {
			if len(layout.ribbonPhases) > 1 {
				p.blueprintPhaseRibbon(plan, layout, scroll)
			}
			ui.Dynamic(func() {
				if p.view.Get() == viewRail {
					p.blueprintRailView(plan)
					return
				}
				p.blueprintGraphView(plan, layout, scroll)
			})
			ui.Dynamic(func() {
				focusID := p.focusStep.Get()
				if focusID == "" {
					return
				}
				if st, ok := plan.StepByID(focusID); ok {
					p.stepInspector(plan, st)
				}
			})
		})
	})
}

func (p *Page) stepInspector(plan workflowplan.Plan, st workflowplan.Step) {
	stMark := p.stepAccentMark(st)
	ui.Column().Key("inspector-"+st.ID).Style(
		s.Padding(14, 16, 16, 16), s.Gap(12), s.Background(theme.Card),
	).Children(func() {
		// Inspector header.
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Box().Style(
				s.Width(28), s.Height(28), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					col := stMark.Color(pal)
					if stMark == widget.MarkQuiet {
						return s.Of(s.Background(pal.Chip), s.TextColor(pal.TextMuted))
					}
					return s.Of(s.Background(col.Alpha(0.14)), s.TextColor(col))
				}),
			).Children(func() {
				ui.Icon(p.stepIcon(st)).Style(s.Width(14), s.Height(14))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
					ui.Text(st.Label).Selectable().Style(
						theme.FontSize(13.5), s.FontWeight(600), s.TextColor(theme.Text),
						s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
					)
					widget.Chip(stepKindLabel(st.Kind), stMark)
					if st.Phase != "" {
						widget.Chip(st.Phase, widget.MarkQuiet)
					}
					if st.Line > 0 {
						ui.Text(locales.WorkflowLineRef(st.Line)).Style(
							s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true),
						)
					}
				})
			})
			widget.IconButton(icon.Close, locales.WorkflowClearFocus(), func() {
				p.focusStep.Set("")
			})
		})

		// Metadata chips: target live status, project, loop, condition, fan-out, reply link.
		ui.Row().Style(s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
			if target := stepTargetLabel(st); target != "" {
				as := p.resolveTarget(st.Bot, st.Runtime, st.Machine, st.DynamicBot || st.DynamicRuntime)
				p.targetBadge(target, as, true)
			}
			if st.Project != "" {
				metaPill(icon.Folder, locales.WorkflowProjectLabel()+": "+st.Project, widget.MarkQuiet)
			}
			if st.ReplyTo != "" {
				if orig, ok := plan.StepByID(st.ReplyTo); ok {
					metaPill(icon.Reply, locales.WorkflowReplyTo(orig.Label), widget.MarkAccent)
				}
			}
			if st.LoopID != "" {
				if l, ok := plan.LoopByID(st.LoopID); ok {
					txt := l.Name
					if l.MaxRounds > 0 {
						txt += " · " + locales.WorkflowLoopUpTo(l.MaxRounds)
					}
					metaPill(icon.Reload, txt, widget.MarkAccent)
				}
			}
			if st.FanOut {
				txt := locales.WorkflowFanOut()
				if st.ParallelKind == "pipeline" {
					txt = locales.WorkflowPipeline()
				}
				if st.FanOutOver != "" {
					txt += " · " + st.FanOutOver
				}
				metaPill(icon.All, txt, widget.MarkAccent)
			}
			if st.Conditional && st.CondLabel != "" {
				metaPill(icon.Question, locales.WorkflowConditionLabel()+": "+st.CondLabel, widget.MarkWarn)
			}
			if st.Duration != "" {
				metaPill(icon.Clock, st.Duration, widget.MarkQuiet)
			}
		})

		// Prompt / Question body.
		if st.Prompt != "" {
			ui.Column().Style(s.Gap(5)).Children(func() {
				ui.Text(locales.WorkflowPromptLabel()).Style(theme.FontSize(11.5), s.FontWeight(600), s.TextColor(theme.TextFaint))
				ui.Box().Style(
					s.Padding(10, 12), s.Radius(9), s.Background(theme.Panel),
					s.BorderWidth(1), s.BorderColor(theme.Divider),
				).Children(func() {
					ui.Text(st.Prompt).Selectable().Style(
						s.Font("monospace"), theme.FontSize(12), s.LineHeight(1.5), s.TextColor(theme.Text),
					)
				})
			})
		}

		// Structured JSON schema fields.
		if st.SchemaName != "" {
			ui.Column().Style(s.Gap(5)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text(locales.WorkflowSchemaLabel()).Style(theme.FontSize(11.5), s.FontWeight(600), s.TextColor(theme.TextFaint))
					widget.Chip(st.SchemaName, widget.MarkAccent)
				})
				if len(st.SchemaFields) > 0 {
					ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
						for _, field := range st.SchemaFields {
							ui.Text(field).Style(
								s.Font("monospace"), theme.FontSize(11.5), s.TextColor(theme.Text),
								s.Padding(2, 8), s.Radius(6), s.Background(theme.Panel),
								s.BorderWidth(1), s.BorderColor(theme.Divider),
							)
						}
					})
				}
			})
		}

		// Ask options.
		if st.Kind == workflowplan.KindAsk && len(st.Options) > 0 {
			ui.Column().Style(s.Gap(5)).Children(func() {
				ui.Text(locales.WorkflowOptionsLabel()).Style(theme.FontSize(11.5), s.FontWeight(600), s.TextColor(theme.TextFaint))
				ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
					for _, opt := range st.Options {
						widget.Chip(opt, widget.MarkWarn)
					}
				})
			})
		}
	})
}

func (p *Page) targetBadge(name string, as botStatus, withAction bool) {
	if as.Found && !as.Direct {
		name = as.Bot.Name
	}
	mark := widget.MarkWarn
	sub := locales.WorkflowBotMissing()
	svg := icon.Bot
	switch {
	case as.Dynamic:
		mark = widget.MarkAccent
		sub = locales.WorkflowDynamicBot()
	case as.Direct && as.Online:
		mark = widget.MarkGood
		svg = icon.Runtime(as.Runtime)
		sub = locales.SessionDirectTag()
		if as.Machine != "" {
			sub += " · " + as.Machine
		}
	case as.Direct:
		mark = widget.MarkWarn
		svg = icon.Runtime(as.Runtime)
		sub = locales.Offline()
	case as.Found && as.Online:
		mark = widget.MarkGood
		svg = icon.Runtime(as.Bot.Runtime)
		sub = locales.Online()
		if as.Bot.Machine != "" {
			sub = string(as.Bot.Runtime) + " · " + as.Bot.Machine
		}
	case as.Found:
		mark = widget.MarkWarn
		svg = icon.Runtime(as.Bot.Runtime)
		sub = locales.Offline()
	}
	ui.Row().Style(
		s.Gap(7), s.Align(s.Center), s.Padding(4, 10), s.Radius(8),
		s.Background(theme.Panel), s.BorderWidth(1), s.BorderColor(theme.Divider),
	).Children(func() {
		widget.Dot(mark)
		ui.Icon(svg).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextMuted), s.NoShrink(true))
		ui.Text(name).Style(theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true))
		ui.Text(sub).Style(theme.FontSize(11.5), s.TextColor(theme.TextMuted), s.SingleLine(true))
		if withAction && as.Found && !as.Direct && p.open != nil {
			target := route.Bot(as.Bot.ID)
			ui.ButtonBase().Key("open-bot-"+as.Bot.ID).Label(locales.WorkflowOpenBot()).Style(
				s.Padding(2, 7), s.Radius(5),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					return s.Of(s.TextColor(pal.Accent), s.Hover(s.Background(pal.Accent.Alpha(0.12))))
				}),
			).Children(func() {
				ui.Text(locales.WorkflowOpenBot()).Style(theme.FontSize(11.5), s.FontWeight(600), s.SingleLine(true))
			}).OnClick(func() { p.open(target) })
		}
	})
}

func metaPill(svg *ui.SVG, label string, mark widget.Mark) {
	ui.Row().Style(
		s.Gap(5), s.Align(s.Center), s.Padding(4, 9), s.Radius(8),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if mark == widget.MarkQuiet {
				return s.Of(s.Background(pal.Panel), s.BorderWidth(1), s.BorderColor(pal.Divider))
			}
			col := mark.Color(pal)
			return s.Of(s.Background(col.Alpha(0.1)), s.BorderWidth(1), s.BorderColor(col.Alpha(0.25)))
		}),
	).Children(func() {
		ui.Icon(svg).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(func() s.Color {
			pal := theme.For()
			if mark == widget.MarkQuiet {
				return pal.TextMuted
			}
			return mark.Color(pal)
		}))
		ui.Text(label).Style(theme.FontSize(12), s.TextColor(theme.Text), s.SingleLine(true))
	})
}

func (p *Page) crewSection(crew []workflowplan.CrewMember) {
	widget.Section("crew", widget.SectionSpec{
		Title: locales.WorkflowCrew(),
		Count: text.Count(len(crew)),
	}, func() {
		ui.Row().Style(s.Padding(12, 14), s.Gap(8), s.Wrap(true)).Children(func() {
			for _, member := range crew {
				m := member
				as := p.resolveTarget(m.Bot, m.Runtime, m.Machine, m.Dynamic)
				name := crewLabel(m)
				label := name
				if as.Found && !as.Direct {
					label = p.rem.BotLabel(as.Bot)
				}
				mark := widget.MarkWarn
				statusText := locales.WorkflowBotMissing()
				svg := icon.Bot
				switch {
				case as.Dynamic:
					mark = widget.MarkAccent
					statusText = locales.WorkflowDynamicBot()
				case as.Direct && as.Online:
					mark = widget.MarkGood
					svg = icon.Runtime(as.Runtime)
					statusText = locales.SessionDirectTag() + " · " + locales.Online()
				case as.Direct:
					mark = widget.MarkWarn
					svg = icon.Runtime(as.Runtime)
					statusText = locales.SessionDirectTag() + " · " + locales.Offline()
				case as.Found && as.Online:
					mark = widget.MarkGood
					svg = icon.Runtime(as.Bot.Runtime)
					statusText = string(as.Bot.Runtime) + " · " + locales.Online()
				case as.Found:
					mark = widget.MarkWarn
					svg = icon.Runtime(as.Bot.Runtime)
					statusText = string(as.Bot.Runtime) + " · " + locales.Offline()
				}
				totalSteps := m.TaskCount + m.Replies
				var card ui.Element
				if as.Found && !as.Direct && p.open != nil {
					target := route.Bot(as.Bot.ID)
					card = ui.ButtonBase().Key("crew-" + name).Label(label).Style(
						s.Dynamic(func() s.Attr {
							pal := theme.For()
							return s.Hover(s.BorderColor(pal.Text.Alpha(0.24)), s.Background(pal.RowHover))
						}),
					).OnClick(func() { p.open(target) })
				} else {
					card = ui.Row().Key("crew-" + name)
				}
				card.Style(
					s.Gap(9), s.Align(s.Center), s.Padding(8, 12), s.Radius(10),
					s.Background(theme.Card), s.BorderWidth(1), s.BorderColor(theme.Divider),
				).Children(func() {
					ui.Box().Style(
						s.Width(26), s.Height(26), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
						s.Background(theme.Chip),
					).Children(func() {
						ui.Icon(svg).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextMuted))
					})
					ui.Column().Style(s.Gap(1)).Children(func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(label).Style(theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true))
							widget.Dot(mark)
						})
						sub := statusText
						if totalSteps > 0 {
							sub += " · " + locales.WorkflowStepCount(totalSteps)
						}
						ui.Text(sub).Style(theme.FontSize(11.5), s.TextColor(theme.TextMuted), s.FontFeatures("tnum"), s.SingleLine(true))
					})
				})
			}
		})
	})
}

func (p *Page) launchConsole(sp previewSpec, plan workflowplan.Plan, crew crewSummary) {
	hasFields := len(plan.Args) > 0
	p.ensureFormArgs(sp.Key, plan.Args, sp.InitialArgs)

	primaryLabel := sp.PrimaryLabel
	if primaryLabel == "" {
		primaryLabel = locales.WorkflowRun()
	}

	syncFormToJSON := func() {
		if !hasFields {
			return
		}
		vals := make(map[string]string, len(plan.Args))
		for _, f := range plan.Args {
			vals[f.Name] = p.formSig(f.Name).Peek()
		}
		if raw, err := workflowplan.MarshalArgs(plan.Args, vals); err == nil {
			p.args.Set(string(raw))
		}
	}

	syncJSONToForm := func() {
		if !hasFields {
			return
		}
		parsed := workflowplan.ParseArgs(plan.Args, json.RawMessage(p.args.Peek()))
		for _, f := range plan.Args {
			p.formSig(f.Name).Set(parsed[f.Name])
		}
	}

	launch := func() {
		mode := p.argsMode.Peek()
		if !hasFields || mode == argsModeJSON {
			a := strings.TrimSpace(p.args.Peek())
			if a == "" {
				if sp.OnLaunch != nil {
					sp.OnLaunch(nil)
				}
				return
			}
			if !json.Valid([]byte(a)) {
				p.report(locales.WorkflowArgsInvalid())
				return
			}
			if sp.OnLaunch != nil {
				sp.OnLaunch(json.RawMessage(a))
			}
			return
		}
		vals := make(map[string]string, len(plan.Args))
		for _, f := range plan.Args {
			vals[f.Name] = p.formSig(f.Name).Peek()
		}
		raw, err := workflowplan.MarshalArgs(plan.Args, vals)
		if err != nil {
			p.report(err.Error())
			return
		}
		p.args.Set(string(raw))
		if sp.OnLaunch != nil {
			sp.OnLaunch(raw)
		}
	}

	widget.Section("start", widget.SectionSpec{
		Title: locales.WorkflowRunTitle(),
		Desc:  locales.WorkflowRunHelp(),
		Actions: func() {
			if !hasFields {
				return
			}
			segs := []widget.Segment{
				{Value: argsModeForm, Label: locales.WorkflowArgsForm()},
				{Value: argsModeJSON, Label: locales.WorkflowArgsJson()},
			}
			widget.Segmented(p.argsMode, segs, func(next string) {
				if next == argsModeJSON {
					syncFormToJSON()
				} else {
					syncJSONToForm()
				}
			})
		},
		Footer: func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(6), s.Align(s.Center)).Children(func() {
				mark := widget.MarkGood
				msg := locales.WorkflowReadyToRun()
				if crew.Offline > 0 || crew.Missing > 0 {
					mark = widget.MarkWarn
					msg = locales.WorkflowOfflineWarning()
				}
				widget.Dot(mark)
				ui.Text(msg).Style(
					theme.FontSize(12), s.TextColor(theme.TextMuted),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
			})
			if sp.SecondaryLabel != "" && sp.OnSecondary != nil {
				widget.Button(sp.SecondaryLabel, widget.PlainButton, p.busy, sp.OnSecondary)
			}
			widget.Button(primaryLabel, widget.PrimaryButton, p.busy, launch)
		},
	}, func() {
		ui.Dynamic(func() {
			mode := p.argsMode.Get()
			if hasFields && mode == argsModeForm {
				for _, field := range plan.Args {
					f := field
					sig := p.formSig(f.Name)
					p.argFieldRow(f, sig, syncFormToJSON)
				}
				return
			}
			widget.StackRow("args", locales.WorkflowArgs(), locales.WorkflowArgsHelp(), func() {
				widget.TextArea(p.args, `{"goal": "…"}`, 76)
			})
		})
	})
}

func (p *Page) argFieldRow(f workflowplan.ArgField, sig *ui.Signal[string], onChange func()) {
	ui.Column().Key("arg-"+f.Name).Style(s.Gap(6), s.Padding(10, widget.SectionPad)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(f.Name).Style(s.Font("monospace"), theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Text))
			widget.Chip(f.Type, widget.MarkQuiet)
			if f.Optional {
				ui.Text(locales.WorkflowArgsOptional()).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint))
			}
		})
		switch f.Type {
		case "boolean":
			ui.Row().Style(s.Width(160)).Children(func() {
				widget.Select(sig, []string{"", "true", "false"}, func(string) { onChange() })
			})
		case "json":
			ta := widget.TextArea(sig, "{…}", 60)
			ta.OnChange(onChange)
		default:
			ph := f.Name
			if f.Default != "" {
				ph = f.Default
			} else if f.Type == "string[]" {
				ph = locales.WorkflowArgsListHint()
			}
			in := widget.TextField(sig, ph)
			in.OnChange(onChange)
		}
	})
}

func (p *Page) scriptDisclosure(src string) {
	c := ui.Current()
	ui.Column().Key("script-disclosure").Style(s.Gap(8)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Padding(0, 2)).Children(func() {
			ui.ButtonBase().Key("toggle-script").Label(locales.WorkflowScript()).Style(
				s.Gap(6), s.Align(s.Center), s.Padding(4, 8), s.Radius(7),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					return s.Hover(s.Background(pal.RowHover))
				}),
			).Children(func() {
				ui.Icon(icon.Chevron).Style(
					s.Width(11), s.Height(11), s.TextColor(theme.TextFaint),
					s.Rotate(func() float32 { return b2f(p.showScript.Get()) * 90 }),
				)
				ui.Text(locales.WorkflowScript()).Style(theme.FontSize(13), s.FontWeight(600), s.TextColor(theme.TextMuted))
				ui.Text(func() string {
					if p.showScript.Get() {
						return locales.WorkflowHideScript()
					}
					return locales.WorkflowShowScript()
				}).Style(theme.FontSize(12), s.TextColor(theme.TextFaint))
			}).OnClick(func() {
				p.showScript.Set(!p.showScript.Peek())
			})
			ui.Spacer()
			widget.IconButton(icon.Copy, locales.WorkflowCopy(), func() {
				c.WriteClipboard(src)
			})
		})
		ui.Show(p.showScript.Get, func() {
			ui.Column().Style(
				s.Radius(12), s.BorderWidth(1), s.BorderColor(theme.Divider),
				s.Background(theme.Panel), s.Overflow(s.Clip),
			).Children(func() {
				p.codeView("ts", src)
			})
		})
	})
}

func (p *Page) ensureFormArgs(key string, fields []workflowplan.ArgField, initial json.RawMessage) {
	if p.formKey == key {
		return
	}
	p.formKey = key
	if p.formSigs == nil {
		p.formSigs = map[string]*ui.Signal[string]{}
	}
	clear(p.formSigs)
	parsed := workflowplan.ParseArgs(fields, initial)
	for _, f := range fields {
		p.formSigs[f.Name] = ui.NewSignal(parsed[f.Name])
	}
	if len(fields) == 0 && len(initial) > 0 && p.args.Peek() == "" {
		raw := strings.TrimSpace(string(initial))
		if raw != "" && raw != "null" {
			c := ui.Current()
			c.Post(func() {
				if p.formKey == key && p.args.Peek() == "" {
					p.args.Set(raw)
				}
			})
		}
	}
}

func (p *Page) formSig(name string) *ui.Signal[string] {
	if p.formSigs == nil {
		p.formSigs = map[string]*ui.Signal[string]{}
	}
	if sig, ok := p.formSigs[name]; ok {
		return sig
	}
	sig := ui.NewSignal("")
	p.formSigs[name] = sig
	return sig
}

func (p *Page) stepIcon(st workflowplan.Step) *ui.SVG {
	switch st.Kind {
	case workflowplan.KindTask:
		if as := p.resolveTarget(st.Bot, st.Runtime, st.Machine, st.DynamicBot || st.DynamicRuntime); as.Found {
			return icon.Runtime(as.Runtime)
		}
		return icon.Bot
	case workflowplan.KindReply:
		return icon.Reply
	case workflowplan.KindAsk:
		return icon.Question
	case workflowplan.KindSleep:
		return icon.Clock
	case workflowplan.KindBots:
		return icon.People
	case workflowplan.KindRecall:
		return icon.Book
	default:
		return icon.Workflow
	}
}

func (p *Page) stepAccentMark(st workflowplan.Step) widget.Mark {
	switch st.Kind {
	case workflowplan.KindAsk:
		return widget.MarkWarn
	case workflowplan.KindTask:
		as := p.resolveTarget(st.Bot, st.Runtime, st.Machine, st.DynamicBot || st.DynamicRuntime)
		switch {
		case as.Dynamic:
			return widget.MarkAccent
		case as.Found && as.Online:
			return widget.MarkGood
		case stepTargetLabel(st) != "":
			return widget.MarkWarn
		}
		return widget.MarkAccent
	case workflowplan.KindReply:
		return widget.MarkAccent
	default:
		return widget.MarkQuiet
	}
}

func stepKindLabel(k workflowplan.StepKind) string {
	switch k {
	case workflowplan.KindTask:
		return locales.WorkflowKindTask()
	case workflowplan.KindReply:
		return locales.WorkflowKindReply()
	case workflowplan.KindAsk:
		return locales.WorkflowKindAsk()
	case workflowplan.KindSleep:
		return locales.WorkflowKindSleep()
	case workflowplan.KindBots:
		return locales.WorkflowKindBots()
	case workflowplan.KindRecall:
		return locales.WorkflowKindRecall()
	default:
		return locales.WorkflowKindPhase()
	}
}
