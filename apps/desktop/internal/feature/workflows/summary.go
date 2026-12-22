package workflows

import (
	"time"
	"unicode"
	"unicode/utf8"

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

func summary(w protocol.Workflow, tl timeline, rt *ui.Router) {
	c := ui.Current()
	ui.Column().Key("summary").Dividers(s.Rule{Width: 1, Color: s.Palette.Border}).Style(
		s.Radius(12), s.BorderWidth(1), s.BorderColor(theme.Divider),
		s.Background(theme.Panel), s.Overflow(s.Clip),
	).Children(func() {
		ui.Row().Dividers(s.Rule{Width: 1, Color: s.Palette.Border}).Children(func() {
			col := theme.Text
			switch w.State {
			case protocol.WorkflowFailed:
				col = theme.Danger
			case protocol.WorkflowWaiting:
				col = theme.Attention
			}
			summaryCell(locales.FieldStatus(), statusSub(w, tl), func() {
				widget.StatusIcon(string(w.State), false, 15)
				ui.Text(capital(text.StateWord(string(w.State)))).Style(theme.FontSize(16), s.FontWeight(600), s.TextColor(col), s.SingleLine(true))
			})

			when := clock(w.CreatedAt) + " → " + clock(w.UpdatedAt)
			if tl.live {
				when = locales.WorkflowSince(clock(w.CreatedAt))
			}
			summaryCell(locales.WorkflowDuration(), when, func() {
				ui.Box().Style(theme.TextHeight(20), s.Grow(1)).Draw(func(p *ui.Painter, r ui.Rect) {
					pal := theme.Peek(p.Theme())
					if tl.live {
						p.AnimationFrameRate(2)
					}
					l := p.ShapeText(span(tl.elapsed(p.Now())), s.Of(theme.PaintFontSize(16), s.FontWeight(600)), 0)
					p.Text(l, r.X, r.Y+(r.H-l.Height)/2, pal.Text)
				})
			})

			summaryCell(locales.WorkflowStepsLabel(), stepsSub(w, tl), func() {
				ui.Textf("%d", len(w.Steps)).Style(theme.FontSize(16), s.FontWeight(600), s.TextColor(theme.Text), s.FontFeatures("tnum"), s.SingleLine(true))
			})

			by := locales.WorkflowByYou()
			if w.RequestedBy == "super" || w.RequestedBy == "delegate" || w.ParentSessionID != "" {
				by = locales.ParentSession()
			}
			summaryCell(locales.WorkflowStartedBy(), text.Ago(w.CreatedAt), func() {
				ui.Text(by).Style(theme.FontSize(16), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true))
			})
		})

		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(5, 10, 5, 18)).Children(func() {
			ui.Text(w.ID).Selectable().Style(
				s.Font("monospace"), theme.FontSize(11.5), s.TextColor(theme.TextFaint),
				s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
			)
			id := w.ID
			widget.IconButton(icon.Doc, locales.WorkflowCopy(), func() { c.WriteClipboard(id) })
			ui.Spacer()
			if w.ResumeFrom != "" {
				from := w.ResumeFrom
				ui.Text(locales.WorkflowResumes()).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.NoShrink(true))
				ui.ButtonBase().Key("resume-from").Label(from).Style(
					s.Padding(2, 4), s.Radius(5),
					s.Dynamic(func() s.Attr { return s.Hover(s.Background(theme.For().RowHover)) }),
				).Children(func() {
					ui.Text(from).Style(s.Font("monospace"), theme.FontSize(11.5), s.TextColor(theme.Accent), s.SingleLine(true))
				}).OnClick(func() {
					if rt != nil {
						rt.Push(route.Workflow(from))
					}
				})
			}
		})
	})
}

func summaryCell(label, sub string, value func()) {
	ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(5), s.Padding(14, 18, 13, 18)).Children(func() {
		ui.Text(label).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true))
		ui.Row().Style(theme.TextHeight(22), s.Gap(7), s.Align(s.Center)).Children(value)
		ui.Text(sub).Style(theme.FontSize(12), s.TextColor(theme.TextMuted), s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"))
	})
}

