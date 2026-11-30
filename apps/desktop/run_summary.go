package main

import (
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (d *desktop) runSummary(c *ui.Context, w protocol.Workflow, tl timeline) {
	pal := theme.For(c)
	ui.Column(c.Key("summary")).Radius(12).Border(1, pal.Divider).Background(pal.Panel).Clip().Dividers(1, pal.Divider).Children(func() {
		ui.Row(c).Dividers(1, pal.Divider).Children(func() {
			col := pal.Text
			switch w.State {
			case protocol.WorkflowFailed:
				col = pal.Danger
			case protocol.WorkflowWaiting:
				col = pal.Attention
			}
			summaryCell(c, pal, locales.FieldStatus(), statusSub(w, tl), func() {
				widget.StatusIcon(c, string(w.State), false, 15)
				ui.Text(c, capital(text.StateWord(string(w.State)))).FontSize(16).FontWeight(600).TextColor(col).SingleLine()
			})

			when := clock(w.CreatedAt) + " → " + clock(w.UpdatedAt)
			if tl.live {
				when = locales.WorkflowSince(clock(w.CreatedAt))
			}
			summaryCell(c, pal, locales.WorkflowDuration(), when, func() {
				ui.Box(c).Height(20).Grow(1).Draw(func(p *ui.Painter, r ui.Rect) {
					if tl.live {
						p.AnimationFrameRate(2)
					}
					label := ui.Span{Text: span(tl.elapsed(p.Now())), Size: 16, Weight: 600, Color: pal.Text}
					_, h := p.MeasureText(0, label)
					p.RichText(r.X, r.Y+(r.H-h)/2, 0, label)
				})
			})

			summaryCell(c, pal, locales.WorkflowStepsLabel(), stepsSub(w, tl), func() {
				ui.Textf(c, "%d", len(w.Steps)).FontSize(16).FontWeight(600).TextColor(pal.Text).FontFeatures("tnum").SingleLine()
			})

			by := locales.WorkflowByYou()
			if w.RequestedBy == "super" {
				by = locales.NavChat()
			}
			summaryCell(c, pal, locales.WorkflowStartedBy(), text.Ago(w.CreatedAt), func() {
				ui.Text(c, by).FontSize(16).FontWeight(600).TextColor(pal.Text).SingleLine()
			})
		})

		ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(5, 10, 5, 18).Children(func() {
			ui.Text(c, w.ID).Font("monospace").FontSize(11.5).TextColor(pal.TextFaint).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0).Selectable()
			id := w.ID
			widget.IconButton(c, "copy-id", icon.Doc, locales.WorkflowCopy(), func() { c.WriteClipboard(id) })
			ui.Spacer(c)
			if w.ResumeFrom != "" {
				ui.Text(c, locales.WorkflowResumes()).FontSize(11.5).TextColor(pal.TextFaint).SingleLine().Shrink(0)
				b := ui.ButtonBase(c.Key("resume-from")).Label(w.ResumeFrom).Padding(2, 4).Radius(5)
				if b.Hovered() {
					b.Background(pal.RowHover)
				}
				b.Children(func() {
					ui.Text(c, w.ResumeFrom).Font("monospace").FontSize(11.5).TextColor(pal.Accent).SingleLine()
				})
				if b.Clicked() {
					c.Router().Push(route.Workflow(w.ResumeFrom))
				}
			}
		})
	})
}

func summaryCell(c *ui.Context, pal *theme.Palette, label, sub string, value func()) {
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(5).Padding(14, 18, 13, 18).Children(func() {
		ui.Text(c, label).FontSize(11.5).TextColor(pal.TextFaint).SingleLine()
		ui.Row(c).Height(22).Gap(7).AlignItems(ui.Center).Children(value)
		ui.Text(c, sub).FontSize(12).TextColor(pal.TextMuted).FontFeatures("tnum").SingleLine().Ellipsis("…")
	})
}

func statusSub(w protocol.Workflow, tl timeline) string {
	if r := tl.liveRound(); r != "" {
		return r
	}
	for _, ph := range tl.phases {
		for _, b := range ph.blocks {
			if b.inLoop && !b.cont && b.all().loopState() == "failed" {
				text, _ := loopChip(b)
				return text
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
	for _, s := range w.Steps {
		if s.Kind == "task" {
			tasks++
		}
		switch {
		case s.State == protocol.StepFailed:
			failed++
		case s.State == protocol.StepPending && (s.Kind == "task" || s.Kind == "reply"):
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
				text, _ := loopChip(b)
				return out + " · " + loopName(b) + ": " + text
			}
		}
	}
	return out
}

func (d *desktop) failureCallout(c *ui.Context, w protocol.Workflow, tl timeline) {
	pal := theme.For(c)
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
		text, _ := d.stepText(bad.WorkflowStep)
		title = locales.WorkflowStepFailed(text)
		if bad.round > 0 {
			title = locales.WorkflowStepFailedIn(bad.round, text)
		}
	}
	ui.Row(c.Key("failure")).Gap(12).AlignItems(ui.Start).Padding(12, 14, 12, 16).Radius(12).
		Border(1, pal.Danger.Alpha(0.35)).Background(pal.DangerBg).Children(func() {
		ui.Box(c).Padding(1, 0, 0, 0).Shrink(0).Children(func() { widget.StatusIcon(c, "failed", true, 15) })
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, title).FontSize(13.5).FontWeight(600).TextColor(pal.Text)
			if w.Error != "" {
				ui.Text(c, w.Error).Font("monospace").FontSize(12).LineHeight(1.55).TextColor(pal.Danger).Selectable()
			}
		})
		ui.Row(c).Gap(8).Shrink(0).Children(func() {
			if bad != nil && (bad.Kind == "task" || bad.Kind == "reply") && bad.Target != "" {
				if widget.Button(c, "open-failed", locales.WorkflowOpenTask(), widget.PlainButton, false) {
					c.Router().Push(route.Task(bad.Target))
				}
			}
			if widget.Button(c, "resume", locales.WorkflowResumeRun(), widget.PrimaryButton, d.wf.busy) {
				d.resumeWorkflow(c.Router(), w)
			}
		})
	})
}

func (d *desktop) resumeWorkflow(rt *ui.Router, w protocol.Workflow) {
	req := protocol.StartWorkflowRequest{Source: w.Source, Resume: w.ID}
	if req.Source == "" {
		req.Name = w.Name
	}
	d.startWorkflow(rt, req)
}

func clock(t time.Time) string { return t.Local().Format("15:04") }

func capital(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}
