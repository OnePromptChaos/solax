package widget

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

type ComposerContext struct {
	AgentIcon *ui.SVG
	Agent     string
	Project   string
	Machine   string
}

const (
	toolbarLeft  = 12
	toolbarRight = 8
	actionWidth  = 28
	agentLimit   = 140
	toolbarGap   = 6
	moreWidth    = 26
	metaGap      = 10
)

type toolbarLayout struct {
	project, machine bool
	more             bool
	label            modelLabel
}

type composerToolbar struct {
	info   *ui.Memo[ComposerContext]
	layout *ui.Memo[toolbarLayout]
	open   *ui.Signal[bool]
	config SessionConfigSpec
}

func (cm Composer) toolbar(size ui.Reader[ui.Size], open *ui.Signal[bool], warning *ui.Memo[string], actionW func() float32) composerToolbar {
	info := ui.NewMemo(func() ComposerContext {
		if cm.Context == nil || warning.Get() != "" {
			return ComposerContext{}
		}
		return cm.Context()
	})
	ctx := ui.Current()
	config := cm.Config
	if config.Model != nil {
		config.Model = ui.NewMemo(config.Model).Get
	}
	layout := ui.NewMemo(func() toolbarLayout {
		var m RuntimeModel
		if config.Model != nil {
			m = config.Model()
		}
		var models []protocol.ModelInfo
		if config.Models != nil {
			models = config.Models()
		}
		editable := config.canEdit(m)
		font := s.FontSize(theme.FontPoints(metaFont))
		measure := func(value string) float32 {
			return ctx.ShapeText(value, font, 0).Width
		}
		trailing := float32(actionWidth)
		if actionW != nil {
			trailing = actionW()
		}
		return fitToolbar(size.Get().Width, trailing, toolbarLeft+toolbarRight, info.Get(), m, models, editable, measure)
	})
	ui.Watch(func() bool { return layout.Get().more }, func(more, _ bool) {
		if !more {
			open.Set(false)
		}
	})
	return composerToolbar{info: info, layout: layout, open: open, config: config}
}

// MetaFooter renders a responsive read-only metadata bar (target, project,
// machine on the left; runtime model/effort on the right). When width is tight
// it hides machine then project behind a ⋯ drawer and shortens long model IDs
// so items never collide or overlap.
func MetaFooter(context func() ComposerContext, model func() RuntimeModel) {
	info := ui.NewMemo(func() ComposerContext {
		if context == nil {
			return ComposerContext{}
		}
		return context()
	})
	mod := ui.NewMemo(func() RuntimeModel {
		if model == nil {
			return RuntimeModel{}
		}
		return model()
	})
	open := ui.NewSignal(false)
	ctx := ui.Current()
	ui.Row().Key("meta-footer").Style(s.Justify(s.Center), s.Padding(8, Gutter, 14, Gutter), s.NoShrink(true)).Children(func() {
		row := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(ReadW), s.Gap(toolbarGap), s.Align(s.Center))
		row.OnKey(func(k ui.KeyEvent) bool {
			if k.Key != ui.KeyEscape || k.Mods != 0 || !open.Peek() {
				return false
			}
			open.Set(false)
			return true
		})
		size := row.Size()
		layout := ui.NewMemo(func() toolbarLayout {
			font := s.FontSize(theme.FontPoints(metaFont))
			measure := func(value string) float32 {
				return ctx.ShapeText(value, font, 0).Width
			}
			return fitToolbar(size.Get().Width, 0, 0, info.Get(), mod.Get(), nil, false, measure)
		})
		ui.Watch(func() bool { return layout.Get().more }, func(more, _ bool) {
			if !more {
				open.Set(false)
			}
		})
		bar := composerToolbar{
			info:   info,
			layout: layout,
			open:   open,
			config: SessionConfigSpec{Model: mod.Get},
		}
		row.Children(func() {
			bar.context(nil)
			ui.Spacer()
			bar.model()
		})
		bar.drawer(row)
	})
}

