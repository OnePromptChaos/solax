package main

const workflowsSection = "workflows"

type workflowPrefs struct {
	WorkflowView string `json:"workflowView,omitempty"`
}

func (d *desktop) loadPrefs() {
	var wp workflowPrefs
	d.store.Read(workflowsSection, &wp)
	d.wf.view = wp.WorkflowView
}

func (d *desktop) savePrefs() {
	d.store.Write(workflowsSection, workflowPrefs{WorkflowView: d.wf.view})
}
