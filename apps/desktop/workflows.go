package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

type wfState struct {
	list   protocol.WorkflowList
	sel    string
	item   protocol.WorkflowItem
	answer string
	tab    string
	code   markdown.Options
	args   string
	busy   bool

	followed map[string]bool
	unfold   map[string]bool
	rounds   map[string]int
	focus    string
}

func (d *desktop) reloadWorkflows() {
	d.do(func(ctx context.Context, c *client.Client) (func(), error) {
		l, err := c.Workflows(ctx)
		return func() {
			d.wf.list = l
			if d.wf.sel != "" {
				d.loadWorkflow(d.wf.sel)
			}
		}, err
	})
}

func (d *desktop) loadWorkflow(ref string) {
	d.do(func(ctx context.Context, c *client.Client) (func(), error) {
		it, err := c.Workflow(ctx, ref)
		return func() {
			if d.wf.sel == ref {
				d.wf.item = it
				if it.Run != nil && it.Run.State.Active() {
					d.followTasks(*it.Run)
				}
			}
		}, err
	})
}

func (d *desktop) openWorkflow(ref string) {
	d.page, d.status = pageWorkflows, ""
	if d.wf.sel != ref {
		d.wf.sel, d.wf.item, d.wf.answer, d.wf.args = ref, protocol.WorkflowItem{}, "", ""
	}
	d.loadWorkflow(ref)
}

func (d *desktop) upsertWorkflow(w protocol.Workflow) {
	found := false
	for i := range d.wf.list.Runs {
		if d.wf.list.Runs[i].ID == w.ID {
			if d.wf.list.Runs[i].UpdatedAt.After(w.UpdatedAt) {
				return
			}
			d.wf.list.Runs[i], found = w, true
		}
	}
	if !found {
		d.wf.list.Runs = append([]protocol.Workflow{w}, d.wf.list.Runs...)
	}
	if d.wf.sel == w.ID {
		d.loadWorkflow(w.ID)
	}
}

func (d *desktop) workflowRun(id string) (protocol.Workflow, bool) {
	for _, w := range d.wf.list.Runs {
		if w.ID == id {
			return w, true
		}
	}
	return protocol.Workflow{}, false
}

func (d *desktop) workflowTask(j protocol.Task) {
	if j.WorkflowID != "" && j.WorkflowID == d.wf.sel && d.page == pageWorkflows {
		d.loadWorkflow(j.WorkflowID)
	}
}

func (d *desktop) workflowsPage(c *ui.Context) {
	switch it := d.wf.item; {
	case d.wf.sel == "":
	case it.Run != nil && it.Run.ID == d.wf.sel:
		d.runDetail(c, *it.Run)
		return
	case it.Saved != nil && it.Saved.Name == d.wf.sel:
		d.savedDetail(c, *it.Saved, it.Runs)
		return
	default:
		d.header(c, pageSpec{icon: workflowIcon, title: d.wf.sel, actions: d.closeWorkflow(c)})
		return
	}
	pal := paletteFor(c)
	runs, saved := d.wf.list.Runs, d.wf.list.Saved
	spec := pageSpec{icon: workflowIcon, title: locales.NavWorkflows(), sub: locales.WorkflowsSubtitle(),
		actions: func() { iconButton(c, "refresh", reloadIcon, locales.Refresh(), pal, d.reloadWorkflows) }}
	if len(runs) == 0 && len(saved) == 0 {
		d.header(c, spec)
		emptyState(c, pal, emptySpec{
			icon: workflowIcon, title: locales.WorkflowsEmptyTitle(), detail: locales.WorkflowsEmptyDetail(),
			command: "solax workflow run review.ts",
			action:  locales.ChatPlaceholder(), run: func() { d.goTo(pageChat) },
		})
		return
	}
	d.showPage(c, spec, func() {
		section(c, "runs", sectionSpec{title: locales.WorkflowRuns(), count: countText(len(runs)), rows: listRows}, func() {
			if len(runs) == 0 {
				note(c, locales.WorkflowRunsEmpty())
			}
			for _, w := range runs {
				d.runItem(c, pal, w)
			}
		})
		section(c, "saved", sectionSpec{
			title: locales.WorkflowSaved(), count: countText(len(saved)), rows: listRows,
			desc: locales.WorkflowSavedHelp(),
		}, func() {
			if len(saved) == 0 {
				note(c, locales.WorkflowSavedEmpty())
			}
			for _, s := range saved {
				d.savedItem(c, pal, s)
			}
		})
	})
}

func (d *desktop) closeWorkflow(c *ui.Context) func() {
	return func() {
		iconButton(c, "close", closeIcon, locales.Close(), paletteFor(c), func() { d.wf.sel = "" })
	}
}

