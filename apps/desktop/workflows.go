package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/transcript"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/internal/shell"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

type wfState struct {
	confirm *widget.Confirm

	ref    string
	answer string
	tab    string
	view   string
	code   markdown.Options
	args   string
	busy   bool

	unfold map[string]bool
	rounds map[string]int
	focus  string
}

func (d *desktop) workflowsPage(c *ui.Context, r *ui.Route) {
	ref := r.Param("ref")
	if ref == "" {
		r.Title(locales.NavWorkflows())
		d.workflowList(c)
		return
	}
	if d.wf.ref != ref {
		d.wf.ref, d.wf.answer, d.wf.args = ref, "", ""
	}
	switch it, _ := d.rem.Workflow(ref); {
	case it.Run != nil && it.Run.ID == ref:
		r.Title(it.Run.Title)
		d.runDetail(c, *it.Run)
	case it.Saved != nil && it.Saved.Name == ref:
		r.Title(it.Saved.Name)
		d.savedDetail(c, *it.Saved, it.Runs)
	default:
		r.Title(ref)
		conn := d.rem.Conn()
		widget.Missing(c, widget.MissingSpec{
			Icon: icon.Workflow, ID: ref,
			Loaded: d.rem.Loaded(), Offline: conn.State == remote.Disconnected, Gone: d.rem.WorkflowNotFound(ref), Error: shell.ErrorText(conn.Err),
			Title: locales.WorkflowNotFound(), Back: locales.AllWorkflows(), List: route.Workflows(),
		})
	}
}

func (d *desktop) workflowList(c *ui.Context) {
	pal := theme.For(c)
	rt := c.Router()
	list := d.rem.Workflows()
	runs, saved := list.Runs, list.Saved
	spec := widget.PageSpec{Icon: icon.Workflow, Title: locales.NavWorkflows(), Sub: locales.WorkflowsSubtitle(),
		Actions: func() { widget.IconButton(c, "refresh", icon.Reload, locales.Refresh(), d.rem.ReloadWorkflows) }}
	if len(runs) == 0 && len(saved) == 0 {
		widget.Header(c, spec)
		widget.EmptyState(c, widget.EmptySpec{
			Icon: icon.Workflow, Title: locales.WorkflowsEmptyTitle(), Detail: locales.WorkflowsEmptyDetail(),
			Command: "solax workflow run review.ts",
			Action:  locales.ChatPlaceholder(), Run: func() { rt.Push(route.Chat()) },
		})
		return
	}
	widget.ShowPage(c, spec, func() {
		widget.Section(c, "runs", widget.SectionSpec{Title: locales.WorkflowRuns(), Count: text.Count(len(runs))}, func() {
			if len(runs) == 0 {
				widget.Note(c, locales.WorkflowRunsEmpty())
			}
			for _, w := range runs {
				runItem(c, pal, rt, w)
			}
		})
		widget.Section(c, "saved", widget.SectionSpec{
			Title: locales.WorkflowSaved(), Count: text.Count(len(saved)),
			Desc: locales.WorkflowSavedHelp(),
		}, func() {
			if len(saved) == 0 {
				widget.Note(c, locales.WorkflowSavedEmpty())
			}
			for _, s := range saved {
				savedItem(c, pal, rt, s)
			}
		})
	})
}

func closeWorkflow(c *ui.Context) func() {
	rt := c.Router()
	return func() {
		widget.IconButton(c, "close", icon.Close, locales.Close(), func() { rt.Push(route.Workflows()) })
	}
}

func runItem(c *ui.Context, pal *theme.Palette, rt *ui.Router, w protocol.Workflow) {
	it := widget.ListItem(c, w.ID, false, w.Title, func() {
		widget.StatusIcon(c, string(w.State), false, 15)
		ui.Text(c, w.Title).FontSize(13.5).TextColor(pal.Text).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if w.State == protocol.WorkflowWaiting {
			widget.Chip(c, locales.WorkflowAsks(), widget.MarkWarn)
		}
		if w.Name != "" && w.Name != w.Title {
			widget.Chip(c, w.Name, widget.MarkQuiet)
		}
		ui.Text(c, text.Ago(w.CreatedAt)).FontSize(12).TextColor(pal.TextFaint).FontFeatures("tnum").SingleLine().TextAlign(ui.End).Width(80).Shrink(0)
	})
	if it.Clicked() {
		rt.Push(route.Workflow(w.ID))
	}
}

func savedItem(c *ui.Context, pal *theme.Palette, rt *ui.Router, s protocol.SavedWorkflow) {
	it := widget.ListItem(c, "saved-"+s.Name, false, s.Name, func() {
		ui.Text(c, s.Name).FontSize(13.5).FontWeight(600).TextColor(pal.Text).SingleLine().Shrink(0)
		ui.Text(c, s.Description).FontSize(13).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
	})
	if it.Clicked() {
		rt.Push(route.Workflow(s.Name))
	}
}

