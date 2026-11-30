package route

import (
	"net/url"
	"strings"
)

func Chat() string { return "/chat" }

func Tasks() string { return "/tasks" }

func Task(id string) string { return "/tasks/" + url.PathEscape(id) }

func TaskID(path string) (string, bool) {
	id, ok := strings.CutPrefix(path, Tasks()+"/")
	if !ok || id == "" {
		return "", false
	}
	return id, true
}

func Workflows() string { return "/workflows" }

func Workflow(ref string) string { return "/workflows/" + url.PathEscape(ref) }

func Agents() string { return "/agents" }

func Agent(name string) string { return "/agents?name=" + url.QueryEscape(name) }

func Projects() string { return "/projects" }

func Project(id string) string { return "/projects?id=" + url.QueryEscape(id) }

func Machines() string { return "/machines" }

func Machine(id string) string { return "/machines?id=" + url.QueryEscape(id) }

func Settings() string { return "/settings" }
