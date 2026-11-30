package main

import "github.com/austiecodes/solax/apps/desktop/internal/kit/theme"

const (
	defaultSidebar = 268
	minSidebar     = 200
	maxSidebar     = 440
)

const (
	lookSection      = "look"
	tasksSection     = "tasks"
	workflowsSection = "workflows"
	closedSection    = "closedGroups"
	shellSection     = "shell"
)

type lookPrefs struct {
	Theme         string  `json:"theme,omitempty"`
	Appearance    string  `json:"appearance,omitempty"`
	SidebarWidth  float32 `json:"sidebarWidth,omitempty"`
	SidebarHidden bool    `json:"sidebarHidden,omitempty"`
}

type taskPrefs struct {
	TaskGroups string `json:"taskGroups,omitempty"`
}

type workflowPrefs struct {
	WorkflowView string `json:"workflowView,omitempty"`
}

type groupPrefs struct {
	ClosedGroups []string `json:"closedGroups,omitempty"`
}

type place struct {
	Page string `json:"page,omitempty"`
	Task string `json:"task,omitempty"`
}

func (d *desktop) loadPrefs() {
	var (
		l  lookPrefs
		tp taskPrefs
		wp workflowPrefs
	)
	d.store.Read(lookSection, &l)
	d.store.Read(tasksSection, &tp)
	d.store.Read(workflowsSection, &wp)
	if l.SidebarWidth == 0 {
		l.SidebarWidth = defaultSidebar
	}
	l.SidebarWidth = min(max(l.SidebarWidth, minSidebar), maxSidebar)
	if !theme.Valid(l.Theme) {
		l.Theme = theme.Default
	}
	if !validGrouping(tp.TaskGroups) {
		tp.TaskGroups = defaultGrouping
	}
	d.look, d.grouping, d.wf.view = l, tp.TaskGroups, wp.WorkflowView
}

func (d *desktop) savePrefs() {
	d.store.Write(lookSection, d.look)
	d.store.Write(tasksSection, taskPrefs{TaskGroups: d.grouping})
	d.store.Write(workflowsSection, workflowPrefs{WorkflowView: d.wf.view})
	d.store.WriteProfile(closedSection, groupPrefs{ClosedGroups: d.closedGroups})
	d.store.WriteProfile(shellSection, place{Page: d.page, Task: d.taskSel})
}
