package tasks

import (
	"context"
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/transcript"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Page struct {
	rem        *remote.State
	errText    func(error) string
	open       func(loc string)
	openTab    func(loc string)
	onOpenTask func(taskID string)
	revealFile func(path string)
	sendTask   func(j protocol.Task, body string, images []acp.ContentBlockImage, done func(error))

	drafts   map[string]*composerState
	viewers  map[string]*transcript.Viewer
	quotes   *widget.QuoteStore
	images   *widget.ImageStore
	stopping map[string]bool
	stopSeq  *ui.Signal[int]
}

type composerState struct {
	draft   *ui.Signal[string]
	sending *ui.Signal[bool]
	views   int
}

func New(rem *remote.State, errText func(error) string, open func(loc string)) *Page {
	return &Page{
		rem: rem, errText: errText, open: open,
		sendTask: rem.SendTask,
		drafts:   make(map[string]*composerState),
		viewers:  make(map[string]*transcript.Viewer),
		quotes:   widget.NewQuoteStore("tq"),
		images:   widget.NewImageStore(),
		stopping: make(map[string]bool),
		stopSeq:  ui.NewSignal(0),
	}
}

func (p *Page) Reset() {
	for _, d := range p.drafts {
		d.draft.Set("")
	}
	clear(p.drafts)
	clear(p.viewers)
	p.quotes.Clear()
	p.images.ClearAll()
	p.stopping = make(map[string]bool)
	p.stopSeq.Update(func(n int) int { return n + 1 })
}

func (p *Page) SetOpenTab(fn func(loc string)) {
	p.openTab = fn
}

func (p *Page) SetOnOpenTask(fn func(taskID string)) {
	p.onOpenTask = fn
}

func (p *Page) SetRevealFile(fn func(path string)) {
	p.revealFile = fn
	for _, v := range p.viewers {
		v.RevealFile = fn
	}
}

func (p *Page) viewerFor(id string) *transcript.Viewer {
	v := p.viewers[id]
	if v == nil {
		v = &transcript.Viewer{
			Task:       p.rem.Task,
			Run:        p.rem.Run,
			Open:       p.open,
			RevealFile: p.revealFile,
		}
		p.viewers[id] = v
	}
	return v
}

func (p *Page) ensureDraft(taskID string) *composerState {
	d := p.drafts[taskID]
	if d == nil {
		d = &composerState{
			draft:   ui.NewSignal(""),
			sending: ui.NewSignal(false),
		}
		p.drafts[taskID] = d
	}
	return d
}

func (p *Page) AttachQuote(taskID string, q widget.CodeQuote) {
	if taskID == "" {
		return
	}
	p.ensureDraft(taskID)
	p.quotes.Add(taskID, q)
}

func (p *Page) View(r *ui.Route) {
	id := r.Param("id")
	inPanel := widget.InPanel()
	rev := widget.Track(p.rem)
	rt := widget.Router()
	isInfo := func() bool {
		if rt != nil && rt.Path() == route.Task(id) {
			return rt.Query("tab") == "info"
		}
		return r.Query("tab") == "info"
	}

	r.Title(func() string {
		_ = rev.Get()
		if j, ok := p.rem.Task(id); ok {
			return j.Label(j.Title)
		}
		return id
	})

	found := ui.NewMemo(func() bool {
		_ = rev.Get()
		_, ok := p.rem.Task(id)
		return ok
	})

	ui.Show(found, func() {
		widget.WithPanelIf(inPanel, func() { p.detail(id, rev, isInfo) })
	}, func() {
		widget.WithPanelIf(inPanel, func() {
			widget.Missing(func() widget.MissingSpec {
				_ = rev.Get()
				conn := p.rem.Conn()
				return widget.MissingSpec{
					Icon: icon.Tasks, ID: id,
					Loaded: p.rem.Loaded(), Offline: conn.State == remote.Disconnected,
					Gone: p.rem.TaskNotFound(id), Error: p.errText(conn.Err),
					Title: locales.TaskNotFound(), Open: p.open,
				}
			})
		})
	})
}

