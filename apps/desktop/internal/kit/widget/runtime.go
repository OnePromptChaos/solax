package widget

import (
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type RuntimeModel struct {
	Runtime        protocol.Kind
	Model          string
	Effort         string
	DefaultModel   string
	DefaultEffort  string
	ModelOverride  bool
	EffortOverride bool
}

func (m RuntimeModel) name() string {
	if m.Model != "" {
		return m.Model
	}
	return string(m.Runtime)
}

func (m RuntimeModel) displayModel(models []protocol.ModelInfo) string {
	if m.Model != "" {
		if info, ok := protocol.FindModel(models, m.Model); ok && info.Name != "" {
			return info.Name
		}
		return m.Model
	}
	return locales.FieldModel()
}

func (m RuntimeModel) displayEffort() string {
	if m.Effort != "" {
		return m.Effort
	}
	return locales.FieldEffort()
}

func (m RuntimeModel) Tip() string {
	if m.Runtime == "" {
		return ""
	}
	model, effort := m.Model, m.Effort
	if model == "" {
		model = locales.ModelDefault()
	}
	if effort == "" {
		effort = locales.EffortDefault()
	}
	return locales.RuntimeModelTip(string(m.Runtime), model, effort)
}

const (
	metaFont     = 12.5
	metaIcon     = 13
	chipGap      = 5
	configGap    = 4
	modelIcon    = 12
	modelPadding = 5
	modelChevron = 8
	overrideDot  = 5
)

func MetaItem(svg func() *ui.SVG, label func() string, attrs ...s.Attr) ui.Element {
	return ui.Row().Style(append([]s.Attr{s.Gap(chipGap), s.Align(s.Center), s.MinWidth(0)}, attrs...)...).Children(func() {
		ui.Icon(svg).Style(s.Width(metaIcon), s.Height(metaIcon), s.TextColor(theme.TextMuted), s.NoShrink(true))
		ui.Text(label).Selectable().Style(
			theme.FontSize(metaFont), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
		)
	})
}

func RuntimeChip(k protocol.Kind) ui.Element {
	return ui.Row().Key(string(k)).Style(
		s.Gap(4), s.Align(s.Center), s.NoShrink(true), s.Padding(2, 7, 2, 6), s.Radius(6),
		s.Background(theme.Chip),
	).Children(func() {
		ui.Icon(icon.Runtime(k)).Style(s.Width(11), s.Height(11), s.NoShrink(true), s.TextColor(theme.TextMuted))
		ui.Text(string(k)).Style(
			theme.FontSize(11.5), s.FontWeight(500), s.SingleLine(true), s.TextColor(theme.TextMuted),
		)
	})
}

type modelLabel struct {
	name       string
	effort     string
	showEffort bool
}

func (m RuntimeModel) label() modelLabel {
	return modelLabel{name: m.name(), effort: m.Effort, showEffort: m.Effort != ""}
}

func ModelChip(get func() RuntimeModel) {
	m := ui.NewMemo(get)
	modelChip(m, func() modelLabel { return m.Get().label() })
}

func modelChip(m *ui.Memo[RuntimeModel], label func() modelLabel) {
	ui.Show(func() bool { return m.Get() != RuntimeModel{} }, func() {
		ui.Row().Key("runtime-model").Tooltip(func() string { return m.Get().Tip() }).Style(
			s.Gap(chipGap), s.Align(s.Center), s.Shrink(1), s.MinWidth(0), s.MaxWidth(240),
		).Children(func() {
			ui.Icon(func() *ui.SVG { return icon.Runtime(m.Get().Runtime) }).Style(
				s.Width(modelIcon), s.Height(modelIcon), s.NoShrink(true), s.TextColor(theme.TextMuted),
			)
			ui.Show(func() bool { return label().name != "" }, func() {
				ui.Text(func() string { return label().name }).Style(
					theme.FontSize(metaFont), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
				)
			})
			ui.Show(func() bool { return label().effort != "" }, func() {
				ui.Text(func() string { return "· " + label().effort }).Style(
					theme.FontSize(metaFont), s.TextColor(theme.TextFaint), s.SingleLine(true), s.NoShrink(true),
				)
			})
		})
	})
}

type SessionConfigSpec struct {
	label    func() modelLabel
	Model    func() RuntimeModel
	Models   func() []protocol.ModelInfo
	Editable func() bool
	Apply    func(configID acp.SessionConfigID, value string, done func(error))
	HideNote bool
}

func (spec SessionConfigSpec) canEdit(m RuntimeModel) bool {
	return m.Runtime != "" && spec.Editable != nil && spec.Apply != nil && spec.Editable()
}

// SessionConfigChip renders separate Model and Effort picker buttons when
// editable, falling back to a compact read-only runtime/model chip otherwise.
func SessionConfigChip(spec SessionConfigSpec) {
	m := ui.NewMemo(spec.Model)
	modelsOf := func() []protocol.ModelInfo {
		if spec.Models == nil {
			return nil
		}
		return spec.Models()
	}
	label := spec.label
	if label == nil {
		label = func() modelLabel {
			cur := m.Get()
			if spec.canEdit(cur) {
				return modelLabel{
					name:       cur.displayModel(modelsOf()),
					effort:     cur.displayEffort(),
					showEffort: true,
				}
			}
			return cur.label()
		}
	}
	editable := ui.NewMemo(func() bool {
		return spec.canEdit(m.Get())
	})
	modelOpen := ui.NewSignal(false)
	effortOpen := ui.NewSignal(false)
	draftModel := ui.NewSignal("")
	saving := ui.NewSignal(false)
	modelErr := ui.NewSignal("")
	effortErr := ui.NewSignal("")

	ui.Watch(editable.Get, func(can, _ bool) {
		if !can {
			if modelOpen.Peek() {
				modelOpen.Set(false)
			}
			if effortOpen.Peek() {
				effortOpen.Set(false)
			}
		}
	})

	runApply := func(configID acp.SessionConfigID, value string, errSig *ui.Signal[string], after func()) {
		if saving.Peek() || spec.Apply == nil {
			return
		}
		saving.Set(true)
		errSig.Set("")
		spec.Apply(configID, value, func(err error) {
			saving.Set(false)
			if err != nil {
				errSig.Set(err.Error())
				return
			}
			if after != nil {
				after()
			}
		})
	}

	applyModelValue := func(raw string) {
		cur := m.Peek()
		next := strings.TrimSpace(raw)
		if next == cur.Model && (next != "" || !cur.ModelOverride) {
			modelOpen.Set(false)
			return
		}
		if next != "" && next == cur.DefaultModel {
			next = ""
		}
		runApply(protocol.ConfigModel, next, modelErr, func() {
			if len(modelsOf()) == 0 {
				draftModel.Set(m.Peek().Model)
			} else {
				draftModel.Set("")
			}
			modelOpen.Set(false)
		})
	}

	applyModel := func() {
		applyModelValue(draftModel.Peek())
	}

	applyEffort := func(value string) {
		cur := m.Peek()
		if value == "" && !cur.EffortOverride {
			effortOpen.Set(false)
			return
		}
		if value != "" && cur.EffortOverride && cur.Effort == value {
			effortOpen.Set(false)
			return
		}
		if value != "" && value == cur.DefaultEffort {
			value = ""
		}
		runApply(protocol.ConfigEffort, value, effortErr, func() {
			effortOpen.Set(false)
		})
	}

	ui.Show(func() bool { return m.Get() != RuntimeModel{} }, func() {
		ui.Show(editable, func() {
			ui.Row().Key("session-config").Style(s.Gap(configGap), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				modelTrigger := ui.ButtonBase().Key("model-config").Label(func() string {
					return m.Get().displayModel(modelsOf())
				}).Tooltip(func() string {
					tip := m.Get().Tip()
					if tip == "" {
						return locales.SessionModelTip()
					}
					return tip + "\n" + locales.SessionModelTip()
				}).Style(
					s.Height(24), s.Padding(0, modelPadding), s.Radius(6), s.Gap(chipGap), s.Align(s.Center),
					s.NoShrink(true), s.MaxWidth(200), s.Cursor(s.CursorPointer),
					ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 90 * time.Millisecond}, Colors: true}),
					s.Dynamic(func() s.Attr {
						pal := theme.For()
						if modelOpen.Get() {
							return s.Background(pal.RowSelected)
						}
						return s.Of(s.Hover(s.Background(pal.RowHover)), s.Pressed(s.Background(pal.RowSelected)))
					}),
				).OnClick(func() {
					next := !modelOpen.Peek()
					if next {
						effortOpen.Set(false)
						if len(modelsOf()) > 0 {
							draftModel.Set("")
						} else {
							draftModel.Set(m.Peek().Model)
						}
						modelErr.Set("")
					}
					modelOpen.Set(next)
				})
				modelTrigger.Children(func() {
					ui.Icon(func() *ui.SVG { return icon.Runtime(m.Get().Runtime) }).Style(
						s.Width(modelIcon), s.Height(modelIcon), s.NoShrink(true), s.TextColor(theme.TextMuted),
					)
					ui.Show(func() bool { return label().name != "" }, func() {
						ui.Text(func() string { return label().name }).Style(
							theme.FontSize(metaFont), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
							s.Dynamic(func() s.Attr {
								pal := theme.For()
								if m.Get().ModelOverride {
									return s.Of(s.TextColor(pal.Text), s.FontWeight(500))
								}
								return s.TextColor(pal.TextMuted)
							}),
						)
					})
					ui.Show(func() bool { return m.Get().ModelOverride }, func() {
						ui.Box().Key("model-override-dot").Style(
							s.Width(overrideDot), s.Height(overrideDot), s.Radius(3), s.Background(theme.Accent), s.NoShrink(true),
						)
					})
					ui.Icon(icon.Chevron).Style(
						s.Width(modelChevron), s.Height(modelChevron), s.TextColor(theme.TextFaint), s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							if modelOpen.Get() {
								return s.Rotate(90)
							}
							return s.Rotate(-90)
						}),
					)
				})

				ui.PopoverBase(modelTrigger, modelOpen, func(panel ui.Element) {
					panel.Key("model-config-popover").Label(locales.FieldModel()).Style(
						s.Width(320), s.Padding(12), s.Gap(10), s.Radius(14),
						s.Background(theme.Popover), theme.Floating(),
					)
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Text(locales.FieldModel()).Style(
							theme.FontSize(13), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true),
						)
						ui.DynamicOn(func() protocol.Kind { return m.Get().Runtime }, func(k protocol.Kind) {
							if k != "" {
								RuntimeChip(k)
							}
						})
						ui.Spacer()
						ui.Show(func() bool { return m.Get().ModelOverride }, func() {
							resetLink("reset-model", saving.Get, func() { applyModelValue("") })
						}, func() {
							ui.Text(locales.SessionConfigDefault()).Style(
								theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true),
							)
						})
					})

					ui.Dynamic(func() {
						models := modelsOf()
						if len(models) > 0 {
							modelListView(modelListSpec{
								Models:       models,
								Query:        draftModel,
								Current:      func() string { return m.Get().Model },
								IsDefault:    func() bool { return !m.Get().ModelOverride },
								DefaultLabel: func() string { return modelPlaceholder(m.Get(), models) },
								Disabled:     saving.Get,
								OnPick:       applyModelValue,
							})
							return
						}
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							TextField(draftModel, modelPlaceholder(m.Peek(), nil)).ReadOnly(saving.Get).OnSubmit(applyModel)
							Button(locales.SessionConfigApply(), PlainButton, func() bool {
								if saving.Get() {
									return true
								}
								cur := m.Get()
								next := strings.TrimSpace(draftModel.Get())
								if next == cur.Model {
									return true
								}
								return !cur.ModelOverride && next == ""
							}, applyModel)
						})
					})

					ui.Show(func() bool { return modelErr.Get() != "" }, func() {
						ui.Text(modelErr.Get).Style(theme.FontSize(12), s.TextColor(theme.Danger), s.LineHeight(1.35))
					})

					if !spec.HideNote {
						ui.Text(locales.SessionConfigNote()).Style(
							theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.LineHeight(1.35),
						)
					}
				}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 8})

				effortTrigger := ui.ButtonBase().Key("effort-config").Label(func() string {
					return m.Get().displayEffort()
				}).Tooltip(func() string {
					tip := m.Get().Tip()
					if tip == "" {
						return locales.SessionEffortTip()
					}
					return tip + "\n" + locales.SessionEffortTip()
				}).Style(
					s.Height(24), s.Padding(0, modelPadding), s.Radius(6), s.Gap(chipGap), s.Align(s.Center),
					s.NoShrink(true), s.MaxWidth(120), s.Cursor(s.CursorPointer),
					ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 90 * time.Millisecond}, Colors: true}),
					s.Dynamic(func() s.Attr {
						pal := theme.For()
						if effortOpen.Get() {
							return s.Background(pal.RowSelected)
						}
						return s.Of(s.Hover(s.Background(pal.RowHover)), s.Pressed(s.Background(pal.RowSelected)))
					}),
				).OnClick(func() {
					next := !effortOpen.Peek()
					if next {
						modelOpen.Set(false)
						effortErr.Set("")
					}
					effortOpen.Set(next)
				})
				effortTrigger.Children(func() {
					ui.Icon(icon.Thought).Style(
						s.Width(modelIcon), s.Height(modelIcon), s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							pal := theme.For()
							if m.Get().EffortOverride {
								return s.TextColor(pal.Text)
							}
							return s.TextColor(pal.TextMuted)
						}),
					)
					ui.Show(func() bool { return label().showEffort && label().effort != "" }, func() {
						ui.Text(func() string { return label().effort }).Style(
							theme.FontSize(metaFont), s.SingleLine(true), s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								pal := theme.For()
								if m.Get().EffortOverride {
									return s.Of(s.TextColor(pal.Text), s.FontWeight(500))
								}
								return s.TextColor(pal.TextMuted)
							}),
						)
					})
					ui.Show(func() bool { return m.Get().EffortOverride }, func() {
						ui.Box().Key("effort-override-dot").Style(
							s.Width(overrideDot), s.Height(overrideDot), s.Radius(3), s.Background(theme.Accent), s.NoShrink(true),
						)
					})
					ui.Icon(icon.Chevron).Style(
						s.Width(modelChevron), s.Height(modelChevron), s.TextColor(theme.TextFaint), s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							if effortOpen.Get() {
								return s.Rotate(90)
							}
							return s.Rotate(-90)
						}),
					)
				})

				ui.PopoverBase(effortTrigger, effortOpen, func(panel ui.Element) {
					panel.Key("effort-config-popover").Label(locales.FieldEffort()).Style(
						s.Width(212), s.Padding(10), s.Gap(6), s.Radius(14),
						s.Background(theme.Popover), theme.Floating(),
					)
					ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(2, 4, 2, 4)).Children(func() {
						ui.Text(locales.FieldEffort()).Style(
							theme.FontSize(13), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true),
						)
						ui.Spacer()
						ui.Show(func() bool { return m.Get().EffortOverride }, func() {
							resetLink("reset-effort", saving.Get, func() { applyEffort("") })
						}, func() {
							ui.Text(locales.SessionConfigDefault()).Style(
								theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true),
							)
						})
					})

					ui.Dynamic(func() {
						cur := m.Get()
						levels := effortOptions(cur, modelsOf())
						ui.Column().Style(s.Gap(1)).Children(func() {
							effortOptionRow("default", defaultEffortLabel(cur), !cur.EffortOverride, saving.Get, func() {
								applyEffort("")
							})
							for _, lv := range levels {
								val := lv
								effortOptionRow(val, val, cur.EffortOverride && cur.Effort == val, saving.Get, func() {
									applyEffort(val)
								})
							}
						})
					})

					ui.Show(func() bool { return effortErr.Get() != "" }, func() {
						ui.Text(effortErr.Get).Style(theme.FontSize(12), s.TextColor(theme.Danger), s.LineHeight(1.35))
					})

					if !spec.HideNote {
						ui.Text(locales.SessionConfigNote()).Style(
							theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.LineHeight(1.35), s.Padding(2, 4, 0, 4),
						)
					}
				}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 8})
			})
		}, func() {
			modelChip(m, label)
		})
	})
}

