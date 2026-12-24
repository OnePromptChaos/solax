package tasks

import (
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

func (p *Page) panelMetaBar(task func() protocol.Task) {
	running := ui.NewMemo(func() bool { return task().State.Active() })
	tick := widget.Ticking(running.Get)
	ui.Row().Key("task-meta").Style(
		s.Height(34), s.NoShrink(true), s.Align(s.Center), s.Padding(6, 14, 0, 14), s.Gap(6),
	).Children(func() {
		ui.Dynamic(func() {
			j := task()
			widget.StatusIcon(string(j.State), false, 11)
			parts := []string{}
			if label := p.rem.TaskTargetLabel(j); label != "" {
				parts = append(parts, label)
			}
			if j.Project != "" {
				parts = append(parts, j.Project)
			}
			parts = append(parts, text.StateWord(string(j.State)))
			ui.Text(strings.Join(parts, " · ")).Style(
				theme.FontSize(12), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
			)
			ui.Spacer()
			if !j.CreatedAt.IsZero() {
				if j.State.Active() {
					started := j.CreatedAt
					ui.Text(func() string {
						_ = tick.Get()
						return text.Elapsed(time.Since(started))
					}).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
				} else {
					ui.Text(text.Since(j.CreatedAt)).Style(
						theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
					)
				}
			}
		})
	})
}

func (p *Page) infoView(id string, task, peekTask func() protocol.Task) {
	c := ui.Current()
	running := ui.NewMemo(func() bool { return task().State.Active() })
	tick := widget.Ticking(running.Get)

	ui.ScrollView().Key("task-info-"+id).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Padding(12, 16, 24, 16), s.Gap(16)).Children(func() {
			ui.Dynamic(func() {
				j := task()
				bot, hasBot := p.rem.TaskBot(j)
				rt := p.rem.TaskRuntime(j)
				proj, hasProj := projectOf(j, p.rem.Projects())
				mac, hasMac := p.rem.TaskMachine(j)
				rm := p.rem.TaskModel(j)

				ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					widget.StatusIcon(string(j.State), false, 11)
					head := text.StateWord(string(j.State))
					if j.Number > 0 {
						head = j.Code() + " · " + head
					}
					ui.Text(head).Style(theme.FontSize(12), s.TextColor(theme.TextMuted), s.FontFeatures("tnum"), s.SingleLine(true))
					ui.Spacer()
					if !j.CreatedAt.IsZero() {
						if j.State.Active() {
							started := j.CreatedAt
							ui.Text(func() string {
								_ = tick.Get()
								return text.Elapsed(time.Since(started))
							}).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true))
						} else {
							ui.Text(text.Since(j.CreatedAt)).Style(
								theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true),
							)
						}
					}
				})

				ui.Column().Style(s.Gap(4)).Children(func() {
					infoHeading(locales.TaskInfoSection())
					title := j.Title
					if title == "" {
						title = j.ID
					}
					ui.Text(title).Selectable().Style(
						theme.FontSize(14), s.FontWeight(600), s.TextColor(theme.Text), s.LineHeight(1.4),
					)
					if j.Prompt != "" && j.Prompt != title {
						ui.Text(j.Prompt).Selectable().Style(
							theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.LineHeight(1.5),
						)
					}
				})

				type kv struct {
					k, v string
					mono bool
					copy string
				}
				var rows []kv
				if label := p.rem.TaskTargetLabel(j); label != "" {
					val := label
					if hasBot && rt != "" {
						val += " · " + string(rt)
					} else if !hasBot && j.TargetKind == protocol.TargetDirect {
						val += " · " + locales.SessionDirectTag()
					}
					key := locales.TaskFieldTarget()
					if hasBot {
						key = locales.TaskFieldBot()
					}
					rows = append(rows, kv{k: key, v: val})
				}
				if rm.Model != "" {
					val := rm.Model
					if rm.Effort != "" {
						val += " · " + rm.Effort
					}
					rows = append(rows, kv{k: locales.TaskFieldModel(), v: val, mono: true})
				}
				if j.Project != "" || hasProj {
					name := j.Project
					if name == "" {
						name = proj.Name
					}
					val := name
					if hasProj && proj.Path != "" {
						val += " · " + proj.Path
					}
					rows = append(rows, kv{k: locales.TaskFieldProject(), v: val})
				}
				if hasMac {
					_, status := widget.OnOff(mac.Online)
					rows = append(rows, kv{k: locales.TaskFieldMachine(), v: mac.Name + " · " + status})
				} else if j.Machine != "" {
					rows = append(rows, kv{k: locales.TaskFieldMachine(), v: j.Machine})
				} else if hasBot && bot.Machine != "" {
					rows = append(rows, kv{k: locales.TaskFieldMachine(), v: bot.Machine})
				}
				if !j.CreatedAt.IsZero() {
					when := j.CreatedAt.Local().Format("3:04 PM")
					if !j.UpdatedAt.IsZero() && j.UpdatedAt.After(j.CreatedAt) {
						when += " · " + text.Elapsed(j.UpdatedAt.Sub(j.CreatedAt))
					}
					rows = append(rows, kv{k: locales.TaskFieldStarted(), v: when})
				}
				if j.SessionID != "" {
					rows = append(rows, kv{k: locales.TaskFieldSession(), v: j.SessionID, mono: true, copy: j.SessionID})
				}

				if len(rows) > 0 {
					ui.Column().Style(s.Gap(6)).Children(func() {
						infoHeading(locales.TaskDetailsSection())
						ui.Column().Style(
							s.Radius(10), s.BorderWidth(1), s.BorderColor(theme.Divider),
							s.Background(theme.Panel), s.Overflow(s.Clip),
						).Children(func() {
							for i, row := range rows {
								r := row
								attrs := []s.Attr{s.Padding(9, 12), s.Gap(12), s.Align(s.Center)}
								if i > 0 {
									attrs = append(attrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Divider))
								}
								ui.Row().Key(r.k).Style(attrs...).Children(func() {
									ui.Text(r.k).Style(theme.FontSize(12), s.TextColor(theme.TextMuted), s.SingleLine(true), s.NoShrink(true))
									ui.Spacer()
									vAttrs := []s.Attr{
										theme.FontSize(12), s.TextColor(theme.Text), s.FontFeatures("tnum"),
										s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
									}
									if r.mono {
										vAttrs = append(vAttrs, s.Font("monospace"), theme.FontSize(11.5))
									}
									ui.Text(r.v).Selectable().Style(vAttrs...)
									if r.copy != "" {
										val := r.copy
										widget.IconButton(icon.Copy, locales.Copy(), func() {
											c.WriteClipboard(val)
										})
									}
								})
							}
						})
					})
				}

				ui.Column().Style(s.Gap(8)).Children(func() {
					infoHeading(locales.TaskActionsSection())
					ui.Row().Style(s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
						widget.Button(locales.TaskViewTranscript(), widget.PlainButton, false, func() {
							if p.open != nil {
								p.open(route.Task(id))
							}
						})
						if j.State.Active() && p.rem.TaskAccess(j).CanStop {
							widget.Button(locales.Stop(), widget.DangerButton, false, func() {
								p.interrupt(peekTask())
							})
						}
					})
				})
			})
		})
	})
}

func infoHeading(label string) {
	ui.Text(label).Style(
		theme.FontSize(11.5), s.FontWeight(600), s.TextColor(theme.TextFaint), s.SingleLine(true),
	)
}

func projectOf(j protocol.Task, projects []protocol.Project) (protocol.Project, bool) {
	for _, pr := range projects {
		if j.ProjectID != "" && pr.ID == j.ProjectID {
			return pr, true
		}
	}
	for _, pr := range projects {
		if j.Project != "" && pr.Name == j.Project && (j.MachineID == "" || pr.MachineID == "" || pr.MachineID == j.MachineID) {
			return pr, true
		}
	}
	return protocol.Project{}, false
}