func (p *Page) detail(id string, rev *ui.Signal[uint64], isInfo func() bool) {
	if p.onOpenTask != nil {
		p.onOpenTask(id)
	}
	inPanel := widget.InPanel()
	liveRev := widget.Track(p.rem.Live())
	task := func() protocol.Task {
		_ = rev.Get()
		j, _ := p.rem.Task(id)
		return j
	}
	peekTask := func() protocol.Task {
		j, _ := p.rem.Task(id)
		return j
	}

	ui.Show(isInfo, func() {
		widget.WithPanelIf(inPanel, func() {
			p.infoView(id, task, peekTask)
		})
	}, func() {
		widget.WithPanelIf(inPanel, func() {
			if inPanel {
				p.panelMetaBar(task)
			} else {
				widget.Header(widget.PageSpec{
					TitleFunc: func() string { return task().Title },
					SubFunc: func() string {
						j := task()
						return j.Label(p.rem.TaskTargetLabel(j) + " · " + text.StateWord(string(j.State)))
					},
				})
			}
			p.lineageBar(id, rev, task)

			p.viewerFor(id).View(func() []transcript.Block {
				_ = liveRev.Get()
				j := task()
				ses := p.rem.TaskSession(j)
				return transcript.TaskBlocks(j, ses.Events, ses.Live, ses.Inputs...)
			}, nil)

			ui.Show(func() bool { return p.rem.TaskAccess(task()).CanPrompt }, func() {
				d := p.ensureDraft(id)
				d.views++
				ui.OnCleanup(func() {
					d.views--
					p.releaseDraft(id, d)
				})
				p.composer(task, peekTask, d)
			}, func() {
				p.footer(task)
			})
		})
	})
}

func (p *Page) releaseDraft(id string, d *composerState) {
	if p.drafts[id] == d && d.views == 0 && !d.sending.Peek() && d.draft.Peek() == "" && len(p.quotes.List(id)) == 0 && !p.images.Has(id) {
		delete(p.drafts, id)
	}
}

func (p *Page) composerContext(j protocol.Task) widget.ComposerContext {
	machine := j.Machine
	if m, ok := p.rem.TaskMachine(j); ok {
		machine = m.Name
	}
	return widget.ComposerContext{
		AgentIcon: icon.Runtime(p.rem.TaskRuntime(j)),
		Agent:     p.rem.TaskTargetLabel(j),
		Project:   j.Project,
		Machine:   machine,
	}
}

