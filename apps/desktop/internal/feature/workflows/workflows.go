package workflows

import (
	"encoding/json"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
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
	open    func(loc string)

	view       *ui.Signal[string]
	args       *ui.Signal[string]
	argsMode   *ui.Signal[string]
	tab        *ui.Signal[string]
	busy       *ui.Signal[bool]
	unfold     *ui.Set[string]
	rounds     *ui.Signal[map[string]int]
	focusStep  *ui.Signal[string]
	showScript *ui.Signal[bool]
	formKey    string
	formSigs   map[string]*ui.Signal[string]
}

func New(rem *remote.State, store *local.Store, confirm *widget.Confirm, errText func(error) string, report func(string), open func(loc string)) *Page {
	var pr prefs
	store.Read(prefsSection, &pr)
	v := pr.WorkflowView
	if v != viewRail {
		v = viewGraph
	}
	return &Page{
		rem: rem, store: store, confirm: confirm, errText: errText, report: report, open: open,
		view:       ui.NewSignal(v),
		args:       ui.NewSignal(""),
		argsMode:   ui.NewSignal(argsModeForm),
		tab:        ui.NewSignal(""),
		busy:       ui.NewSignal(false),
		unfold:     ui.NewSet[string](),
		rounds:     ui.NewSignalFunc(map[string]int{}, nil),
		focusStep:  ui.NewSignal(""),
		showScript: ui.NewSignal(false),
		formSigs:   map[string]*ui.Signal[string]{},
	}
}

func (p *Page) Reset() {
	p.args.Set("")
	p.argsMode.Set(argsModeForm)
	p.tab.Set("")
	p.busy.Set(false)
	p.unfold.Clear()
	p.rounds.Set(map[string]int{})
	p.focusStep.Set("")
	p.showScript.Set(false)
	p.formKey = ""
	for _, sig := range p.formSigs {
		sig.Set("")
	}
	clear(p.formSigs)
}

func (p *Page) Entered(loc string) {
	if loc == route.Workflows {
		p.rem.ReloadWorkflows()
	}
}

func (p *Page) setView(v string) {
	p.view.Set(v)
	p.store.Write(prefsSection, prefs{WorkflowView: v})
}

type stat struct {
	live int
	asks bool
}

func (p *Page) Status() {
	rev := widget.Track(p.rem)
	st := ui.NewMemo(func() stat {
		_ = rev.Get()
		var out stat
		for _, w := range p.rem.Workflows().Runs {
			if w.State.Active() {
				out.live++
			}
			out.asks = out.asks || w.State == protocol.WorkflowWaiting || w.State == protocol.WorkflowPending
		}
		return out
	})
	ui.Show(func() bool { return st.Get().asks }, func() {
		widget.StatusIcon("waiting", false, 12)
	}, func() {
		ui.Show(func() bool { return st.Get().live > 0 }, func() {
			ui.Text(func() string { return text.Count(st.Get().live) }).Style(
				theme.FontSize(12), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
			)
		})
	})
}

func (p *Page) List(r *ui.Route) {
	r.Title(locales.NavWorkflows())
	p.list(false)
}

// EmbeddedView renders Workflows management inside the VS Code Settings Editor Tab.
func (p *Page) EmbeddedView() {
	p.list(true)
}

func (p *Page) View(r *ui.Route) {
	ref := r.Param("ref")
	inPanel := widget.InPanel()
	rev := widget.Track(p.rem)
	rt := widget.Router()

	if p.args.Peek() != "" || p.focusStep.Peek() != "" || p.showScript.Peek() || p.formKey != "" {
		c := ui.Current()
		c.Post(func() {
			p.args.Set("")
			p.argsMode.Set(argsModeForm)
			p.focusStep.Set("")
			p.showScript.Set(false)
			p.formKey = ""
			clear(p.formSigs)
		})
	}

	r.Title(func() string {
		_ = rev.Get()
		switch it, _ := p.rem.Workflow(ref); {
		case it.Run != nil && it.Run.ID == ref:
			return it.Run.Title
		case it.Saved != nil && it.Saved.Name == ref:
			return it.Saved.Name
		default:
			return ref
		}
	})

	kind := ui.NewMemo(func() string {
		_ = rev.Get()
		switch it, _ := p.rem.Workflow(ref); {
		case it.Run != nil && it.Run.ID == ref:
			if it.Run.State == protocol.WorkflowPending && !p.rem.WorkflowReadOnly(*it.Run) {
				return "pending"
			}
			return "run"
		case it.Saved != nil && it.Saved.Name == ref:
			return "saved"
		default:
			return "missing"
		}
	})

	ui.DynamicOn(kind.Get, func(k string) {
		widget.WithPanelIf(inPanel, func() {
			switch k {
			case "pending":
				p.pendingDetail(ref, rev, rt)
			case "run":
				p.runDetail(ref, rev, rt)
			case "saved":
				p.savedDetail(ref, rev, rt)
			default:
				widget.Missing(func() widget.MissingSpec {
					_ = rev.Get()
					conn := p.rem.Conn()
					return widget.MissingSpec{
						Icon: icon.Workflow, ID: ref,
						Loaded: p.rem.Loaded(), Offline: conn.State == remote.Disconnected,
						Gone: p.rem.WorkflowNotFound(ref), Error: p.errText(conn.Err),
						Title: locales.WorkflowNotFound(), Open: p.open,
					}
				})
			}
		})
	})
}