func resetLink(key string, disabled func() bool, onClick func()) {
	ui.ButtonBase().Key(key).Label(locales.SessionConfigReset()).Disabled(disabled).Style(
		s.Padding(2, 6), s.Radius(6), s.Cursor(s.CursorPointer), s.NoShrink(true),
		s.Disabled(s.Opacity(0.4)),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(s.TextColor(pal.Accent), s.Hover(s.Background(pal.RowHover)))
		}),
	).OnClick(onClick).Children(func() {
		ui.Text(locales.SessionConfigReset()).Style(theme.FontSize(12), s.FontWeight(500), s.SingleLine(true))
	})
}

func effortOptionRow(key, label string, active bool, disabled func() bool, onClick func()) {
	ui.ButtonBase().Key("effort-"+key).Label(label).Disabled(disabled).Style(
		s.Width(s.Fill), s.Padding(5, 8), s.Radius(7), s.Gap(6), s.Align(s.Center),
		s.Cursor(s.CursorPointer), s.Disabled(s.Opacity(0.45)),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if active {
				return s.Of(s.Background(pal.RowSelected), s.Hover(s.Background(pal.RowSelected)))
			}
			return s.Hover(s.Background(pal.RowHover))
		}),
	).OnClick(onClick).Children(func() {
		ui.Text(label).Style(
			theme.FontSize(12.5), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				if active {
					return s.Of(s.TextColor(pal.Text), s.FontWeight(600))
				}
				return s.TextColor(pal.Text)
			}),
		)
		if active {
			ui.Text("✓").Style(theme.FontSize(12), s.FontWeight(600), s.TextColor(theme.Accent), s.NoShrink(true))
		}
	})
}

