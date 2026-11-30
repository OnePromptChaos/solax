package main

const (
	tasksSection     = "tasks"
	workflowsSection = "workflows"
	closedSection    = "closedGroups"
)

type taskPrefs struct {
	TaskGroups string `json:"taskGroups,omitempty"`
}

type workflowPrefs struct {
	WorkflowView string `json:"workflowView,omitempty"`
}

type groupPrefs struct {
	ClosedGroups []string `json:"closedGroups,omitempty"`
}

func (d *desktop) loadPrefs() {
	var (
		tp taskPrefs
		wp workflowPrefs
	)
	d.store.Read(tasksSection, &tp)
	d.store.Read(workflowsSection, &wp)
	if !validGrouping(tp.TaskGroups) {
		tp.TaskGroups = defaultGrouping
	}
	d.grouping, d.wf.view = tp.TaskGroups, wp.WorkflowView
}

func (d *desktop) savePrefs() {
	d.store.Write(tasksSection, taskPrefs{TaskGroups: d.grouping})
	d.store.Write(workflowsSection, workflowPrefs{WorkflowView: d.wf.view})
	d.store.WriteProfile(closedSection, groupPrefs{ClosedGroups: d.closedGroups})
}
