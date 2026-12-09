package transcript

import (
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	stepsW = 640
	stepsH = 240
	fadeH  = 24
	eventW = 520
)

var fadeEnds = ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
	{Color: ui.Transparent, At: 0}, {Color: ui.RGB(0, 0, 0), At: 0.025},
	{Color: ui.RGB(0, 0, 0), At: 0.95}, {Color: ui.Transparent, At: 1},
}}

type fold struct {
	open bool
	set  bool

	steps ui.ListState
}

type Viewer struct {
	Task func(id string) (protocol.Task, bool)
	Run  func(id string) (protocol.Workflow, bool)
	Open func(loc string)

	folds map[string]*fold
	md    markdown.Options
}

func (v *Viewer) Reset() { v.folds = nil }

func (v *Viewer) open(c *ui.Context, loc string) {
	if v.Open != nil {
		v.Open(loc)
		return
	}
	if rt := c.Router(); rt != nil {
		rt.Push(loc)
	}
}

func (v *Viewer) foldFor(key string, auto bool) *fold {
	f := v.folds[key]
	if f == nil {
		if v.folds == nil {
			v.folds = map[string]*fold{}
		}
		f = &fold{}
		v.folds[key] = f
	}
	if !f.set {
		f.open = auto
	}
	return f
}

func (v *Viewer) View(c *ui.Context, list *ui.ListState, blocks []Block, empty func()) {
	pal := theme.For(c)
	list.Key = func(i int) any { return blocks[i].key }
	list.FollowEnd = true
	list.FollowAnimation = &ui.Smooth
	if len(blocks) == 0 && empty != nil {
		ui.Column(c.Key("transcript")).Grow(1).MinHeight(0).Children(empty)
		return
	}
	ui.Column(c.Key("transcript")).Grow(1).MinHeight(0).Children(func() {
		ui.List(c, list, len(blocks), func(i int) {
			ui.Row(c).Justify(ui.Center).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).MaxWidth(widget.ReadW).Children(func() {
					v.blockView(c, pal, blocks[i])
				})
			})
		}).Grow(1).Padding(12, widget.Gutter, 28, widget.Gutter).Gap(18).MaskLinearGradient(fadeEnds)
		if len(blocks) > 0 && !list.AtEnd() {
			ui.Row(c.Key("to-end")).Absolute().Left(0).Right(0).Bottom(10).Justify(ui.Center).Children(func() {
				b := ui.ButtonBase(c.Key("end")).Size(32, 32).Radius(16).Center().Label(locales.ScrollToEnd()).TextColor(pal.TextMuted)
				theme.Floating(b.Background(pal.Popover), pal)
				if b.Hovered() {
					b.TextColor(pal.Text)
				}
				b.Children(func() { ui.Icon(c, icon.ArrowDown).Size(14, 14) })
				if b.Clicked() {
					list.ScrollToEnd()
				}
			})
		}
	})
}

func (v *Viewer) blockView(c *ui.Context, pal *theme.Palette, b Block) {
	switch b.kind {
	case blockUser:
		ui.Row(c).Justify(ui.End).Padding(0, 0, 0, 96).Children(func() {
			ui.Text(c, b.text).Selectable().FontSize(14).LineHeight(1.5).TextColor(pal.Text).
				Padding(8, 14).Radius(16).Background(pal.Chip).MinWidth(0)
		})
	case blockReply:
		if v.md.OnLink == nil {
			v.md.OnLink = openLink
		}
		ui.Column(c).Selectable().Children(func() {
			if b.live {
				markdown.Stream(c, b.text, &v.md)
			} else {
				markdown.View(c, b.text, &v.md)
			}
		})
	case blockSteps:
		v.stepsView(c, pal, b)
	case blockNote:
		noteView(c, pal, b)
	case blockEvent:
		v.eventView(c, pal, b)
	case blockWorking:
		workingView(c, pal)
	}
}

