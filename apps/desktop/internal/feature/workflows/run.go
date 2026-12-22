package workflows

import (
	"bytes"
	"encoding/json"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/transcript"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (p *Page) runDetail(ref string, rev *ui.Signal[uint64], rt *ui.Router) {
	run := func() protocol.Workflow {
		_ = rev.Get()
		it, _ := p.rem.Workflow(ref)
		if it.Run == nil {
			return protocol.Workflow{}
		}
		return *it.Run
	}
	peekRun := func() protocol.Workflow {
		it, _ := p.rem.Workflow(ref)
		if it.Run == nil {
			return protocol.Workflow{}
		}
		return *it.Run
	}

	widget.ShowPage(widget.PageSpec{
		Icon:      icon.Workflow,
		TitleFunc: func() string { return run().Title },
		SubFunc: func() string {
			w := run()
			tl := buildTimeline(w)
			sub := text.StateWord(string(w.State))
			if w.Name != "" && w.Name != w.Title {
				sub = w.Name + " · " + sub
			}
			if r := tl.liveRound(); r != "" {
				sub += " · " + r
			}
			return sub
		},
		Wide: true,
		Actions: func() {
			ui.Show(func() bool { return run().State == protocol.WorkflowCancelled && !p.rem.WorkflowReadOnly(run()) }, func() {
				widget.Button(locales.WorkflowResumeRun(), widget.PlainButton, p.busy, func() {
					p.resume(peekRun())
				})
			})
			ui.Show(func() bool { return run().State.Active() && p.rem.CanCancelWorkflow(run()) }, func() {
				widget.Button(locales.WorkflowCancel(), widget.PlainButton, false, func() {
					p.cancel(peekRun())
				})
			})
		},
	}, func() {
		scroll := ui.NewScrollState()
		var lastFocus string
		answers := make(map[string]*ui.Signal[string])
		ui.Dynamic(func() {
			w := run()
			tl := buildTimeline(w)
			if len(tl.phases) > 0 {
				p.progress(tl, rt, scroll, &lastFocus)
			}
			if w.State.Active() && !p.rem.WorkflowReadOnly(w) {
				for _, step := range w.Steps {
					if step.Kind != "ask" || step.State != protocol.StepPending {
						continue
					}
					q, ok := p.rem.Question(w.ID, step)
					if !ok {
						continue
					}
					if answers[step.Key] == nil {
						answers[step.Key] = ui.NewSignal("")
					}
					p.questionView(w.ID, step.Key, q, answers[step.Key])
				}
			}
			if w.State == protocol.WorkflowFailed {
				p.failureCallout(w, tl, rt)
			}
			summary(w, tl, rt)
			p.outputView(w)
		})
	})
}

func (p *Page) outputView(w protocol.Workflow) {
	c := ui.Current()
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
	activeTab := func() string {
		cur := p.tab.Get()
		for _, sg := range segs {
			if sg.Value == cur {
				return cur
			}
		}
		return segs[0].Value
	}
	tabSig := ui.NewSignal(ui.Untrack(activeTab))
	ui.Watch(activeTab, func(v, _ string) {
		if tabSig.Peek() != v {
			tabSig.Set(v)
		}
	})

	textFor := func(tab string) string {
		switch tab {
		case "result":
			return resultText(w.Result)
		case "log":
			return strings.TrimRight(w.Logs, "\n")
		case "script":
			return w.Source
		}
		return ""
	}

	ui.Column().Key("output").Style(s.Gap(10)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			widget.Segmented(tabSig, segs, func(t string) { p.tab.Set(t) })
			ui.Spacer()
			widget.IconButton(icon.Doc, locales.WorkflowCopy(), func() {
				c.WriteClipboard(textFor(tabSig.Peek()))
			})
		})
		ui.Column().Style(
			s.Radius(12), s.BorderWidth(1), s.BorderColor(theme.Divider),
			s.Background(theme.Panel), s.Overflow(s.Clip),
		).Children(func() {
			ui.Dynamic(func() {
				tab := tabSig.Get()
				out := textFor(tab)
				switch tab {
				case "log":
					logView(out)
				case "result":
					lang := "json"
					if !json.Valid([]byte(out)) {
						lang = ""
					}
					p.codeView(lang, out)
				default:
					p.codeView("ts", out)
				}
			})
		})
	})
}