func (p *Page) list(embedded bool) {
	rev := widget.Track(p.rem)
	rt := widget.Router()
	list := func() protocol.WorkflowList {
		_ = rev.Get()
		return p.rem.Workflows()
	}
	runs := func() []protocol.Workflow { return list().Runs }
	saved := func() []protocol.SavedWorkflow { return list().Saved }
	empty := ui.NewMemo(func() bool {
		l := list()
		return len(l.Runs) == 0 && len(l.Saved) == 0
	})
	spec := widget.PageSpec{
		Icon: icon.Workflow, Title: locales.NavWorkflows(), Sub: locales.WorkflowsSubtitle(),
		Actions: func() { widget.IconButton(icon.Reload, locales.Refresh(), p.rem.ReloadWorkflows) },
	}
	if embedded {
		widget.EmbeddedPage(spec, func() {
			ui.Show(empty, func() {
				widget.Card(func() {
					widget.Note(locales.WorkflowsEmptyTitle() + " " + locales.WorkflowsEmptyDetail())
				})
			}, func() {
				widget.Section("runs", widget.SectionSpec{
					Title:     locales.WorkflowRuns(),
					CountFunc: func() string { return text.Count(len(runs())) },
				}, func() { runList(p.open, runs) })
				widget.Section("saved", widget.SectionSpec{
					Title:     locales.WorkflowSaved(),
					CountFunc: func() string { return text.Count(len(saved())) },
					Desc:      locales.WorkflowSavedHelp(),
				}, func() { savedList(p.open, saved) })
			})
		})
		return
	}
	ui.Show(empty, func() {
		widget.TopBar(spec.Actions)
		widget.EmptyState(widget.EmptySpec{
			Icon: icon.Workflow, Title: locales.WorkflowsEmptyTitle(), Detail: locales.WorkflowsEmptyDetail(),
			Command: "solax workflow run review.ts",
			Action:  locales.NavProjects(), Run: func() {
				if rt != nil {
					rt.Push(route.Projects)
				}
			},
		})
	}, func() {
		widget.ShowPage(spec, func() {
			widget.Section("runs", widget.SectionSpec{
				Title:     locales.WorkflowRuns(),
				CountFunc: func() string { return text.Count(len(runs())) },
			}, func() { runList(p.open, runs) })
			widget.Section("saved", widget.SectionSpec{
				Title:     locales.WorkflowSaved(),
				CountFunc: func() string { return text.Count(len(saved())) },
				Desc:      locales.WorkflowSavedHelp(),
			}, func() { savedList(p.open, saved) })
		})
	})
}

type runRow struct {
	ID, Name, Title string
	State           protocol.WorkflowState
	CreatedAt       time.Time
}