// ModelField renders a searchable model picker backed by probed runtime models,
// falling back to a plain text input when no model catalog is available.
func ModelField(value *ui.Signal[string], models []protocol.ModelInfo, placeholder string) {
	if len(models) == 0 {
		TextField(value, placeholder)
		return
	}
	open := ui.NewSignal(false)
	query := ui.NewSignal("")
	label := func() string {
		v := strings.TrimSpace(value.Get())
		if v == "" {
			return placeholder
		}
		if m, ok := protocol.FindModel(models, v); ok && m.Name != "" && m.Name != m.ID {
			return m.Name
		}
		return v
	}
	trigger := ui.ButtonBase().Key("model-picker").Label(label).Tooltip(func() string {
		v := strings.TrimSpace(value.Get())
		if v == "" {
			return placeholder
		}
		return v
	}).Style(
		s.Grow(1), s.MinWidth(0), s.Height(controlH), s.Padding(0, 10, 0, 12), s.Gap(8), s.Radius(8), s.Align(s.Center),
		s.Cursor(s.CursorPointer),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 90 * time.Millisecond}, Colors: true}),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(
				faceAttr(pal, pal.Control),
				s.TextColor(pal.Text),
				s.Hover(s.Background(pal.ControlHover)),
			)
		}),
	).OnClick(func() {
		next := !open.Peek()
		if next {
			query.Set("")
		}
		open.Set(next)
	})
	trigger.Children(func() {
		ui.Text(label).Style(
			theme.FontSize(13), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				if strings.TrimSpace(value.Get()) == "" {
					return s.TextColor(pal.TextMuted)
				}
				return s.TextColor(pal.Text)
			}),
		)
		ui.Icon(icon.Chevron).Style(s.Width(9), s.Height(9), s.Rotate(90), s.TextColor(theme.TextMuted), s.NoShrink(true))
	})
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		panel.Key("model-picker-popover").Label(locales.FieldModel()).Style(
			s.Width(320), s.Padding(10), s.Gap(8), s.Radius(12),
			s.Background(theme.Popover), theme.Floating(),
		)
		modelListView(modelListSpec{
			Models:       models,
			Query:        query,
			Current:      func() string { return strings.TrimSpace(value.Get()) },
			IsDefault:    func() bool { return strings.TrimSpace(value.Get()) == "" },
			DefaultLabel: func() string { return placeholder },
			OnPick: func(v string) {
				value.Set(v)
				open.Set(false)
			},
		})
	}, ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 4})
}

