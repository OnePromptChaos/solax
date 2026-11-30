package tasks

import (
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

type grouping struct {
	id    string
	label func() string
	menu  func() string
}

var groupings = []grouping{
	{"project", locales.GroupProject, locales.GroupByProject},
	{"agent", locales.GroupAgent, locales.GroupByAgent},
	{"none", locales.GroupNone, locales.GroupByNone},
}

const defaultGrouping = "project"

func validGrouping(id string) bool {
	for _, g := range groupings {
		if g.id == id {
			return true
		}
	}
	return false
}

func groupingLabel(id string) string {
	for _, g := range groupings {
		if g.id == id {
			return g.label()
		}
	}
	return ""
}

func groupingIDs() []string {
	ids := make([]string, len(groupings))
	for i, g := range groupings {
		ids[i] = g.id
	}
	return ids
}

type taskGroup struct {
	key   string
	title string
	tip   string
	icon  *ui.SVG
	tasks []protocol.Task
}

func groupTasks(tasks []protocol.Task, agents []protocol.Agent, projects []protocol.Project, id string) []taskGroup {
	if id == "none" {
		if len(tasks) == 0 {
			return nil
		}
		return []taskGroup{{tasks: tasks}}
	}
	var out []taskGroup
	at := map[string]int{}
	for _, j := range tasks {
		g := groupOf(j, agents, projects, id)
		i, ok := at[g.key]
		if !ok {
			i = len(out)
			at[g.key] = i
			out = append(out, g)
		}
		out[i].tasks = append(out[i].tasks, j)
	}
	return out
}

func groupOf(j protocol.Task, agents []protocol.Agent, projects []protocol.Project, id string) taskGroup {
	if id == "agent" {
		g := taskGroup{key: "agent:" + j.Agent, title: j.Agent, icon: icon.Agent}
		if a, ok := agentOf(j, agents); ok {
			g.tip = string(a.Runtime) + " · " + a.Machine
			if a.Role == "super" {
				g.icon = icon.Sparkles
			}
		}
		return g
	}
	if j.ProjectID == "" {
		return taskGroup{key: "project:", title: locales.GroupNoProject(), tip: locales.GroupNoProjectTip(), icon: icon.Folder}
	}
	g := taskGroup{key: "project:" + j.ProjectID, title: j.Project, icon: icon.Folder}
	for _, p := range projects {
		if p.ID == j.ProjectID {
			g.tip = locales.DirOn(p.Path, p.Machine)
		}
	}
	return g
}

func agentOf(j protocol.Task, agents []protocol.Agent) (protocol.Agent, bool) {
	for _, a := range agents {
		if j.AgentID != "" && a.ID == j.AgentID {
			return a, true
		}
	}
	for _, a := range agents {
		if a.Name == j.Agent {
			return a, true
		}
	}
	return protocol.Agent{}, false
}

func sidebarTasks(groups []taskGroup) []protocol.Task {
	var out []protocol.Task
	for _, g := range groups {
		out = append(out, g.tasks...)
	}
	return out
}
