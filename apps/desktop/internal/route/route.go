package route

import (
	"net/url"
	"strings"
)

const (
	Home       = "/home"
	Chat       = "/chat"
	Sessions   = "/sessions"
	NewSession = "/sessions/new"
	Workflows  = "/workflows"
	Bots       = "/bots"
	NewBot     = "/bots?new=1"
	Projects   = "/projects"
	NewProject = "/projects?new=1"
	Machines   = "/machines"
	Settings   = "/settings"
)

const (
	SettingsAppearance = "appearance"
	SettingsServer     = "server"
	SettingsMachines   = "machines"
	SettingsBots       = "bots"
	SettingsProjects   = "projects"
	SettingsWorkflows  = "workflows"
	SettingsArchive    = "archive"
)

func SettingsSection(section string) string {
	if section == "" {
		return Settings
	}
	return Settings + "?section=" + url.QueryEscape(section)
}

func SettingsSectionOf(loc string) string {
	u, err := url.Parse(loc)
	if err != nil || u.Path != Settings {
		return ""
	}
	return u.Query().Get("section")
}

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

func Bot(id string) string { return "/bots?id=" + url.QueryEscape(id) }

// NewBotOn is the form for a new bot, with machine picked.
func NewBotOn(machine string) string { return NewBot + "&machine=" + url.QueryEscape(machine) }

func NewSessionIn(projectID string) string {
	if projectID == "" {
		return NewSession
	}
	return NewSession + "?project=" + url.QueryEscape(projectID)
}

func NewSessionProject(loc string) string {
	u, err := url.Parse(loc)
	if err != nil || u.Path != NewSession {
		return ""
	}
	return u.Query().Get("project")
}

func ProjectID(loc string) string {
	u, err := url.Parse(loc)
	if err != nil || u.Path != Projects {
		return ""
	}
	return u.Query().Get("id")
}

func Project(id string) string { return "/projects?id=" + url.QueryEscape(id) }

func Machine(id string) string { return "/machines?id=" + url.QueryEscape(id) }