func statusSub(w protocol.Workflow, tl timeline) string {
	if r := tl.liveRound(); r != "" {
		return r
	}
	for _, ph := range tl.phases {
		for _, b := range ph.blocks {
			if b.inLoop && !b.cont && b.all().loopState() == "failed" {
				label, _ := loopChip(b)
				return label
			}
		}
	}
	if w.State == protocol.WorkflowWaiting {
		return locales.WorkflowWaitsForAnswer()
	}
	if n := len(tl.phases); n > 0 && tl.phases[0].title != "" {
		return locales.WorkflowPhaseCount(n)
	}
	return ""
}

func stepsSub(w protocol.Workflow, tl timeline) string {
	tasks, failed, working := 0, 0, 0
	for _, st := range w.Steps {
		if st.Kind == "task" {
			tasks++
		}
		switch {
		case st.State == protocol.StepFailed:
			failed++
		case st.State == protocol.StepPending && (st.Kind == "task" || st.Kind == "reply"):
			working++
		}
	}
	out := locales.WorkflowTaskCount(tasks)
	switch {
	case failed > 0:
		return out + " · " + locales.WorkflowFailedCount(failed)
	case tl.live && working > 0:
		return out + " · " + locales.WorkflowWorkingCount(working)
	}
	for _, ph := range tl.phases {
		for _, b := range ph.blocks {
			if b.inLoop && !b.cont {
				label, _ := loopChip(b)
				return out + " · " + loopName(b) + ": " + label
			}
		}
	}
	return out
}

func (p *Page) failureCallout(w protocol.Workflow, tl timeline, rt *ui.Router) {
	var bad *tlStep
	for _, ph := range tl.phases {
		for i := range ph.steps {
			if ph.steps[i].state == "failed" {
				bad = &ph.steps[i]
			}
		}
	}
	title := locales.WorkflowRunFailed()
	if bad != nil {
		label, _ := p.stepText(bad.WorkflowStep)
		title = locales.WorkflowStepFailed(label)
		if bad.round > 0 {
			title = locales.WorkflowStepFailedIn(bad.round, label)
		}
	}
	ui.Row().Key("failure").Style(
		s.Gap(12), s.Align(s.Start), s.Padding(12, 14, 12, 16), s.Radius(12),
		s.BorderWidth(1), s.BorderColor(func() s.Color { return theme.For().Danger.Alpha(0.35) }),
		s.Background(theme.DangerBg),
	).Children(func() {
		ui.Box().Style(s.Padding(1, 0, 0, 0), s.NoShrink(true)).Children(func() { widget.StatusIcon("failed", true, 15) })
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Text(title).Style(theme.FontSize(13.5), s.FontWeight(600), s.TextColor(theme.Text))
			if w.Error != "" {
				ui.Text(w.Error).Selectable().Style(s.Font("monospace"), theme.FontSize(12), s.LineHeight(1.55), s.TextColor(theme.Danger))
			}
		})
		ui.Row().Style(s.Gap(8), s.NoShrink(true)).Children(func() {
			if bad != nil && (bad.Kind == "task" || bad.Kind == "reply") && bad.Target != "" {
				target := bad.Target
				widget.Button(locales.WorkflowOpenTask(), widget.PlainButton, false, func() {
					if rt != nil {
						rt.Push(route.Task(target))
					}
				})
			}
			if !p.rem.WorkflowReadOnly(w) {
				widget.Button(locales.WorkflowResumeRun(), widget.PrimaryButton, p.busy, func() {
					p.resume(w)
				})
			}
		})
	})
}

func clock(t time.Time) string { return t.Local().Format("15:04") }

func capital(str string) string {
	r, n := utf8.DecodeRuneInString(str)
	return string(unicode.ToUpper(r)) + str[n:]
}
