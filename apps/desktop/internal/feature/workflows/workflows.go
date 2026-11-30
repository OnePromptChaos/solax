package workflows

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

const prefsSection = "workflows"

type prefs struct {
	WorkflowView string `json:"workflowView,omitempty"`
}

type Page struct {
	rem     *remote.State
	store   *local.Store
	confirm *widget.Confirm
	errText func(error) string
	report  func(string)
	code    markdown.Options

	view string
	pageState
}

type pageState struct {
	ref    string
	args   string
	answer string
	tab    string
	busy   bool
	unfold map[string]bool
	rounds map[string]int
	focus  string
}

func New(rem *remote.State, store *local.Store, confirm *widget.Confirm, errText func(error) string, report func(string)) *Page {
	p := &Page{
		rem: rem, store: store, confirm: confirm, errText: errText, report: report,
		code: markdown.Options{
			Theme:     &markdown.Theme{FontSize: 13},
			CodeBlock: func(c *ui.Context, b *markdown.CodeBlockView) { b.Body(c) },
		},
	}
	var pr prefs
	store.Read(prefsSection, &pr)
	p.view = pr.WorkflowView
	return p
}

func (p *Page) Reset() { p.pageState = pageState{} }

func (p *Page) Entered(loc string) {
	if loc == route.Workflows() {
		p.rem.ReloadWorkflows()
	}
}

func (p *Page) setView(v string) {
	p.view = v
	p.store.Write(prefsSection, prefs{WorkflowView: v})
}

func (p *Page) Status(c *ui.Context) {
	live, asks := 0, false
	for _, w := range p.rem.Workflows().Runs {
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

func (p *Page) View(c *ui.Context, r *ui.Route) {
	ref := r.Param("ref")
	if ref == "" {
		r.Title(locales.NavWorkflows())
		p.list(c)
		return
	}
	if p.ref != ref {
		p.ref, p.answer, p.args = ref, "", ""
	}
	switch it, _ := p.rem.Workflow(ref); {
	case it.Run != nil && it.Run.ID == ref:
		r.Title(it.Run.Title)
		p.runDetail(c, *it.Run)
	case it.Saved != nil && it.Saved.Name == ref:
		r.Title(it.Saved.Name)
		p.savedDetail(c, *it.Saved, it.Runs)
	default:
		r.Title(ref)
		conn := p.rem.Conn()
		widget.Missing(c, widget.MissingSpec{
			Icon: icon.Workflow, ID: ref,
			Loaded: p.rem.Loaded(), Offline: conn.State == remote.Disconnected, Gone: p.rem.WorkflowNotFound(ref), Error: p.errText(conn.Err),
			Title: locales.WorkflowNotFound(), Back: locales.AllWorkflows(), List: route.Workflows(),
		})
	}
}

func (p *Page) list(c *ui.Context) {
	pal := theme.For(c)
	rt := c.Router()
	list := p.rem.Workflows()
	runs, saved := list.Runs, list.Saved
	spec := widget.PageSpec{Icon: icon.Workflow, Title: locales.NavWorkflows(), Sub: locales.WorkflowsSubtitle(),
		Actions: func() { widget.IconButton(c, "refresh", icon.Reload, locales.Refresh(), p.rem.ReloadWorkflows) }}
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

func closeButton(c *ui.Context) func() {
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

func (p *Page) savedDetail(c *ui.Context, s protocol.SavedWorkflow, runs []protocol.Workflow) {
	pal := theme.For(c)
	rt := c.Router()
	widget.ShowPage(c, widget.PageSpec{Icon: icon.Workflow, Title: s.Name, Sub: s.Description, Actions: closeButton(c)}, func() {
		widget.Section(c, "start", widget.SectionSpec{
			Title: locales.WorkflowRunTitle(), Desc: locales.WorkflowRunHelp(),
			Footer: func() {
				if widget.Button(c, "run", locales.WorkflowRun(), widget.PrimaryButton, p.busy) {
					p.startSaved(rt, s.Name)
				}
			},
		}, func() {
			if s.Meta.WhenToUse != "" {
				widget.Row(c, "when", locales.WorkflowWhen(), s.Meta.WhenToUse, nil)
			}
			for i, ph := range s.Meta.Phases {
				widget.Row(c, "phase-"+ph.Title, locales.WorkflowPhase(i+1, ph.Title), ph.Detail, nil)
			}
			widget.StackRow(c, "args", locales.WorkflowArgs(), locales.WorkflowArgsHelp(), func() {
				widget.TextArea(c, "args", &p.args, `{"goal": "…"}`, 72)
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
			widget.Section(c, "script", widget.SectionSpec{Title: locales.WorkflowScript()}, func() { p.codeView(c, "ts", s.Source) })
		}
	})
}

func (p *Page) startSaved(rt *ui.Router, name string) {
	req := protocol.StartWorkflowRequest{Name: name}
	if a := strings.TrimSpace(p.args); a != "" {
		if !json.Valid([]byte(a)) {
			p.report(locales.WorkflowArgsInvalid())
			return
		}
		req.Args = json.RawMessage(a)
	}
	p.start(rt, req)
}

func (p *Page) resume(rt *ui.Router, w protocol.Workflow) {
	req := protocol.StartWorkflowRequest{Source: w.Source, Resume: w.ID}
	if req.Source == "" {
		req.Name = w.Name
	}
	p.start(rt, req)
}

func (p *Page) start(rt *ui.Router, req protocol.StartWorkflowRequest) {
	p.busy = true
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		w, err := c.StartWorkflow(ctx, req)
		return func() {
			p.rem.UpsertWorkflow(w)
			rt.Push(route.Workflow(w.ID))
		}, err
	}, func(error) { p.busy = false })
}

func (p *Page) cancel(id string) {
	p.confirm.Ask(widget.Question{
		Title: locales.WorkflowCancelQuestion(), Detail: locales.WorkflowCancelDetail(),
		Action: locales.WorkflowCancel(), Keep: locales.WorkflowKeep(), Destroy: true,
		Run: func() {
			p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
				nw, err := c.CancelWorkflow(ctx, id)
				return func() { p.rem.UpsertWorkflow(nw) }, err
			}, nil)
		},
	})
}