type modelListSpec struct {
	Models       []protocol.ModelInfo
	Query        *ui.Signal[string]
	Current      func() string
	IsDefault    func() bool
	DefaultLabel func() string
	Disabled     func() bool
	OnPick       func(value string)
}

func modelListView(spec modelListSpec) {
	isDisabled := func() bool { return spec.Disabled != nil && spec.Disabled() }
	submit := func() {
		if isDisabled() {
			return
		}
		q := strings.TrimSpace(spec.Query.Peek())
		if q == "" {
			return
		}
		matched := filterModels(spec.Models, q)
		for _, m := range matched {
			if strings.EqualFold(m.ID, q) {
				spec.OnPick(m.ID)
				return
			}
		}
		if len(matched) == 1 {
			spec.OnPick(matched[0].ID)
			return
		}
		spec.OnPick(q)
	}
	TextField(spec.Query, locales.ModelFilterPlaceholder()).ReadOnly(isDisabled).OnSubmit(submit)
	ui.ScrollView().Key("model-list").Style(
		s.MaxHeight(192), s.Gap(1), s.Padding(2, 0),
	).Children(func() {
		ui.Dynamic(func() {
			q := strings.TrimSpace(spec.Query.Get())
			cur := spec.Current()
			isDef := spec.IsDefault()
			matched := filterModels(spec.Models, q)

			if q == "" {
				modelRow("default", spec.DefaultLabel(), "", isDef, isDisabled, func() { spec.OnPick("") })
				if cur != "" && !isDef {
					if _, found := protocol.FindModel(spec.Models, cur); !found {
						modelRow("custom-active", cur, "", true, isDisabled, func() { spec.OnPick(cur) })
					}
				}
			}

			exact := false
			for _, m := range matched {
				if q != "" && strings.EqualFold(m.ID, q) {
					exact = true
				}
				id := m.ID
				title, sub := modelRowText(m)
				active := !isDef && modelRowActive(m, cur)
				modelRow("m-"+id, title, sub, active, isDisabled, func() { spec.OnPick(id) })
			}

			if q != "" && !exact {
				custom := q
				modelRow("custom-input", locales.ModelUseCustom(custom), "", false, isDisabled, func() { spec.OnPick(custom) })
			}
			if q != "" && len(matched) == 0 && exact {
				ui.Text(locales.ModelNoMatch()).Style(theme.FontSize(12), s.TextColor(theme.TextFaint), s.Padding(6, 8))
			}
		})
	})
}