func fitToolbar(width, trailingW, padW float32, info ComposerContext, m RuntimeModel, models []protocol.ModelInfo, editable bool, measure func(string) float32) toolbarLayout {
	item := func(value string) float32 {
		if value == "" {
			return 0
		}
		return metaIcon + chipGap + measure(value)
	}
	gaps := float32(2)
	if trailingW > 0 {
		gaps = 3
	}
	room := width - padW - trailingW - gaps*toolbarGap - min(agentLimit, item(info.Agent))

	var label modelLabel
	var modelWidth, effortWidth float32
	if m != (RuntimeModel{}) {
		if editable {
			label = modelLabel{
				name:       m.displayModel(models),
				effort:     m.displayEffort(),
				showEffort: true,
			}
			modelChrome := float32(modelIcon + chipGap + 2*modelPadding + chipGap + modelChevron)
			if m.ModelOverride {
				modelChrome += chipGap + overrideDot
			}
			effortChrome := float32(modelIcon + chipGap + 2*modelPadding + chipGap + modelChevron)
			if m.EffortOverride {
				effortChrome += chipGap + overrideDot
			}
			room -= modelChrome + configGap + effortChrome
			modelWidth = measure(label.name)
			effortWidth = measure(label.effort)
		} else {
			label = m.label()
			room -= modelIcon + chipGap
			modelWidth = measure(label.name)
			if label.effort != "" {
				effortWidth = chipGap + measure("· "+label.effort)
			}
		}
	}
	configWidth := modelWidth + effortWidth
	extra := func(value string) float32 {
		if value == "" {
			return 0
		}
		return metaGap + item(value)
	}
	project, machine := extra(info.Project), extra(info.Machine)
	showProject, showMachine := project > 0, machine > 0
	more := (showProject || showMachine) && project+machine+configWidth > room
	if more {
		room -= moreWidth + toolbarGap
		showMachine = false
		showProject = showProject && project+configWidth <= room
	}
	if showProject {
		room -= project
	}
	if showMachine {
		room -= machine
	}
	if editable {
		if modelWidth+effortWidth > room && strings.Contains(label.name, "/") {
			label.name = label.name[strings.LastIndexByte(label.name, '/')+1:]
			modelWidth = measure(label.name)
		}
		if modelWidth+effortWidth > room {
			label.showEffort = false
			effortWidth = 0
		}
		if modelWidth > room {
			label.name = ""
		}
	} else {
		if modelWidth+effortWidth > room {
			label.effort = ""
		}
		if modelWidth > room {
			label.name = label.name[strings.LastIndexByte(label.name, '/')+1:]
			if measure(label.name) > room {
				label.name = ""
			}
		}
	}
	return toolbarLayout{project: showProject, machine: showMachine, more: more, label: label}
}

func (bar composerToolbar) context(input *ui.TextAreaElement) {
	ui.Row().Style(s.Gap(metaGap), s.Align(s.Center), s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip)).Children(func() {
		ui.Show(func() bool { return bar.info.Get().Agent != "" }, func() {
			MetaItem(func() *ui.SVG { return bar.info.Get().AgentIcon }, func() string { return bar.info.Get().Agent }, s.MaxWidth(agentLimit)).
				Tooltip(func() string { return bar.info.Get().Agent })
		})
		ui.Show(func() bool { return bar.layout.Get().project }, func() {
			MetaItem(func() *ui.SVG { return icon.Folder }, func() string { return bar.info.Get().Project })
		})
		ui.Show(func() bool { return bar.layout.Get().machine }, func() {
			MetaItem(func() *ui.SVG { return icon.Machine }, func() string { return bar.info.Get().Machine })
		})
	})
	ui.Show(func() bool { return bar.layout.Get().more }, func() {
		ui.ButtonBase().Key("context-toggle").Label(locales.TaskDetailsSection()).Tooltip(locales.TaskDetailsSection()).Style(
			s.Width(moreWidth), s.Height(26), s.NoShrink(true), s.Radius(6), s.Gap(3), s.Align(s.Center), s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				if bar.open.Get() {
					return s.Background(pal.RowSelected)
				}
				return s.Hover(s.Background(pal.RowHover))
			}),
		).Children(func() {
			for range 3 {
				ui.Box().Style(s.Width(3), s.Height(3), s.Radius(1.5), s.Background(theme.TextMuted))
			}
		}).OnClick(func() {
			bar.open.Set(!bar.open.Peek())
			if input != nil {
				input.Focus()
			}
		})
	})
}

func (bar composerToolbar) model() {
	if bar.config.Model != nil {
		bar.config.label = func() modelLabel { return bar.layout.Get().label }
		SessionConfigChip(bar.config)
	}
}

func (bar composerToolbar) drawer(anchor ui.Element) {
	ui.Show(func() bool { return bar.open.Get() && bar.layout.Get().more }, func() {
		ui.AttachTo(anchor, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 8, MatchWidth: true}, func(panel ui.Element) {
			panel.Key("context-drawer").Style(
				s.Padding(8, 14), s.Gap(6), s.Radius(14), s.Background(theme.Popover), s.Overflow(s.Clip), theme.Floating(),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center)).Children(func() {
					ui.Text(locales.TaskDetailsSection()).Style(theme.FontSize(13), s.FontWeight(600), s.TextColor(theme.Text))
					ui.Spacer()
					IconButton(icon.Close, locales.Close(), func() { bar.open.Set(false) })
				})
				project := func() string { return bar.info.Get().Project }
				machine := func() string { return bar.info.Get().Machine }
				ui.Show(func() bool { return !bar.layout.Get().project && project() != "" }, func() {
					contextRow(icon.Folder, locales.TaskFieldProject(), project)
				})
				ui.Show(func() bool { return !bar.layout.Get().machine && machine() != "" }, func() {
					contextRow(icon.Machine, locales.TaskFieldMachine(), machine)
				})
				ui.Box().Style(s.Height(1), s.Margin(4, 0, 0, 0), s.Background(theme.Divider))
			})
		})
	})
}

func contextRow(svg *ui.SVG, label string, value func() string) {
	ui.Row().Style(s.Wrap(true), s.Gap(6), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		MetaItem(func() *ui.SVG { return svg }, func() string { return label }, s.NoShrink(true))
		ui.Text(value).Selectable().Style(theme.FontSize(metaFont), s.TextColor(theme.Text), s.MinWidth(0))
	})
}
