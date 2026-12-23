package route

import (
	"net/url"
	"strconv"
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
	Files      = "/files"
	Changes    = "/changes"
	File       = "/file"
	Diff       = "/diff"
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

func FilesAt(machine, root string) string {
	q := url.Values{}
	if machine != "" {
		q.Set("machine", machine)
	}
	if root != "" {
		q.Set("root", root)
	}
	if len(q) == 0 {
		return Files
	}
	return Files + "?" + q.Encode()
}

func ParseFiles(loc string) (machine, root string, ok bool) {
	u, err := url.Parse(loc)
	if err != nil || u.Path != Files {
		return "", "", false
	}
	return u.Query().Get("machine"), u.Query().Get("root"), true
}

func ChangesAt(machine, root string) string {
	q := url.Values{}
	if machine != "" {
		q.Set("machine", machine)
	}
	if root != "" {
		q.Set("root", root)
	}
	if len(q) == 0 {
		return Changes
	}
	return Changes + "?" + q.Encode()
}

func ParseChanges(loc string) (machine, root string, ok bool) {
	u, err := url.Parse(loc)
	if err != nil || u.Path != Changes {
		return "", "", false
	}
	return u.Query().Get("machine"), u.Query().Get("root"), true
}

func FileTab(machine, path string) string {
	return FileTabAt(machine, path, 0, 0)
}

// FileTabAt builds a file tab route with optional 1-based line and column query values.
func FileTabAt(machine, path string, line, col int) string {
	q := url.Values{}
	if machine != "" {
		q.Set("machine", machine)
	}
	if path != "" {
		q.Set("path", path)
	}
	if line > 0 {
		q.Set("line", strconv.Itoa(line))
	}
	if col > 0 {
		q.Set("col", strconv.Itoa(col))
	}
	if len(q) == 0 {
		return File
	}
	return File + "?" + q.Encode()
}

func ParseFileTab(loc string) (machine, path string, ok bool) {
	u, err := url.Parse(loc)
	if err != nil || u.Path != File {
		return "", "", false
	}
	return u.Query().Get("machine"), u.Query().Get("path"), true
}

// ParseFileTabAt parses a file tab route with optional 1-based line and column query values.
func ParseFileTabAt(loc string) (machine, path string, line, col int, ok bool) {
	u, err := url.Parse(loc)
	if err != nil || u.Path != File {
		return "", "", 0, 0, false
	}
	q := u.Query()
	return q.Get("machine"), q.Get("path"), parsePositiveInt(q.Get("line")), parsePositiveInt(q.Get("col")), true
}

func parsePositiveInt(raw string) int {
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func DiffTab(machine, root, file string, staged bool) string {
	q := url.Values{}
	if machine != "" {
		q.Set("machine", machine)
	}
	if root != "" {
		q.Set("root", root)
	}
	if file != "" {
		q.Set("file", file)
	}
	if staged {
		q.Set("staged", "1")
	}
	if len(q) == 0 {
		return Diff
	}
	return Diff + "?" + q.Encode()
}

func ParseDiffTab(loc string) (machine, root, file string, staged, ok bool) {
	u, err := url.Parse(loc)
	if err != nil || u.Path != Diff {
		return "", "", "", false, false
	}
	q := u.Query()
	return q.Get("machine"), q.Get("root"), q.Get("file"), q.Get("staged") == "1", true
}