func noteView(c *ui.Context, pal *theme.Palette, b Block) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		col := pal.TextMuted
		if b.warn {
			widget.StatusIcon(c, "failed", true, 14)
			col = pal.Danger
		}
		ui.Text(c, b.text).FontSize(12.5).TextColor(col).MinWidth(0).Selectable()
	})
}

func (v *Viewer) eventView(c *ui.Context, pal *theme.Palette, b Block) {
	ev := b.ev
	svg, state, detail, action := icon.Agent, ev.state, "", locales.OpenTask()
	target := route.Task(ev.id)
	switch ev.kind {
	case "task":
		code := ev.code
		if j, ok := v.Task(ev.id); ok {
			detail = j.Title
			if j.Number > 0 {
				code = j.Code()
			}
		}
		if code != "" {
			if detail != "" {
				detail = code + " · " + detail
			} else {
				detail = code
			}
		}
	case "workflow":
		svg, action, target = icon.Workflow, locales.OpenWorkflow(), route.Workflow(ev.id)
		w, known := v.Run(ev.id)
		switch {
		case ev.question != "":
			svg, detail = icon.Question, ev.question
			if !known || w.State == protocol.WorkflowWaiting {
				action = locales.WorkflowAnswer()
			} else {
				state = ""
			}
		case ev.state == "failed" && w.Error != "":
			detail = w.Error
		}
	}
	m := runMark(state)
	card := ui.ButtonBase(c.Key("event")).AlignSelf(ui.Stretch).MaxWidth(eventW).
		Padding(10, 14, 10, 10).Gap(10).AlignItems(ui.Center).Radius(12).Border(1, pal.Divider).
		Label(ev.name + " " + text.StateWord(state) + " " + action)
	switch {
	case widget.PanelShows(target):
		card.Background(pal.RowSelected).BorderColor(ui.Transparent)
	case card.Hovered():
		card.Background(pal.RowHover)
	}
	card.Children(func() {
		widget.Avatar(c, svg, m)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, ev.name).FontSize(13.5).FontWeight(600).TextColor(pal.Text).SingleLine().Ellipsis("…").MinWidth(0)
				if state != "" {
					widget.Chip(c, text.StateWord(state), m)
				}
			})
			if detail != "" {
				t := ui.Text(c, detail).FontSize(12.5).LineHeight(1.4).TextColor(pal.TextMuted).MaxLines(1).Ellipsis("…").MinWidth(0)
				if ev.question != "" {
					t.MaxLines(2)
				}
			}
		})
		fg := pal.TextMuted
		if card.Hovered() {
			fg = pal.Text
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Margin(0, 0, 0, 16).Children(func() {
			ui.Text(c, action).FontSize(12.5).FontWeight(500).TextColor(fg).SingleLine()
			ui.Icon(c, icon.Chevron).Size(8, 8).TextColor(pal.TextFaint)
		})
	})
	if card.Clicked() {
		v.open(c, target)
	}
}

func runMark(state string) widget.Mark {
	switch state {
	case "done":
		return widget.MarkGood
	case "failed":
		return widget.MarkBad
	case "waiting":
		return widget.MarkWarn
	case "running", "queued":
		return widget.MarkAccent
	}
	return widget.MarkQuiet
}