func modelRow(key, title, sub string, active bool, disabled func() bool, onClick func()) {
	ui.ButtonBase().Key(key).Label(title).Disabled(disabled).Style(
		s.Width(s.Fill), s.Padding(5, 8), s.Radius(7), s.Gap(6), s.Align(s.Center),
		s.Cursor(s.CursorPointer), s.Disabled(s.Opacity(0.45)),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if active {
				return s.Of(s.Background(pal.RowSelected), s.Hover(s.Background(pal.RowSelected)))
			}
			return s.Hover(s.Background(pal.RowHover))
		}),
	).OnClick(onClick).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(title).Style(
				theme.FontSize(12.5), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					if active {
						return s.Of(s.TextColor(pal.Text), s.FontWeight(600))
					}
					return s.TextColor(pal.Text)
				}),
			)
			if sub != "" {
				ui.Text(sub).Style(
					theme.FontSize(11), s.Font("monospace"), s.TextColor(theme.TextFaint),
					s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
				)
			}
		})
		if active {
			ui.Text("✓").Style(theme.FontSize(12), s.FontWeight(600), s.TextColor(theme.Accent), s.NoShrink(true))
		}
	})
}

func modelRowText(m protocol.ModelInfo) (title, sub string) {
	title = m.Name
	if title == "" {
		title = m.ID
	}
	switch {
	case m.Provider != "" && !strings.HasPrefix(m.ID, m.Provider+"/"):
		if title == m.ID {
			sub = m.Provider
		} else {
			sub = m.Provider + " · " + m.ID
		}
	case title != m.ID:
		sub = m.ID
	}
	return title, sub
}

