package workflows

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/transcript"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (p *Page) runDetail(c *ui.Context, w protocol.Workflow) {
	tl := buildTimeline(w, p.phasesOf(w))
	sub := text.StateWord(string(w.State))
	if w.Name != "" && w.Name != w.Title {
		sub = w.Name + " · " + sub
	}
	if r := tl.liveRound(); r != "" {
		sub += " · " + r
	}
	rt := c.Router()
	widget.ShowPage(c, widget.PageSpec{Icon: icon.Workflow, Title: w.Title, Sub: sub, Wide: true, Actions: func() {
		if w.State == protocol.WorkflowCancelled && widget.Button(c, "resume", locales.WorkflowResumeRun(), widget.PlainButton, p.busy) {
			p.resume(rt, w)
		}
		if w.State.Active() && widget.Button(c, "cancel", locales.WorkflowCancel(), widget.PlainButton, false) {
			p.cancel(w.ID)
		}
		closeButton(c)()
	}}, func() {
		if q, ok := openQuestion(w); ok && w.State == protocol.WorkflowWaiting {
			p.questionView(c, w.ID, q)
		}
		if w.State == protocol.WorkflowFailed {
			p.failureCallout(c, w, tl)
		}
		summary(c, w, tl)
		if len(w.Steps) > 0 {
			p.progress(c, tl)
		}
		p.outputView(c, w)
	})
}

func (p *Page) outputView(c *ui.Context, w protocol.Workflow) {
	pal := theme.For(c)
	var segs []widget.Segment
	if len(w.Result) > 0 {
		segs = append(segs, widget.Segment{Value: "result", Label: locales.WorkflowResult()})
	}
	if w.Logs != "" {
		segs = append(segs, widget.Segment{Value: "log", Label: locales.WorkflowLog()})
	}
	if w.Source != "" {
		segs = append(segs, widget.Segment{Value: "script", Label: locales.WorkflowScript()})
	}
	if len(segs) == 0 {
		return
	}
	tab := segs[0].Value
	for _, sg := range segs {
		if sg.Value == p.tab {
			tab = p.tab
		}
	}
	out := ""
	switch tab {
	case "result":
		out = resultText(w.Result)
	case "log":
		out = strings.TrimRight(w.Logs, "\n")
	case "script":
		out = w.Source
	}
	ui.Column(c.Key("output")).Gap(10).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			if t, ok := widget.Segmented(c, "output-tabs", tab, segs); ok {
				p.tab = t
			}
			ui.Spacer(c)
			widget.IconButton(c, "copy", icon.Doc, locales.WorkflowCopy(), func() { c.WriteClipboard(out) })
		})
		ui.Column(c).Radius(12).Border(1, pal.Divider).Background(pal.Panel).Clip().Children(func() {
			switch tab {
			case "log":
				logView(c, pal, out)
			case "result":
				lang := "json"
				if !json.Valid([]byte(out)) {
					lang = ""
				}
				p.codeView(c, lang, out)
			default:
				p.codeView(c, "ts", out)
			}
		})
	})
}

func (p *Page) codeView(c *ui.Context, lang, code string) {
	fence := strings.Repeat("`", max(3, longestRun(code, '`')+1))
	ui.Column(c).Padding(4, 2).Children(func() {
		markdown.View(c, fence+lang+"\n"+code+"\n"+fence, &p.code)
	})
}

func longestRun(s string, r rune) int {
	most, n := 0, 0
	for _, x := range s {
		if x == r {
			n++
			most = max(most, n)
		} else {
			n = 0
		}
	}
	return most
}

func logView(c *ui.Context, pal *theme.Palette, log string) {
	ui.Column(c).Padding(12, widget.SectionPad).Gap(2).Selectable().Children(func() {
		for i, line := range strings.Split(log, "\n") {
			col := pal.Text
			switch {
			case strings.HasPrefix(line, "phase: "):
				col = pal.Accent
			case strings.HasPrefix(line, "round: "):
				col = pal.Attention
			case strings.Contains(line, " failed: "):
				col = pal.Danger
			}
			ui.Text(c.Key(i), line).Font("monospace").FontSize(12).LineHeight(1.5).TextColor(col)
		}
	})
}

func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var b bytes.Buffer
	if json.Indent(&b, raw, "", "  ") != nil {
		return string(raw)
	}
	return b.String()
}

type question struct {
	Prompt  string   `json:"prompt"`
	Options []string `json:"options"`
}

func openQuestion(w protocol.Workflow) (question, bool) {
	for _, st := range w.Steps {
		if st.Kind != "ask" || st.State != protocol.StepPending {
			continue
		}
		var q question
		if json.Unmarshal([]byte(st.Target), &q) == nil {
			return q, true
		}
	}
	return question{}, false
}

func (p *Page) questionView(c *ui.Context, id string, q question) {
	pal := theme.For(c)
	send := func(choice, note string) {
		p.busy = true
		p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
			nw, err := c.AnswerWorkflow(ctx, id, choice, note)
			return func() { p.answer = ""; p.rem.UpsertWorkflow(nw) }, err
		}, func(error) { p.busy = false })
	}
	widget.Section(c, "question", widget.SectionSpec{
		Title: locales.WorkflowQuestion(), Lead: func() { widget.Avatar(c, icon.Workflow, widget.MarkWarn) },
		Footer: func() {
			answer := strings.TrimSpace(p.answer)
			if len(q.Options) == 0 {
				if widget.Button(c, "answer", locales.WorkflowAnswer(), widget.PrimaryButton, p.busy || answer == "") {
					send(answer, "")
				}
				return
			}
			for i, o := range q.Options {
				kind := widget.PlainButton
				if i == 0 {
					kind = widget.PrimaryButton
				}
				if widget.Button(c, "option-"+o, o, kind, p.busy) {
					send(o, answer)
				}
			}
		},
	}, func() {
		ui.Text(c, q.Prompt).FontSize(13.5).LineHeight(1.5).TextColor(pal.Text).Selectable().Padding(14, widget.SectionPad, 6, widget.SectionPad)
		help := locales.WorkflowAnswerHelp()
		if len(q.Options) > 0 {
			help = locales.WorkflowNoteHelp()
		}
		widget.StackRow(c, "answer-text", help, "", func() { widget.TextArea(c, "answer-text", &p.answer, "", 56) })
	})
}

func (p *Page) stepText(st protocol.WorkflowStep) (label, agent string) {
	label = st.Label
	switch st.Kind {
	case "task", "reply":
		if j, ok := p.rem.Task(st.Target); ok {
			agent = j.Agent
			if label == "" {
				label = j.Title
			}
		}
	case "ask":
		var q question
		if label == "" && json.Unmarshal([]byte(st.Target), &q) == nil {
			label = q.Prompt
		}
	}
	if label == "" {
		label = st.Target
	}
	if label == "" {
		label = st.Kind
	}
	return label, agent
}

func (p *Page) activity(taskID string) string {
	j, ok := p.rem.Task(taskID)
	if !ok || !j.State.Active() {
		return ""
	}
	ses := p.rem.Session(j.SessionID)
	return transcript.Activity(ses.Events, transcript.LiveItems(ses.Live))
}

func (p *Page) phasesOf(w protocol.Workflow) []protocol.WorkflowPhase {
	for _, s := range p.rem.Workflows().Saved {
		if w.Name != "" && s.Name == w.Name {
			return s.Meta.Phases
		}
	}
	return nil
}