func (v *Viewer) stepsView(c *ui.Context, pal *theme.Palette, b Block) {
	f := v.foldFor(b.key, b.live)
	p := ui.CollapsibleBase(c.Key(b.key), &f.open)
	tr := p.Trigger.Gap(8).AlignItems(ui.Center).Padding(2, 0).AlignSelf(ui.Start).
		Label(stepsTitle(b)).Cursor(ui.CursorPointer)
	fg := pal.TextMuted
	if tr.Hovered() {
		fg = pal.Text
	}
	tr.Children(func() {
		stepIcons(c, pal, b)
		ui.Text(c, stepsTitle(b)).FontSize(13).TextColor(fg).SingleLine().Ellipsis("…").MinWidth(0)
		ui.Icon(c, icon.Chevron).Size(8, 8).TextColor(pal.TextFaint).Rotate(90 * p.Progress()).Shrink(0)
	})
	if tr.Changed() {
		f.set = true
	}
	if !f.open && p.Progress() == 0 {
		return
	}
	p.Panel(func() {
		w := &f.steps
		w.Key = func(i int) any { return b.steps[i].id }
		w.FollowEnd = b.live
		w.FollowAnimation = &ui.Smooth
		ui.Column(c).Margin(8, 0, 2, 5).MaxWidth(stepsW).BorderWidth(0, 0, 0, 1).BorderColor(pal.Divider).Children(func() {
			l := ui.List(c, w, len(b.steps), func(i int) {
				ui.Column(c).Padding(5, 12, 5, 14).Children(func() { v.stepView(c, pal, b.steps[i]) })
			}).MaxHeight(stepsH).Shrink(0)
			first, _ := w.Visible()
			if m, ok := windowFade(first > 0, !w.AtEnd()); ok {
				l.MaskLinearGradient(m)
			}
		})
	})
}

func windowFade(top, bottom bool) (ui.LinearGradient, bool) {
	if !top && !bottom {
		return ui.LinearGradient{}, false
	}
	at := float32(fadeH) / stepsH
	opaque := ui.RGB(0, 0, 0)
	g := ui.LinearGradient{Angle: 180}
	if top {
		g.Stops = append(g.Stops, ui.GradientStop{Color: ui.Transparent, At: 0}, ui.GradientStop{Color: opaque, At: at})
	} else {
		g.Stops = append(g.Stops, ui.GradientStop{Color: opaque, At: 0})
	}
	if bottom {
		g.Stops = append(g.Stops, ui.GradientStop{Color: opaque, At: 1 - at}, ui.GradientStop{Color: ui.Transparent, At: 1})
	} else {
		g.Stops = append(g.Stops, ui.GradientStop{Color: opaque, At: 1})
	}
	return g, true
}

func stepIcons(c *ui.Context, pal *theme.Palette, b Block) {
	var icons []*ui.SVG
	for _, s := range b.steps {
		i := stepIcon(s)
		if len(icons) == 0 || icons[len(icons)-1] != i {
			icons = append(icons, i)
		}
	}
	if len(icons) > 4 {
		icons = icons[len(icons)-4:]
	}
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Children(func() {
		coin := func(i int) ui.Element {
			e := ui.Box(c).Size(24, 24).Radius(12).Center().Shrink(0).Background(pal.Card).
				Border(1, pal.Divider).TextColor(pal.TextMuted)
			if i > 0 {
				e.Margin(0, 0, 0, -10)
			}
			return e
		}
		if b.live {
			coin(0).Children(func() { widget.StatusIcon(c, "running", false, 12) })
		}
		for i, svg := range icons {
			n := i
			if b.live {
				n++
			}
			coin(n).Children(func() { ui.Icon(c, svg).Size(12, 12) })
		}
	})
}

func stepIcon(s step) *ui.SVG {
	if s.kind == ir.ItemReasoning {
		return icon.Thought
	}
	switch s.tool.Class {
	case ir.ToolShell, ir.ToolScript:
		return icon.Agent
	case ir.ToolFileRead:
		return icon.Doc
	case ir.ToolFileSearch:
		return icon.Search
	case ir.ToolFileChange:
		return icon.Pencil
	case ir.ToolWeb:
		return icon.Globe
	case ir.ToolSubagent:
		return icon.Sparkles
	}
	return icon.Tool
}

func workingView(c *ui.Context, pal *theme.Palette) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(2, 0).Children(func() {
		widget.StatusIcon(c, "running", false, 12)
		ui.Text(c, locales.ChatWorking()).FontSize(13).TextColor(pal.TextMuted).SingleLine()
	})
}

