package route

import (
	"net/url"
	"strings"
)

const (
	Chat       = "/chat"
	Workflows  = "/workflows"
	Agents     = "/agents"
	NewAgent   = "/agents?new=1"
	Projects   = "/projects"
	NewProject = "/projects?new=1"
	Machines   = "/machines"
	Settings   = "/settings"
)

const chatPrefix = "/chat/"

func ChatPath(id string) string {
	if id == "" {
		return Chat
	}
	return chatPrefix + url.PathEscape(id)
}

const taskPrefix = "/tasks/"

func Task(id string) string { return taskPrefix + url.PathEscape(id) }

func TaskInfo(id string) string { return Task(id) + "?tab=info" }

func IsTaskInfo(loc string) bool {
	u, err := url.Parse(loc)
	if err != nil {
		return false
	}
	_, ok := TaskID(u.Path)
	return ok && u.Query().Get("tab") == "info"
}

func TaskID(path string) (string, bool) { return lastPart(path, taskPrefix) }

const workflowPrefix = "/workflows/"

func Workflow(ref string) string { return workflowPrefix + url.PathEscape(ref) }

func WorkflowRef(path string) (string, bool) { return lastPart(path, workflowPrefix) }

func lastPart(path, prefix string) (string, bool) {
	part, ok := strings.CutPrefix(path, prefix)
	if !ok || part == "" || strings.Contains(part, "/") {
		return "", false
	}
	v, err := url.PathUnescape(part)
	if err != nil {
		return "", false
	}
	return v, true
}

func Agent(name string) string { return "/agents?name=" + url.QueryEscape(name) }

// NewAgentOn is the form for a new agent, with machine picked.
func NewAgentOn(machine string) string { return NewAgent + "&machine=" + url.QueryEscape(machine) }

func Project(id string) string { return "/projects?id=" + url.QueryEscape(id) }

func Machine(id string) string { return "/machines?id=" + url.QueryEscape(id) }