func modelRowActive(m protocol.ModelInfo, cur string) bool {
	if cur == "" {
		return false
	}
	if strings.EqualFold(m.ID, cur) {
		return true
	}
	if m.Provider != "" && strings.EqualFold(m.Provider+"/"+m.ID, cur) {
		return true
	}
	return strings.HasSuffix(strings.ToLower(m.ID), "/"+strings.ToLower(cur))
}

func filterModels(models []protocol.ModelInfo, query string) []protocol.ModelInfo {
	if query == "" {
		return models
	}
	terms := strings.Fields(strings.ToLower(query))
	out := make([]protocol.ModelInfo, 0, len(models))
	for _, m := range models {
		hay := strings.ToLower(m.ID + " " + m.Name + " " + m.Provider)
		ok := true
		for _, term := range terms {
			if !strings.Contains(hay, term) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, m)
		}
	}
	return out
}

func modelPlaceholder(m RuntimeModel, models []protocol.ModelInfo) string {
	if m.DefaultModel != "" {
		name := m.DefaultModel
		if info, ok := protocol.FindModel(models, m.DefaultModel); ok && info.Name != "" {
			name = info.Name
		}
		return locales.SessionConfigDefaultOf(name)
	}
	return locales.ModelDefault()
}

func defaultEffortLabel(m RuntimeModel) string {
	if m.DefaultEffort != "" {
		return locales.SessionConfigDefaultOf(m.DefaultEffort)
	}
	return locales.SessionConfigDefault()
}

func effortOptions(m RuntimeModel, models []protocol.ModelInfo) []string {
	out := protocol.ModelEfforts(m.Runtime, models, m.Model)
	if m.Effort != "" && !slices.Contains(out, m.Effort) {
		out = append(out, m.Effort)
	}
	return out
}

func ModelText(m RuntimeModel) {
	ui.Row().Tooltip(m.Tip()).Style(s.Gap(4), s.Align(s.Center), s.Shrink(1), s.MinWidth(0)).Children(func() {
		ui.Text(m.name()).Style(
			theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
		)
		if m.Effort != "" {
			ui.Text("· "+m.Effort).Style(theme.FontSize(12.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.NoShrink(true))
		}
	})
}