func (v *Viewer) stepView(c *ui.Context, pal *theme.Palette, s step) {
	if s.kind == ir.ItemReasoning {
		ui.Column(c).Gap(3).Children(func() {
			head := thoughtFor(s.took)
			if s.running() {
				head = locales.ThinkingNow()
			}
			ui.Text(c, head).FontSize(13).FontWeight(500).TextColor(pal.Text)
			if s.text != "" {
				ui.Text(c, s.text).FontSize(13).LineHeight(1.5).TextColor(pal.TextMuted).Selectable()
			}
		})
		return
	}
	t := s.tool
	out := strings.TrimSpace(t.Output)
	more := out != "" || len(t.Files) > 0
	head := func(progress float32) {
		ui.Text(c, toolVerb(t)).FontSize(13).FontWeight(500).TextColor(pal.Text).SingleLine().Shrink(0)
		ui.Text(c, toolArg(t)).FontSize(13).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").MinWidth(0)
		switch {
		case s.running():
			widget.StatusIcon(c, "running", false, 11)
		case s.status == ir.StatusFailed || s.status == ir.StatusDeclined || exitFailed(t):
			ui.Text(c, failure(s)).FontSize(11.5).TextColor(pal.Danger).SingleLine().Shrink(0)
		}
		if s.took >= time.Second && !s.running() {
			ui.Text(c, seconds(s.took)).FontSize(11.5).TextColor(pal.TextFaint).FontFeatures("tnum").SingleLine().Shrink(0)
		}
		if more {
			ui.Icon(c, icon.Chevron).Size(8, 8).TextColor(pal.TextFaint).Rotate(90 * progress).Shrink(0)
		}
	}
	if !more {
		ui.Row(c).Gap(6).AlignItems(ui.Center).MinHeight(20).Children(func() { head(0) })
		return
	}
	f := v.foldFor("step-"+s.id, false)
	p := ui.CollapsibleBase(c.Key("step-"+s.id), &f.open)
	tr := p.Trigger.Gap(6).AlignItems(ui.Center).MinHeight(20).Label(toolVerb(t) + " " + toolArg(t)).Cursor(ui.CursorPointer)
	tr.Children(func() { head(p.Progress()) })
	if tr.Changed() {
		f.set = true
	}
	if !f.open && p.Progress() == 0 {
		return
	}
	p.Panel(func() {
		ui.Column(c).Gap(4).Margin(6, 0, 0, 0).Padding(8, 10).Radius(8).Background(pal.Chip).Children(func() {
			for _, fc := range t.Files {
				ui.Text(c, fc.Op+" "+fc.Path).Font("monospace").FontSize(11.5).TextColor(pal.TextMuted).Selectable()
			}
			if out != "" {
				ui.Text(c, out).Font("monospace").FontSize(11.5).LineHeight(1.4).TextColor(pal.Text).MaxLines(24).Selectable()
			}
		})
	})
}

func exitFailed(t *ir.ToolCall) bool { return t.ExitCode != nil && *t.ExitCode != 0 }

func failure(s step) string {
	switch {
	case s.status == ir.StatusDeclined:
		return locales.StepDeclined()
	case s.tool.ExitCode != nil && *s.tool.ExitCode != 0:
		return locales.StepExit(*s.tool.ExitCode)
	}
	return locales.StateFailed()
}

func linkTarget(dest string) (string, bool) {
	s := strings.TrimSpace(dest)
	if s == "" {
		return "", false
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
		return s, true
	case "file":
		if u.Path == "" {
			return "", false
		}
		return u.Path, true
	case "":
		if strings.HasPrefix(u.Path, "/") {
			return u.Path, true
		}
	}
	return "", false
}

func openLink(dest string) {
	target, ok := linkTarget(dest)
	if !ok {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	_ = cmd.Start()
}