func (d *desktop) runItem(c *ui.Context, pal *palette, w protocol.Workflow) {
	it := listItem(c, w.ID, false, w.Title, func() {
		statusIcon(c, pal, string(w.State), false, 15)
		ui.Text(c, w.Title).FontSize(13.5).TextColor(pal.text).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if w.State == protocol.WorkflowWaiting {
			chip(c, locales.WorkflowAsks(), markWarn)
		}
		if w.Name != "" && w.Name != w.Title {
			chip(c, w.Name, markQuiet)
		}
		ui.Text(c, ago(w.CreatedAt)).FontSize(12).TextColor(pal.textFaint).FontFeatures("tnum").SingleLine().TextAlign(ui.End).Width(80).Shrink(0)
	})
	if it.Clicked() {
		d.openWorkflow(w.ID)
	}
}

func (d *desktop) savedItem(c *ui.Context, pal *palette, s protocol.SavedWorkflow) {
	it := listItem(c, "saved-"+s.Name, false, s.Name, func() {
		ui.Text(c, s.Name).FontSize(13.5).FontWeight(600).TextColor(pal.text).SingleLine().Shrink(0)
		ui.Text(c, s.Description).FontSize(13).TextColor(pal.textMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
	})
	if it.Clicked() {
		d.openWorkflow(s.Name)
	}
}

func (d *desktop) runDetail(c *ui.Context, w protocol.Workflow) {
	tl := buildTimeline(w, d.phasesOf(w))
	sub := stateWord(string(w.State))
	if w.Name != "" && w.Name != w.Title {
		sub = w.Name + " · " + sub
	}
	if r := tl.liveRound(); r != "" {
		sub += " · " + r
	}
	d.showPage(c, pageSpec{icon: workflowIcon, title: w.Title, sub: sub, wide: true, actions: func() {
		if w.State == protocol.WorkflowCancelled && button(c, "resume", locales.WorkflowResumeRun(), plainButton, d.wf.busy) {
			d.resumeWorkflow(w)
		}
		if w.State.Active() && button(c, "cancel", locales.WorkflowCancel(), plainButton, false) {
			id := w.ID
			d.ask(locales.WorkflowCancelQuestion(), locales.WorkflowCancelDetail(), locales.WorkflowCancel(), true, func() {
				d.do(func(ctx context.Context, c *client.Client) (func(), error) {
					nw, err := c.CancelWorkflow(ctx, id)
					return func() { d.upsertWorkflow(nw) }, err
				})
			}).keep = locales.WorkflowKeep()
		}
		d.closeWorkflow(c)()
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
	pal := paletteFor(c)
	var segs []segment
	if len(w.Result) > 0 {
		segs = append(segs, segment{"result", locales.WorkflowResult()})
	}
	if w.Logs != "" {
		segs = append(segs, segment{"log", locales.WorkflowLog()})
	}
	if w.Source != "" {
		segs = append(segs, segment{"script", locales.WorkflowScript()})
	}
	if len(segs) == 0 {
		return
	}
	tab := segs[0].value
	for _, sg := range segs {
		if sg.value == d.wf.tab {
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
			if t, ok := segmented(c, "output-tabs", tab, segs); ok {
				d.wf.tab = t
			}
			ui.Spacer(c)
			iconButton(c, "copy", docIcon, locales.WorkflowCopy(), pal, func() { c.WriteClipboard(text) })
		})
		ui.Column(c).Radius(12).Border(1, pal.divider).Background(pal.panel).Clip().Children(func() {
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

func logView(c *ui.Context, pal *palette, text string) {
	ui.Column(c).Padding(12, sectionPad).Gap(2).Selectable().Children(func() {
		for i, line := range strings.Split(text, "\n") {
			col := pal.text
			switch {
			case strings.HasPrefix(line, "phase: "):
				col = pal.accent
			case strings.HasPrefix(line, "round: "):
				col = pal.attention
			case strings.Contains(line, " failed: "):
				col = pal.danger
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
	pal := paletteFor(c)
	send := func(choice, text string) {
		d.wf.busy = true
		d.do(func(ctx context.Context, c *client.Client) (func(), error) {
			nw, err := c.AnswerWorkflow(ctx, id, choice, text)
			d.update(func() { d.wf.busy = false })
			return func() { d.wf.answer = ""; d.upsertWorkflow(nw) }, err
		})
		if _, err := d.api(); err != nil {
			d.wf.busy = false
		}
	}
	section(c, "question", sectionSpec{
		title: locales.WorkflowQuestion(), lead: func() { avatar(c, workflowIcon, markWarn) },
		footer: func() {
			text := strings.TrimSpace(d.wf.answer)
			if len(q.Options) == 0 {
				if button(c, "answer", locales.WorkflowAnswer(), primaryButton, d.wf.busy || text == "") {
					send(text, "")
				}
				return
			}
			for i, o := range q.Options {
				kind := plainButton
				if i == 0 {
					kind = primaryButton
				}
				if button(c, "option-"+o, o, kind, d.wf.busy) {
					send(o, text)
				}
			}
		},
	}, func() {
		ui.Text(c, q.Prompt).FontSize(13.5).LineHeight(1.5).TextColor(pal.text).Selectable().Padding(14, sectionPad, 6, sectionPad)
		help := locales.WorkflowAnswerHelp()
		if len(q.Options) > 0 {
			help = locales.WorkflowNoteHelp()
		}
		stackRow(c, "answer-text", help, "", func() { textArea(c, "answer-text", &d.wf.answer, "", 56) })
	})
}

func (d *desktop) stepText(st protocol.WorkflowStep) (text, agent string) {
	text = st.Label
	switch st.Kind {
	case "task", "reply":
		if j, ok := d.task(st.Target); ok {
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
	j, ok := d.task(taskID)
	if !ok || !j.State.Active() || len(d.events[j.SessionID]) == 0 {
		return ""
	}
	bs := eventBlocks(d.events[j.SessionID], d.live[j.SessionID], true)
	if n := len(bs); n > 0 && bs[n-1].live && bs[n-1].kind == blockSteps {
		return clip(stepsTitle(bs[n-1]), 72)
	}
	return ""
}

func (d *desktop) followTasks(w protocol.Workflow) {
	for _, st := range w.Steps {
		if st.State != protocol.StepPending || (st.Kind != "task" && st.Kind != "reply") {
			continue
		}
		j, ok := d.task(st.Target)
		if !ok || j.SessionID == "" || d.wf.followed[j.SessionID] {
			continue
		}
		if d.wf.followed == nil {
			d.wf.followed = map[string]bool{}
		}
		d.wf.followed[j.SessionID] = true
		d.loadSession(j.SessionID)
	}
}

func (d *desktop) phasesOf(w protocol.Workflow) []protocol.WorkflowPhase {
	for _, s := range d.wf.list.Saved {
		if w.Name != "" && s.Name == w.Name {
			return s.Meta.Phases
		}
	}
	return nil
}

func (d *desktop) savedDetail(c *ui.Context, s protocol.SavedWorkflow, runs []protocol.Workflow) {
	pal := paletteFor(c)
	d.showPage(c, pageSpec{icon: workflowIcon, title: s.Name, sub: s.Description, actions: d.closeWorkflow(c)}, func() {
		section(c, "start", sectionSpec{
			title: locales.WorkflowRunTitle(), desc: locales.WorkflowRunHelp(),
			footer: func() {
				if button(c, "run", locales.WorkflowRun(), primaryButton, d.wf.busy) {
					d.startSaved(s.Name)
				}
			},
		}, func() {
			if s.Meta.WhenToUse != "" {
				row(c, "when", locales.WorkflowWhen(), s.Meta.WhenToUse, nil)
			}
			for i, p := range s.Meta.Phases {
				row(c, "phase-"+p.Title, locales.WorkflowPhase(i+1, p.Title), p.Detail, nil)
			}
			stackRow(c, "args", locales.WorkflowArgs(), locales.WorkflowArgsHelp(), func() {
				textArea(c, "args", &d.wf.args, `{"goal": "…"}`, 72)
			})
		})
		section(c, "runs", sectionSpec{title: locales.WorkflowRuns(), count: countText(len(runs)), rows: listRows}, func() {
			if len(runs) == 0 {
				note(c, locales.WorkflowRunsEmpty())
			}
			for _, w := range runs {
				d.runItem(c, pal, w)
			}
		})
		if s.Source != "" {
			section(c, "script", sectionSpec{title: locales.WorkflowScript()}, func() { d.codeView(c, "ts", s.Source) })
		}
	})
}

func (d *desktop) startSaved(name string) {
	req := protocol.StartWorkflowRequest{Name: name}
	if a := strings.TrimSpace(d.wf.args); a != "" {
		if !json.Valid([]byte(a)) {
			d.status = locales.WorkflowArgsInvalid()
			return
		}
		req.Args = json.RawMessage(a)
	}
	d.startWorkflow(req)
}

func (d *desktop) startWorkflow(req protocol.StartWorkflowRequest) {
	d.wf.busy = true
	d.do(func(ctx context.Context, c *client.Client) (func(), error) {
		w, err := c.StartWorkflow(ctx, req)
		d.update(func() { d.wf.busy = false })
		return func() {
			d.upsertWorkflow(w)
			d.openWorkflow(w.ID)
		}, err
	})
	if _, err := d.api(); err != nil {
		d.wf.busy = false
	}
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

func monoText(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).Font("monospace").FontSize(12).LineHeight(1.5).TextColor(paletteFor(c).text).Selectable()
}

func (d *desktop) workflowCount(c *ui.Context, pal *palette) {
	live, asks := 0, false
	for _, w := range d.wf.list.Runs {
		if w.State.Active() {
			live++
		}
		asks = asks || w.State == protocol.WorkflowWaiting
	}
	switch {
	case asks:
		statusIcon(c, pal, "waiting", false, 12)
	case live > 0:
		ui.Textf(c, "%d", live).FontSize(12).TextColor(pal.textFaint).FontFeatures("tnum")
	}
}