func (d *desktop) runDetail(c *ui.Context, w protocol.Workflow) {
	tl := buildTimeline(w, d.phasesOf(w))
	sub := text.StateWord(string(w.State))
	if w.Name != "" && w.Name != w.Title {
		sub = w.Name + " · " + sub
	}
	if r := tl.liveRound(); r != "" {
		sub += " · " + r
	}
	rt := c.Router()
	widget.ShowPage(c, widget.PageSpec{Icon: icon.Workflow, Title: w.Title, Sub: sub, Wide: true, Actions: func() {
		if w.State == protocol.WorkflowCancelled && widget.Button(c, "resume", locales.WorkflowResumeRun(), widget.PlainButton, d.wf.busy) {
			d.resumeWorkflow(rt, w)
		}
		if w.State.Active() && widget.Button(c, "cancel", locales.WorkflowCancel(), widget.PlainButton, false) {
			id := w.ID
			d.wf.confirm.Ask(widget.Question{
				Title: locales.WorkflowCancelQuestion(), Detail: locales.WorkflowCancelDetail(),
				Action: locales.WorkflowCancel(), Keep: locales.WorkflowKeep(), Destroy: true,
				Run: func() {
					d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
						nw, err := c.CancelWorkflow(ctx, id)
						return func() { d.rem.UpsertWorkflow(nw) }, err
					}, nil)
				},
			})
		}
		closeWorkflow(c)()
	}}, func() {
		if q, ok := openQuestion(w); ok && w.State == protocol.WorkflowWaiting {
			d.questionView(c, w.ID, q)
		}
		if w.State == protocol.WorkflowFailed {
			d.failureCallout(c, w, tl)
		}
		d.runSummary(c, w, tl)
		if len(w.Steps) > 0 {
			d.runView(c, tl)
		}
		d.outputView(c, w)
	})
}

func (d *desktop) outputView(c *ui.Context, w protocol.Workflow) {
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
		if sg.Value == d.wf.tab {
			tab = d.wf.tab
		}
	}
	text := ""
	switch tab {
	case "result":
		text = resultText(w.Result)
	case "log":
		text = strings.TrimRight(w.Logs, "\n")
	case "script":
		text = w.Source
	}
	ui.Column(c.Key("output")).Gap(10).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			if t, ok := widget.Segmented(c, "output-tabs", tab, segs); ok {
				d.wf.tab = t
			}
			ui.Spacer(c)
			widget.IconButton(c, "copy", icon.Doc, locales.WorkflowCopy(), func() { c.WriteClipboard(text) })
		})
		ui.Column(c).Radius(12).Border(1, pal.Divider).Background(pal.Panel).Clip().Children(func() {
			switch tab {
			case "log":
				logView(c, pal, text)
			case "result":
				lang := "json"
				if !json.Valid([]byte(text)) {
					lang = ""
				}
				d.codeView(c, lang, text)
			default:
				d.codeView(c, "ts", text)
			}
		})
	})
}

