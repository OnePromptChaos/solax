package shell

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/remotepath"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (sh *Shell) panelBar(remRev *ui.Signal[uint64]) {
	hasBack := func() bool {
		rt := sh.panel.router.Get()
		return rt != nil && rt.CanGoBack()
	}
	ui.Row().Key("panel-bar").Style(
		s.Height(widget.WorkbenchBar), s.NoShrink(true), s.Align(s.Center), s.Padding(4, 8, 0, 8), s.Gap(4),
		s.Background(theme.Chrome),
	).Children(func() {
		ui.Show(hasBack, func() {
			widget.IconButton(icon.Back, locales.ActionBack(), func() {
				if rt := sh.panel.router.Peek(); rt != nil {
					rt.Back()
				}
			})
		})

		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(4), s.Overflow(s.ClipX)).Children(func() {
			sh.panelModePills(remRev)
		})

		canPromote := func() bool {
			loc, _ := sh.panel.location()
			p := pathOf(loc)
			return p != "" && p != route.Files && p != route.Changes
		}
		ui.Show(canPromote, func() {
			widget.IconButton(icon.Promote, locales.PromoteToTab(), sh.PromotePanel)
		})
		widget.IconButtonDynamic(func() *ui.SVG {
			if sh.panel.wide.Get() {
				return icon.Narrow
			}
			return icon.Widen
		}, func() string {
			if sh.panel.wide.Get() {
				return locales.NarrowPanel()
			}
			return locales.WidenPanel()
		}, sh.panel.widen)
		widget.IconButton(icon.Close, text.Tip(locales.ClosePanel(), "panel.toggle"), sh.panel.close)
	})
}

func (sh *Shell) panelModePills(remRev *ui.Signal[uint64]) {
	ui.Dynamic(func() {
		_ = remRev.Get()
		detailLoc, _ := sh.panel.location()
		detailPath := pathOf(detailLoc)
		isInfo := route.IsTaskInfo(detailLoc)

		if sh.hasPage(route.Files) {
			sh.modePill("files", icon.Folder, locales.PanelFiles(), detailPath == route.Files, 92, func() {
				sh.Open(route.Files)
			})
		}
		if sh.hasPage(route.Changes) {
			label := locales.PanelChanges()
			if sh.changeCount != nil {
				if n := sh.changeCount(); n > 0 {
					label = label + " " + text.Count(n)
				}
			}
			sh.modePill("changes", icon.GitBranch, label, detailPath == route.Changes, 112, func() {
				sh.Open(route.Changes)
			})
		}

		fileLoc, fileLabel := sh.quickFileTarget(detailLoc)
		if fileLoc != "" {
			target := fileLoc
			sh.modePill("file", icon.Doc, fileLabel, detailPath == route.File, 140, func() {
				sh.OpenPanel(target)
			})
		}

		taskID, taskLabel := sh.quickTaskTarget(detailPath)
		if taskID != "" {
			curID, isTask := route.TaskID(detailPath)
			taskActive := isTask && curID == taskID && !isInfo
			infoActive := isTask && curID == taskID && isInfo
			id := taskID
			sh.modePill("task", icon.Bot, taskLabel, taskActive, 120, func() {
				sh.Open(route.Task(id))
			})
			sh.modePill("info", icon.Tasks, locales.PanelInfo(), infoActive, 90, func() {
				sh.Open(route.TaskInfo(id))
			})
		}

		runRef, runLabel := sh.quickRunTarget(detailPath)
		if runRef != "" {
			_, isRun := route.WorkflowRef(detailPath)
			ref := runRef
			sh.modePill("run", icon.Workflow, runLabel, isRun, 140, func() {
				sh.Open(route.Workflow(ref))
			})
		}
	})
}

func (sh *Shell) quickFileTarget(detailLoc string) (string, string) {
	loc := ""
	if pathOf(detailLoc) == route.File {
		loc = detailLoc
	} else if last := sh.panel.lastFile.Get(); last != "" {
		loc = last
	}
	if loc == "" {
		return "", ""
	}
	_, fp, ok := route.ParseFileTab(loc)
	if !ok {
		return "", ""
	}
	label := remotepath.FileName(fp)
	if label == "" {
		label = locales.PanelFiles()
	}
	return loc, label
}

func (sh *Shell) quickTaskTarget(detailPath string) (string, string) {
	if id, ok := route.TaskID(detailPath); ok {
		if j, ok := sh.rem.Task(id); ok {
			if j.Number > 0 {
				return j.ID, j.Code()
			}
			if j.Title != "" {
				return j.ID, j.Title
			}
		}
		return id, locales.NavTasks()
	}
	tasks := sh.rem.Tasks()
	for _, j := range tasks {
		if j.State.Active() {
			return taskPillID(j)
		}
	}
	if len(tasks) > 0 {
		return taskPillID(tasks[0])
	}
	return "", ""
}

func taskPillID(j protocol.Task) (string, string) {
	if j.Number > 0 {
		return j.ID, j.Code()
	}
	if j.Title != "" {
		return j.ID, j.Title
	}
	return j.ID, locales.NavTasks()
}

func (sh *Shell) quickRunTarget(detailPath string) (string, string) {
	if ref, ok := route.WorkflowRef(detailPath); ok {
		if it, ok := sh.rem.Workflow(ref); ok {
			if it.Run != nil && it.Run.Title != "" {
				return ref, it.Run.Title
			}
			if it.Saved != nil && it.Saved.Name != "" {
				return ref, it.Saved.Name
			}
		}
		return ref, locales.PanelRun()
	}
	runs := sh.rem.Workflows().Runs
	for _, w := range runs {
		if w.State == protocol.WorkflowWaiting || w.State.Active() {
			label := w.Title
			if label == "" {
				label = locales.PanelRun()
			}
			return w.ID, label
		}
	}
	return "", ""
}

func (sh *Shell) modePill(key string, svg *ui.SVG, label string, active bool, maxW float32, onClick func()) {
	ui.ButtonBase().Key("rmode-"+key).Label(label).Tooltip(label).Style(
		s.Height(26), s.Padding(0, 9), s.Gap(6), s.Radius(6), s.Align(s.Center), s.NoShrink(true), s.MaxWidth(maxW),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if active {
				return s.Of(s.Background(pal.ActiveTab), s.TextColor(pal.Text))
			}
			return s.Of(
				s.Background(s.Transparent), s.TextColor(pal.TextMuted),
				s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
			)
		}),
	).Children(func() {
		ui.Icon(svg).Style(s.Width(13), s.Height(13), s.NoShrink(true))
		weight := s.FontWeight(400)
		if active {
			weight = s.FontWeight(500)
		}
		ui.Text(label).Style(theme.FontSize(12), weight, s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
	}).OnClick(onClick)
}