func (p *Page) codeView(lang, code string) {
	fence := strings.Repeat("`", max(3, longestRun(code, '`')+1))
	ui.Column().Style(s.Padding(4, 2)).Children(func() {
		ui.DynamicOn(theme.BaseFontSize, func(size int) {
			markdown.View(fence+lang+"\n"+code+"\n"+fence, &markdown.Options{
				Theme:     &markdown.Theme{FontSize: float32(size)},
				CodeBlock: func(b *markdown.CodeBlockView) { b.Body() },
			})
		})
	})
}

func longestRun(str string, r rune) int {
	most, n := 0, 0
	for _, x := range str {
		if x == r {
			n++
			most = max(most, n)
		} else {
			n = 0
		}
	}
	return most
}

func logView(log string) {
	ui.Column().Selectable().Style(s.Padding(12, widget.SectionPad), s.Gap(2)).Children(func() {
		for i, line := range strings.Split(log, "\n") {
			col := theme.Text
			switch {
			case strings.HasPrefix(line, "phase: "):
				col = theme.Accent
			case strings.HasPrefix(line, "round: "):
				col = theme.Attention
			case strings.Contains(line, " failed: "):
				col = theme.Danger
			}
			ui.Text(line).Key(i).Style(s.Font("monospace"), theme.FontSize(12), s.LineHeight(1.5), s.TextColor(col))
		}
	})
}

func resultText(raw json.RawMessage) string {
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return str
	}
	var b bytes.Buffer
	if json.Indent(&b, raw, "", "  ") != nil {
		return string(raw)
	}
	return b.String()
}

func (p *Page) questionView(id, key string, q protocol.WorkflowQuestion, answer *ui.Signal[string]) {
	sending := ui.NewSignal(false)
	send := func(choice, note string) {
		sending.Set(true)
		p.rem.AnswerWorkflow(id, protocol.AnswerRequest{StepKey: key, Choice: choice, Text: note}, func(err error) {
			sending.Set(false)
			if err == nil {
				answer.Set("")
			}
		})
	}
	widget.Section("question-"+key, widget.SectionSpec{
		Title: locales.WorkflowQuestion(),
		Lead:  func() { widget.Avatar(icon.Workflow, widget.MarkWarn) },
		Footer: func() {
			widget.Button(locales.Dismiss(), widget.PlainButton, sending, func() {
				p.rem.DeclineWorkflow(id, key)
			})
			if len(q.Options) == 0 {
				widget.Button(locales.WorkflowAnswer(), widget.PrimaryButton, func() bool {
					return sending.Get() || strings.TrimSpace(answer.Get()) == ""
				}, func() {
					send("", strings.TrimSpace(answer.Peek()))
				})
				return
			}
			for i, opt := range q.Options {
				o := opt
				kind := widget.PlainButton
				if i == 0 {
					kind = widget.PrimaryButton
				}
				widget.Button(o, kind, sending, func() {
					send(o, strings.TrimSpace(answer.Peek()))
				})
			}
		},
	}, func() {
		ui.Text(q.Prompt).Selectable().Style(
			theme.FontSize(13.5), s.LineHeight(1.5), s.TextColor(theme.Text),
			s.Padding(14, widget.SectionPad, 6, widget.SectionPad),
		)
		help := locales.WorkflowAnswerHelp()
		if len(q.Options) > 0 {
			help = locales.WorkflowNoteHelp()
		}
		widget.StackRow("answer-text-"+key, help, "", func() { widget.TextArea(answer, "", 56) })
	})
}

func (p *Page) stepText(st protocol.WorkflowStep) (label, target string) {
	label = st.Label
	switch st.Kind {
	case "task", "reply":
		if j, ok := p.rem.Task(st.Target); ok {
			target = p.rem.TaskTargetLabel(j)
			if label == "" {
				label = j.Title
			}
			label = j.Label(label)
		}
	case "ask":
		if label == "" && st.Question != nil {
			label = st.Question.Prompt
		}
	}
	if label == "" {
		label = st.Target
	}
	if label == "" {
		label = st.Kind
	}
	return label, target
}

func (p *Page) activity(taskID string) string {
	j, ok := p.rem.Task(taskID)
	if !ok || !j.State.Active() {
		return ""
	}
	ses := p.rem.TaskSession(j)
	return transcript.Activity(ses.Events, ses.Live)
}