func (p *Page) composer(task, peekTask func() protocol.Task, d *composerState) {
	draft, sending := d.draft, d.sending
	filesRev := widget.Track(p.rem.Files())
	canSteer := func() bool {
		j := task()
		return j.State == protocol.TaskRunning && p.rem.TaskCanSteer(j)
	}

	widget.PendingTray(widget.PendingSpec{
		Inputs: func() []protocol.PendingInput {
			return p.rem.TaskSession(task()).Inputs
		},
		CanSteer: canSteer,
		ShowFrom: true,
		Steer:    func(inputID string) { p.steerInput(peekTask().SessionID, inputID) },
		Cancel:   func(inputID string) { p.cancelInput(peekTask().SessionID, inputID) },
	})

	widget.Composer{
		Key: "follow-up",
		PlaceholderFunc: func() string {
			j := task()
			label := p.rem.TaskTargetLabel(j)
			switch {
			case j.State == protocol.TaskCancelled:
				return locales.TaskWasCancelled()
			case j.State.Active():
				return locales.TaskQueue(label)
			}
			return locales.TaskFollowUp(label)
		},
		Draft: draft,
		Busy:  sending.Get,
		Commands: func() []command.Command {
			return p.rem.TaskCommands(task())
		},
		Mentions: &widget.MentionSource{
			Items: func(query string) ([]widget.MentionItem, bool, string) {
				machineID, root, online := p.rem.TaskWorkspace(task())
				if machineID == "" || root == "" {
					return nil, false, ""
				}
				if !online {
					return nil, false, locales.FilesLspOffline()
				}
				_ = filesRev.Get()
				entries, loading, errText := p.rem.WorkspaceFiles(machineID, root, query)
				return widget.MentionItemsFromWorkspace(entries), loading, errText
			},
		},
		MentionsEnabled: func() bool {
			machineID, root, _ := p.rem.TaskWorkspace(task())
			return machineID != "" && root != ""
		},
		Disabled: func() bool { return task().State == protocol.TaskCancelled },
		CanStop:  func() bool { return task().State.Active() && p.rem.TaskAccess(task()).CanStop },
		Stopping: func() bool {
			_ = p.stopSeq.Get()
			return p.stopping[task().ID]
		},
		Context: func() widget.ComposerContext {
			return p.composerContext(task())
		},
		Config: widget.SessionConfigSpec{
			Model:  func() protocol.RuntimeModel { return p.rem.TaskModel(task()) },
			Models: func() []protocol.ModelInfo { return p.rem.TaskModels(task()) },
			Editable: func() bool {
				return p.rem.CanConfigureTask(task())
			},
			Apply: func(configID acp.SessionConfigID, value string, done func(error)) {
				p.rem.SetTaskConfig(peekTask(), configID, value, done)
			},
		},
		Quotes: func() []widget.CodeQuote {
			_ = p.quotes.Rev()
			return p.quotes.List(task().ID)
		},
		OnOpenQuote: func(q widget.CodeQuote) {
			widget.OpenCodeQuote(q, p.openTab, p.open)
		},
		OnRemoveQuote: func(quoteID string) {
			id := peekTask().ID
			p.quotes.Remove(quoteID, id)
			p.releaseDraft(id, d)
		},
		Images:   p.images,
		ImageKey: func() string { return task().ID },
		OnRemoveImage: func(imageID string) {
			id := peekTask().ID
			p.images.Remove(id, imageID)
			p.releaseDraft(id, d)
		},
		Send: func(body string) {
			before := draft.Peek()
			j := peekTask()
			quotes := slices.Clone(p.quotes.List(j.ID))
			pendingImgs := p.images.List(j.ID)
			imageBlocks := p.images.Blocks(j.ID)
			payload := widget.FormatCodeQuotes(quotes, body)
			if payload == "" && len(imageBlocks) == 0 {
				return
			}
			sending.Set(true)
			send := p.sendTask
			if send == nil {
				send = p.rem.SendTask
			}
			send(j, payload, imageBlocks, func(err error) {
				sending.Set(false)
				if err == nil {
					if draft.Peek() == before {
						draft.Set("")
					}
					p.quotes.RemoveSent(quotes, j.ID)
					p.images.RemoveSent(j.ID, pendingImgs)
				}
				p.releaseDraft(j.ID, d)
			})
		},
		Stop: func() { p.interrupt(peekTask()) },
	}.View()
}

func (p *Page) interrupt(j protocol.Task) {
	stopping := p.stopping
	if stopping[j.ID] {
		return
	}
	stopping[j.ID] = true
	p.stopSeq.Update(func(n int) int { return n + 1 })
	p.rem.InterruptTask(j, func(error) {
		delete(stopping, j.ID)
		p.stopSeq.Update(func(n int) int { return n + 1 })
	})
}

func (p *Page) steerInput(sessionID, inputID string) {
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		return nil, c.SteerSessionInput(ctx, sessionID, inputID)
	}, nil)
}

func (p *Page) cancelInput(sessionID, inputID string) {
	p.rem.Do(func(ctx context.Context, c *client.Client) (func(), error) {
		return nil, c.CancelSessionInput(ctx, sessionID, inputID)
	}, nil)
}

func (p *Page) footer(task func() protocol.Task) {
	widget.MetaFooter(func() widget.ComposerContext {
		return p.composerContext(task())
	}, func() protocol.RuntimeModel {
		return p.rem.TaskModel(task())
	}, func() []protocol.ModelInfo {
		return p.rem.TaskModels(task())
	})
}
