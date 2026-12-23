package main

import (
	"errors"
	"log"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/activity"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/bots"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/chat"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/files"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/home"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/launcher"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/machines"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/projects"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/settings"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/tasks"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/workflows"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/internal/shell"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

const keychainService = "dev.austiecodes.solax"

func main() {
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	path, err := profile.DefaultPath()
	if err != nil {
		log.Fatal(err)
	}
	profiles, err := profile.Open(path, profile.Keychain{Binary: "/usr/bin/security", Service: keychainService})
	if err != nil {
		log.Fatal(err)
	}
	cn := build(profiles, local.New(filepath.Join(filepath.Dir(path), "app.json"), mygo.RunOnMain), profile.ReadLocal)
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { cn.quit() })
	cn.sh.Start(func() { go cn.connect() })
	defer cn.rem.Disconnect()
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func build(profiles *profile.Store, store *local.Store, readLocal func() (profile.Local, error)) *connector {
	cn := newConnector(profiles, store, readLocal)
	sh, rem, inb := cn.sh, cn.rem, cn.inb
	rem.Version = mygo.App.Version()
	rem.OnTaskEnded = sh.TaskEnded
	rem.OnRunStopped = sh.RunStopped
	rem.OnRunPending = func(w protocol.Workflow) { sh.Open(route.Workflow(w.ID)) }
	rem.OnChanged = sh.DataChanged
	rem.OnSynced = sh.TasksSynced
	rem.OnError = func(err error) {
		if !errors.Is(err, remote.ErrStale) {
			sh.ReportError(shell.ErrorText(err))
		}
	}
	confirm := &widget.Confirm{}
	recent := newSuperchatTracker(rem)
	cn.onSwitch(recent.reset)
	sh.OnRoute(recent.recordLocation)

	openSession := func(taskID string) {
		recent.recordTask(taskID)
		sh.OpenSession(taskID)
	}

	projectsPage := projects.New(rem, confirm, sh.Open, store)
	projectsPage.SetOpenSession(openSession)
	projectsPage.SetOpenTab(sh.OpenInTab)
	activeProjectFor := func(loc string) string {
		return projectIDForLocation(loc, rem.Projects(), rem.Task)
	}
	activeProject := func() (protocol.Project, bool) {
		id := activeProjectFor(sh.LocationTracked())
		if id == "" {
			return protocol.Project{}, false
		}
		for _, pr := range rem.Projects() {
			if pr.ID == id {
				return pr, true
			}
		}
		return protocol.Project{}, false
	}
	newSession := func() {
		projectsPage.NewSession(activeProjectFor(sh.Location()))
	}
	addProject := func() {
		sh.Open(route.NewProject)
	}

	homePage := home.New(rem, home.Actions{
		NewSession: newSession,
		AddProject: addProject,
		Open:       sh.Open,
		Run:        sh.Run,
	})
	sh.Add(shell.Main, route.Home, homePage.View)

	chatPage := chat.New(rem, sh.Open)
	side := activity.New(rem, inb, store, sh.Open)
	sh.Add(shell.Main, "/chat", chatPage.View)
	sh.Add(shell.Main, "/chat/{id}", chatPage.View)
	cn.onSwitch(chatPage.Reset)
	cn.onSwitch(side.Reset)

	tasksPage := tasks.New(rem, confirm, shell.ErrorText, sh.Open)
	tasksPage.SetOpenTab(sh.OpenInTab)
	tasksPage.SetOnOpenTask(recent.recordTask)
	sh.Add(shell.Main, route.NewSession, projectsPage.NewSessionView)
	sh.Add(shell.Main, route.Sessions, func(r *ui.Route) {
		tasks.History(r, rem, openSession, newSession)
	})
	sh.Add(shell.Detail, "/tasks/{id}", tasksPage.View)
	cn.onSwitch(tasksPage.Reset)

	workflowsPage := workflows.New(rem, store, confirm, shell.ErrorText, sh.ReportError, sh.Open)
	sh.Add(shell.Main, "/workflows", workflowsPage.List)
	sh.Add(shell.Detail, "/workflows/{ref}", workflowsPage.View)
	sh.OnRoute(workflowsPage.Entered)
	cn.onSwitch(workflowsPage.Reset)

	botsPage := bots.New(rem, confirm, sh.Open)
	sh.Add(shell.Main, route.Bots, botsPage.View)
	cn.onSwitch(botsPage.Reset)

	sh.Add(shell.Main, route.Projects, projectsPage.View)
	cn.onSwitch(projectsPage.Reset)

	machinesPage := machines.New(rem, confirm, sh.Open)
	sh.Add(shell.Main, route.Machines, machinesPage.View)
	cn.onSwitch(machinesPage.Reset)

	filesPage := files.New(rem, sh.Open, sh.OpenInTab, activeProject)
	filesPage.SetOpenPanel(sh.OpenPanel)
	filesPage.SetCodeQuoteHost(makeCodeQuoteHost(rem, recent, tasksPage, projectsPage, sh, openSession))
	sh.Add(shell.Detail, route.Files, filesPage.ExplorerView)
	sh.Add(shell.Detail, route.Changes, filesPage.ChangesView)
	sh.Add(shell.Main, route.File, filesPage.FileView)
	sh.Add(shell.Detail, route.File, filesPage.FileView)
	sh.Add(shell.Main, route.Diff, filesPage.DiffView)
	sh.SetChangeCount(filesPage.ChangeCount)
	sh.Handle("files.toggle", func() { sh.TogglePanelRoute(route.Files) })
	sh.Handle("changes.toggle", func() { sh.TogglePanelRoute(route.Changes) })
	cn.onSwitch(filesPage.Reset)

	// Single clean Explorer sidebar: quiet Needs-you strip (hidden when empty)
	// above machine-grouped Projects and their Sessions.
	sh.AddSidebarView(shell.SidebarView{
		ID:       "projects",
		Group:    shell.RailWork,
		Action:   "nav.projects",
		Path:     route.Projects,
		Icon:     icon.NavProjects,
		Subtitle: projectsPage.SidebarSubtitle,
		Actions:  projectsPage.SidebarActions,
		View: func(shown func(loc string) bool) {
			side.NeedsYouStrip(shown)
			projectsPage.Sidebar(shown)
		},
	})
	sh.SetDefaultView("projects")
	sh.Handle("session.new", newSession)
	sh.OnNewTab(newSession)

	cn.settings = settings.New(rem, profiles, shell.ErrorText, settings.Actions{
		ChangeProfile: cn.changeProfile,
		UseLocal:      cn.useLocal,
		CheckLocal:    func() { go cn.checkLocal() },
	})
	cn.settings.AddSection("look", locales.Look, sh.LookView)
	cn.settings.AddPanel(settings.Panel{
		ID:       route.SettingsMachines,
		Group:    settings.GroupWorkspace,
		Icon:     icon.Machine,
		Title:    locales.NavMachines,
		Keywords: func() string { return "machines daemon pairing approve runtime cli " + locales.NavMachines() },
		Badge:    rem.PendingMachines,
		View:     machinesPage.EmbeddedView,
	})
	cn.settings.AddPanel(settings.Panel{
		ID:       route.SettingsBots,
		Group:    settings.GroupWorkspace,
		Icon:     icon.Bot,
		Title:    locales.NavBots,
		Keywords: func() string { return "bots persona instructions model effort concurrency " + locales.NavBots() },
		View:     botsPage.EmbeddedView,
	})
	cn.settings.AddPanel(settings.Panel{
		ID:       route.SettingsProjects,
		Group:    settings.GroupWorkspace,
		Icon:     icon.Folder,
		Title:    locales.NavProjects,
		Keywords: func() string { return "projects folder workspace path " + locales.NavProjects() },
		View:     projectsPage.EmbeddedView,
	})
	cn.settings.AddPanel(settings.Panel{
		ID:       route.SettingsWorkflows,
		Group:    settings.GroupWorkspace,
		Icon:     icon.Workflow,
		Title:    locales.NavWorkflows,
		Keywords: func() string { return "workflows scripts runs saved " + locales.NavWorkflows() },
		OnSelect: rem.ReloadWorkflows,
		View:     workflowsPage.EmbeddedView,
	})
	cn.settings.AddPanel(settings.Panel{
		ID:       route.SettingsArchive,
		Group:    settings.GroupHistory,
		Icon:     icon.Chat,
		Title:    locales.ArchivedChats,
		Keywords: func() string { return "archived chats history read only " + locales.ArchivedChats() },
		View:     chatPage.ArchivedListView,
	})
	sh.AddOverlay(cn.settings.ModalView)
	sh.SetSettingsHandler(cn.settings.Open, cn.settings.Toggle, cn.settings.Close, cn.settings.IsOpen)
	cn.onSwitch(cn.settings.Reset)

	launch := launcher.New(rem, inb, launcher.Actions{Run: sh.Run, Handles: sh.Handles, Open: sh.Open})
	sh.AddOverlay(launch.View)
	sh.Handle("palette.open", launch.Open)
	cn.onSwitch(launch.Reset)

	sh.AddOverlay(confirm.View)
	cn.onSwitch(confirm.Reset)
	return cn
}

func makeCodeQuoteHost(
	rem *remote.State,
	recent *superchatTracker,
	tasksPage *tasks.Page,
	projectsPage *projects.Page,
	sh *shell.Shell,
	openSession func(taskID string),
) files.CodeQuoteHost {
	return files.CodeQuoteHost{
		ProjectForFile: func(machineID, filePath string) (protocol.Project, bool) {
			id := projectForMachinePath(rem.Projects(), machineID, filePath)
			if id == "" {
				return protocol.Project{}, false
			}
			for _, pr := range rem.Projects() {
				if pr.ID == id {
					return pr, true
				}
			}
			return protocol.Project{}, false
		},
		RecentSuperchat: recent.recent,
		AttachToTask: func(taskID string, quote widget.CodeQuote, openChat bool) {
			tasksPage.AttachQuote(taskID, quote)
			if openChat {
				openSession(taskID)
			}
		},
		AttachToNewSession: func(projectID string, quote widget.CodeQuote, openChat bool) {
			projectsPage.AttachQuote(projectID, quote)
			if openChat {
				sh.Open(route.NewSessionIn(projectID))
			}
		},
	}
}

type superchatTracker struct {
	rem    *remote.State
	byProj map[string]string
	global string
}

func newSuperchatTracker(rem *remote.State) *superchatTracker {
	return &superchatTracker{rem: rem, byProj: map[string]string{}}
}

func (t *superchatTracker) reset() {
	clear(t.byProj)
	t.global = ""
}

func (t *superchatTracker) recordLocation(loc string) {
	u, err := url.Parse(loc)
	if err != nil {
		return
	}
	if id, ok := route.TaskID(u.Path); ok {
		t.recordTask(id)
	}
}

func (t *superchatTracker) recordTask(id string) {
	if id == "" {
		return
	}
	cur, ok := t.rem.Task(id)
	if !ok {
		return
	}
	seen := map[string]bool{cur.ID: true}
	for cur.ParentSessionID != "" {
		parent, ok := t.rem.ParentTask(cur)
		if !ok || seen[parent.ID] {
			return
		}
		seen[parent.ID] = true
		cur = parent
	}
	if !t.promptableRoot(cur) {
		return
	}
	if cur.ProjectID != "" {
		t.byProj[cur.ProjectID] = cur.ID
	}
	t.global = cur.ID
}

func (t *superchatTracker) promptableRoot(j protocol.Task) bool {
	return j.ID != "" && j.ParentSessionID == "" && t.rem.TaskAccess(j).CanPrompt && j.State != protocol.TaskCancelled
}

func (t *superchatTracker) recent(projectID string) string {
	id := t.global
	if projectID != "" {
		id = t.byProj[projectID]
	}
	if id == "" {
		return ""
	}
	if j, ok := t.rem.Task(id); ok && t.promptableRoot(j) {
		return id
	}
	return ""
}

func projectIDForLocation(loc string, projects []protocol.Project, taskByID func(string) (protocol.Task, bool)) string {
	if id := route.ProjectID(loc); id != "" {
		return id
	}
	if id := route.NewSessionProject(loc); id != "" {
		return id
	}
	if taskID, ok := route.TaskID(loc); ok && taskByID != nil {
		if task, ok := taskByID(taskID); ok && task.ProjectID != "" {
			return task.ProjectID
		}
	}
	if machine, fp, ok := route.ParseFileTab(loc); ok && machine != "" && fp != "" {
		return projectForMachinePath(projects, machine, fp)
	}
	if machine, root, _, _, ok := route.ParseDiffTab(loc); ok && machine != "" && root != "" {
		return projectForMachinePath(projects, machine, root)
	}
	if machine, root, ok := route.ParseFiles(loc); ok && machine != "" && root != "" {
		return projectForMachinePath(projects, machine, root)
	}
	if machine, root, ok := route.ParseChanges(loc); ok && machine != "" && root != "" {
		return projectForMachinePath(projects, machine, root)
	}
	return ""
}

func projectForMachinePath(projects []protocol.Project, machineID, targetPath string) string {
	target := normalizeProjectPath(targetPath)
	if target == "" {
		return ""
	}
	targetRel, targetHasHome := stripHomePrefix(target)
	bestID := ""
	bestScore := -1
	for _, pr := range projects {
		if pr.MachineID != machineID {
			continue
		}
		root := normalizeProjectPath(pr.Path)
		if root == "" {
			continue
		}
		if pathWithinRoot(target, root) {
			score := len(root) + 1000
			if score > bestScore {
				bestID = pr.ID
				bestScore = score
			}
			continue
		}
		if targetHasHome {
			if rootRel, ok := stripHomePrefix(root); ok && pathWithinRelative(targetRel, rootRel) {
				score := len(rootRel)
				if score > bestScore {
					bestID = pr.ID
					bestScore = score
				}
			}
		}
	}
	return bestID
}

func pathWithinRoot(target, root string) bool {
	return target == root ||
		(root == "/" && strings.HasPrefix(target, "/")) ||
		strings.HasPrefix(target, root+"/")
}

func pathWithinRelative(targetRel, rootRel string) bool {
	if rootRel == "" {
		return true
	}
	return targetRel == rootRel || strings.HasPrefix(targetRel, rootRel+"/")
}

func stripHomePrefix(p string) (string, bool) {
	if p == "~" {
		return "", true
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return rest, true
	}
	for _, base := range []string{"/Users/", "/home/"} {
		if rest, ok := strings.CutPrefix(p, base); ok {
			if rest == "" {
				return "", false
			}
			if slash := strings.IndexByte(rest, '/'); slash >= 0 {
				return rest[slash+1:], true
			}
			return "", true
		}
	}
	if p == "/root" {
		return "", true
	}
	if rest, ok := strings.CutPrefix(p, "/root/"); ok {
		return rest, true
	}
	return "", false
}

func normalizeProjectPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~/" {
		return "~"
	}
	if p != "/" {
		p = strings.TrimRight(p, "/")
	}
	return p
}