func runList(open func(loc string), runs func() []protocol.Workflow) {
	ui.Show(func() bool { return len(runs()) == 0 }, func() {
		widget.Note(locales.WorkflowRunsEmpty())
	})
	ui.ForStore(func() []runRow {
		items := runs()
		rows := make([]runRow, len(items))
		for i, w := range items {
			rows[i] = runRow{ID: w.ID, Name: w.Name, Title: w.Title, State: w.State, CreatedAt: w.CreatedAt}
		}
		return rows
	}, func(w runRow) string { return w.ID }, func(w *ui.Store[runRow]) {
		id := w.Peek().ID
		target := route.Workflow(id)
		title := w.Select(func(w *runRow) string { return w.Title })
		name := w.Select(func(w *runRow) string { return w.Name })
		state := w.Select(func(w *runRow) protocol.WorkflowState { return w.State })
		at := w.Select(func(w *runRow) time.Time { return w.CreatedAt })
		widget.ListItem(id, func() bool { return widget.PanelShows(target) }, title, func() {
			if open != nil {
				open(target)
			}
		}, func() {
			widget.StatusIconDynamic(func() string { return string(state.Get()) }, func() bool { return false }, 15)
			ui.Text(title).Style(theme.FontSize(13.5), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			ui.Show(func() bool { return state.Get() == protocol.WorkflowPending }, func() {
				widget.Chip(locales.WorkflowReview(), widget.MarkWarn)
			})
			ui.Show(func() bool { return state.Get() == protocol.WorkflowWaiting }, func() {
				widget.Chip(locales.WorkflowAsks(), widget.MarkWarn)
			})
			ui.Show(func() bool { return name.Get() != "" && name.Get() != title.Get() }, func() {
				widget.Chip(name, widget.MarkQuiet)
			})
			ui.Text(func() string { return text.Ago(at.Get()) }).Style(
				theme.FontSize(12), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
				s.SingleLine(true), s.TextAlign(s.End), s.Width(80), s.NoShrink(true),
			)
		})
	})
}

type savedRow struct{ Name, Description string }

func savedList(open func(loc string), saved func() []protocol.SavedWorkflow) {
	ui.Show(func() bool { return len(saved()) == 0 }, func() {
		widget.Note(locales.WorkflowSavedEmpty())
	})
	ui.ForStore(func() []savedRow {
		items := saved()
		rows := make([]savedRow, len(items))
		for i, w := range items {
			rows[i] = savedRow{Name: w.Name, Description: w.Description}
		}
		return rows
	}, func(w savedRow) string { return w.Name }, func(w *ui.Store[savedRow]) {
		name := w.Peek().Name
		target := route.Workflow(name)
		desc := w.Select(func(w *savedRow) string { return w.Description })
		widget.ListItem("saved-"+name, func() bool { return widget.PanelShows(target) }, name, func() {
			if open != nil {
				open(target)
			}
		}, func() {
			ui.Text(name).Style(theme.FontSize(13.5), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true), s.NoShrink(true))
			ui.Text(desc).Style(theme.FontSize(13), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
		})
	})
}

func (p *Page) pendingDetail(ref string, rev *ui.Signal[uint64], rt *ui.Router) {
	spec := func() previewSpec {
		_ = rev.Get()
		it, _ := p.rem.Workflow(ref)
		if it.Run == nil {
			return previewSpec{Key: ref}
		}
		w := *it.Run
		meta := w.Meta
		if meta.Name == "" {
			meta.Name = w.Title
		}
		return previewSpec{
			Key:            w.ID,
			Meta:           meta,
			Source:         w.Source,
			InitialArgs:    w.Args,
			PendingBanner:  locales.WorkflowPendingBanner(),
			PrimaryLabel:   locales.WorkflowApproveRun(),
			SecondaryLabel: locales.WorkflowReject(),
			OnLaunch: func(args json.RawMessage) {
				p.approve(w.ID, args)
			},
			OnSecondary: func() {
				p.rem.CancelWorkflow(w)
			},
		}
	}
	p.blueprintPage(spec, rev, rt)
}

func (p *Page) approve(id string, args json.RawMessage) {
	p.busy.Set(true)
	p.rem.ApproveWorkflow(id, args, func(_ protocol.Workflow, _ error) {
		p.busy.Set(false)
	})
}

func (p *Page) savedDetail(ref string, rev *ui.Signal[uint64], rt *ui.Router) {
	spec := func() previewSpec {
		_ = rev.Get()
		it, _ := p.rem.Workflow(ref)
		if it.Saved == nil {
			return previewSpec{Key: ref}
		}
		sw := *it.Saved
		meta := sw.Meta
		if meta.Name == "" {
			meta.Name = sw.Name
		}
		if meta.Description == "" {
			meta.Description = sw.Description
		}
		return previewSpec{
			Key:          sw.Name,
			Meta:         meta,
			Source:       sw.Source,
			PrimaryLabel: locales.WorkflowRun(),
			Runs:         it.Runs,
			OnLaunch: func(args json.RawMessage) {
				p.startSavedWithArgs(sw.Name, args)
			},
		}
	}
	p.blueprintPage(spec, rev, rt)
}

func (p *Page) startSavedWithArgs(name string, args json.RawMessage) {
	req := protocol.StartWorkflowRequest{Name: name, Args: args}
	p.start(req)
}

func (p *Page) startSaved(name string) {
	req := protocol.StartWorkflowRequest{Name: name}
	if a := strings.TrimSpace(p.args.Peek()); a != "" {
		if !json.Valid([]byte(a)) {
			p.report(locales.WorkflowArgsInvalid())
			return
		}
		req.Args = json.RawMessage(a)
	}
	p.start(req)
}

func (p *Page) resume(w protocol.Workflow) {
	p.start(protocol.StartWorkflowRequest{Resume: w.ID})
}

func (p *Page) start(req protocol.StartWorkflowRequest) {
	p.busy.Set(true)
	p.rem.StartWorkflow(req, func(w protocol.Workflow) {
		p.open(route.Workflow(w.ID))
	}, func(error) { p.busy.Set(false) })
}

func (p *Page) cancel(w protocol.Workflow) {
	p.confirm.Ask(widget.Question{
		Title: locales.WorkflowCancelQuestion(), Detail: locales.WorkflowCancelDetail(),
		Action: locales.WorkflowCancel(), Keep: locales.WorkflowKeep(), Destroy: true,
		Run: func() { p.rem.CancelWorkflow(w) },
	})
}