func (d *desktop) codeView(c *ui.Context, lang, code string) {
	if d.wf.code.CodeBlock == nil {
		d.wf.code.CodeBlock = func(c *ui.Context, b *markdown.CodeBlockView) { b.Body(c) }
		d.wf.code.Theme = &markdown.Theme{FontSize: 13}
	}
	fence := strings.Repeat("`", max(3, longestRun(code, '`')+1))
	ui.Column(c).Padding(4, 2).Children(func() {
		markdown.View(c, fence+lang+"\n"+code+"\n"+fence, &d.wf.code)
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

func logView(c *ui.Context, pal *theme.Palette, text string) {
	ui.Column(c).Padding(12, widget.SectionPad).Gap(2).Selectable().Children(func() {
		for i, line := range strings.Split(text, "\n") {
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

func (d *desktop) questionView(c *ui.Context, id string, q question) {
	pal := theme.For(c)
	send := func(choice, text string) {
		d.wf.busy = true
		d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
			nw, err := c.AnswerWorkflow(ctx, id, choice, text)
			return func() { d.wf.answer = ""; d.rem.UpsertWorkflow(nw) }, err
		}, func(error) { d.wf.busy = false })
	}
	widget.Section(c, "question", widget.SectionSpec{
		Title: locales.WorkflowQuestion(), Lead: func() { widget.Avatar(c, icon.Workflow, widget.MarkWarn) },
		Footer: func() {
			text := strings.TrimSpace(d.wf.answer)
			if len(q.Options) == 0 {
				if widget.Button(c, "answer", locales.WorkflowAnswer(), widget.PrimaryButton, d.wf.busy || text == "") {
					send(text, "")
				}
				return
			}
			for i, o := range q.Options {
				kind := widget.PlainButton
				if i == 0 {
					kind = widget.PrimaryButton
				}
				if widget.Button(c, "option-"+o, o, kind, d.wf.busy) {
					send(o, text)
				}
			}
		},
	}, func() {
		ui.Text(c, q.Prompt).FontSize(13.5).LineHeight(1.5).TextColor(pal.Text).Selectable().Padding(14, widget.SectionPad, 6, widget.SectionPad)
		help := locales.WorkflowAnswerHelp()
		if len(q.Options) > 0 {
			help = locales.WorkflowNoteHelp()
		}
		widget.StackRow(c, "answer-text", help, "", func() { widget.TextArea(c, "answer-text", &d.wf.answer, "", 56) })
	})
}

func (d *desktop) stepText(st protocol.WorkflowStep) (text, agent string) {
	text = st.Label
	switch st.Kind {
	case "task", "reply":
		if j, ok := d.rem.Task(st.Target); ok {
			agent = j.Agent
			if text == "" {
				text = j.Title
			}
		}
	case "ask":
		var q question
		if text == "" && json.Unmarshal([]byte(st.Target), &q) == nil {
			text = q.Prompt
		}
	}
	if text == "" {
		text = st.Target
	}
	if text == "" {
		text = st.Kind
	}
	return text, agent
}

func (d *desktop) activity(taskID string) string {
	j, ok := d.rem.Task(taskID)
	if !ok || !j.State.Active() {
		return ""
	}
	ses := d.rem.Session(j.SessionID)
	return transcript.Activity(ses.Events, transcript.LiveItems(ses.Live))
}

func (d *desktop) phasesOf(w protocol.Workflow) []protocol.WorkflowPhase {
	for _, s := range d.rem.Workflows().Saved {
		if w.Name != "" && s.Name == w.Name {
			return s.Meta.Phases
		}
	}
	return nil
}

func (d *desktop) savedDetail(c *ui.Context, s protocol.SavedWorkflow, runs []protocol.Workflow) {
	pal := theme.For(c)
	rt := c.Router()
	widget.ShowPage(c, widget.PageSpec{Icon: icon.Workflow, Title: s.Name, Sub: s.Description, Actions: closeWorkflow(c)}, func() {
		widget.Section(c, "start", widget.SectionSpec{
			Title: locales.WorkflowRunTitle(), Desc: locales.WorkflowRunHelp(),
			Footer: func() {
				if widget.Button(c, "run", locales.WorkflowRun(), widget.PrimaryButton, d.wf.busy) {
					d.startSaved(rt, s.Name)
				}
			},
		}, func() {
			if s.Meta.WhenToUse != "" {
				widget.Row(c, "when", locales.WorkflowWhen(), s.Meta.WhenToUse, nil)
			}
			for i, p := range s.Meta.Phases {
				widget.Row(c, "phase-"+p.Title, locales.WorkflowPhase(i+1, p.Title), p.Detail, nil)
			}
			widget.StackRow(c, "args", locales.WorkflowArgs(), locales.WorkflowArgsHelp(), func() {
				widget.TextArea(c, "args", &d.wf.args, `{"goal": "…"}`, 72)
			})
		})
		widget.Section(c, "runs", widget.SectionSpec{Title: locales.WorkflowRuns(), Count: text.Count(len(runs))}, func() {
			if len(runs) == 0 {
				widget.Note(c, locales.WorkflowRunsEmpty())
			}
			for _, w := range runs {
				runItem(c, pal, rt, w)
			}
		})
		if s.Source != "" {
			widget.Section(c, "script", widget.SectionSpec{Title: locales.WorkflowScript()}, func() { d.codeView(c, "ts", s.Source) })
		}
	})
}

func (d *desktop) startSaved(rt *ui.Router, name string) {
	req := protocol.StartWorkflowRequest{Name: name}
	if a := strings.TrimSpace(d.wf.args); a != "" {
		if !json.Valid([]byte(a)) {
			d.sh.ReportError(locales.WorkflowArgsInvalid())
			return
		}
		req.Args = json.RawMessage(a)
	}
	d.startWorkflow(rt, req)
}

func (d *desktop) startWorkflow(rt *ui.Router, req protocol.StartWorkflowRequest) {
	d.wf.busy = true
	d.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		w, err := c.StartWorkflow(ctx, req)
		return func() {
			d.rem.UpsertWorkflow(w)
			rt.Push(route.Workflow(w.ID))
		}, err
	}, func(error) { d.wf.busy = false })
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

func (d *desktop) workflowsStatus(c *ui.Context) {
	live, asks := 0, false
	for _, w := range d.rem.Workflows().Runs {
		if w.State.Active() {
			live++
		}
		asks = asks || w.State == protocol.WorkflowWaiting
	}
	switch {
	case asks:
		widget.StatusIcon(c, "waiting", false, 12)
	case live > 0:
		ui.Textf(c, "%d", live).FontSize(12).TextColor(theme.For(c).TextFaint).FontFeatures("tnum")
	}
}
