package main

import (
	"cmp"
	"errors"
	"log"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/data/work"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/activity"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/bots"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/files"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/home"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/launcher"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/machines"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/projects"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/settings"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/tasks"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/workflows"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/remotepath"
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

func revealLocalFile(path string) {
	if runtime.GOOS == "darwin" {
		go func() { _ = exec.Command("/usr/bin/open", "-R", path).Run() }()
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
	rem.OnError = func(err error) {
		if !errors.Is(err, remote.ErrStale) {
			sh.ReportError(errorText(err))
		}
	}
	registerTabMeta(sh, rem)
	confirm := &widget.Confirm{}
	recent := work.NewRecentSessions(rem, store)
	cn.onSwitch(recent.Reload)
	sh.OnRoute(func(loc string) {
		if id := taskIDFromLocation(loc); id != "" {
			recent.RecordTask(id)
		}
	})
	rem.OnSynced = func(first bool) {
		sh.TasksSynced(first)
		recent.Hydrate(taskIDsFromLocations(sh.Tabs(), sh.Location()))
	}

	openSession := func(taskID string) {
		recent.RecordTask(taskID)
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
			id = activeProjectFor(sh.EditorLocationTracked())
		}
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
		id := activeProjectFor(sh.Location())
		if id == "" {
			id = activeProjectFor(sh.EditorLocation())
		}
		projectsPage.NewSession(id)
	}
	addProject := func() {
		projectsPage.OpenAddDialog("")
	}

	homePage := home.New(rem, home.Actions{
		NewSession: newSession,
		AddProject: addProject,
		Open:       sh.Open,
		Run:        sh.Run,
	})
	sh.Add(shell.Main, route.Home, homePage.View)

	side := activity.New(rem, inb, sh.Open)
	cn.onSwitch(side.Reset)

	tasksPage := tasks.New(rem, errorText, sh.Open)
	tasksPage.SetOpenTab(sh.OpenInTab)
	tasksPage.SetOnOpenTask(recent.RecordTask)
	if runtime.GOOS == "darwin" {
		tasksPage.SetRevealFile(revealLocalFile)
	}
	sh.Add(shell.Main, route.NewSession, projectsPage.NewSessionView)
	sh.Add(shell.Main, route.Sessions, func(r *ui.Route) {
		tasks.History(r, rem, openSession, newSession)
	})
	sh.Add(shell.Detail, "/tasks/{id}", tasksPage.View)
	cn.onSwitch(tasksPage.Reset)

	workflowsPage := workflows.New(rem, store, confirm, errorText, sh.ReportError, sh.Open)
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
	machinesPage.SetAddProject(projectsPage.OpenAddDialog)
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

	sh.SetSidebar(shell.SidebarView{
		Action:   "nav.projects",
		Path:     route.Projects,
		Subtitle: projectsPage.SidebarSubtitle,
		Actions:  projectsPage.SidebarActions,
		View: func(shown func(loc string) bool) {
			side.NeedsYouStrip(shown)
			projectsPage.Sidebar(shown)
		},
	})
	sh.Handle("session.new", newSession)
	sh.OnNewTab(newSession)

	cn.settings = settings.New(rem, profiles, errorText, settings.Actions{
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
	sh.AddOverlay(cn.settings.ModalView)
	sh.SetSettingsHandler(cn.settings.Open, cn.settings.Toggle, cn.settings.Close, cn.settings.IsOpen)
	cn.onSwitch(cn.settings.Reset)

	sh.AddOverlay(projectsPage.OverlayView)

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
	recent *work.RecentSessions,
	tasksPage *tasks.Page,
	projectsPage *projects.Page,
	sh *shell.Shell,
	openSession func(taskID string),
) files.CodeQuoteHost {
	return files.CodeQuoteHost{
		ProjectForFile: func(machineID, filePath string) (protocol.Project, bool) {
			matches := remotepath.MatchProjects(rem.Projects(), machineID, filePath)
			if len(matches) == 0 {
				return protocol.Project{}, false
			}
			return matches[0], true
		},
		ProjectsForFile: func(machineID, filePath string) []protocol.Project {
			return remotepath.MatchProjects(rem.Projects(), machineID, filePath)
		},
		ActiveChat: func() (files.ActiveChatTarget, bool) {
			loc := sh.LocationTracked()
			u, err := url.Parse(loc)
			if err != nil {
				return files.ActiveChatTarget{}, false
			}
			if id, ok := route.TaskID(u.Path); ok {
				if j, ok := rem.Task(id); ok && rem.TaskAccess(j).CanPrompt && j.State != protocol.TaskCancelled {
					return files.ActiveChatTarget{
						TaskID:  j.ID,
						Title:   cmp.Or(j.Title, j.Code(), locales.SessionUntitled()),
						Runtime: rem.TaskRuntime(j),
					}, true
				}
				return files.ActiveChatTarget{}, false
			}
			if u.Path == route.NewSession {
				return files.ActiveChatTarget{
					IsNewSession: true,
					NewProjectID: route.NewSessionProject(loc),
					Title:        locales.ProjectNewSession(),
				}, true
			}
			return files.ActiveChatTarget{}, false
		},
		RecentSuperchat: recent.Recent,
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

func taskIDFromLocation(loc string) string {
	u, err := url.Parse(loc)
	if err != nil {
		return ""
	}
	id, ok := route.TaskID(u.Path)
	if !ok {
		return ""
	}
	return id
}

func taskIDsFromLocations(tabs []string, activeLoc string) []string {
	ids := make([]string, 0, len(tabs)+1)
	for _, tab := range tabs {
		if tab != "" && tab != activeLoc {
			if id := taskIDFromLocation(tab); id != "" {
				ids = append(ids, id)
			}
		}
	}
	if activeLoc != "" {
		if id := taskIDFromLocation(activeLoc); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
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
	matchFirst := func(machine, target string) string {
		if matches := remotepath.MatchProjects(projects, machine, target); len(matches) > 0 {
			return matches[0].ID
		}
		return ""
	}
	if machine, fp, ok := route.ParseFileTab(loc); ok && machine != "" && fp != "" {
		return matchFirst(machine, fp)
	}
	if machine, root, _, _, ok := route.ParseDiffTab(loc); ok && machine != "" && root != "" {
		return matchFirst(machine, root)
	}
	if machine, root, ok := route.ParseFiles(loc); ok && machine != "" && root != "" {
		return matchFirst(machine, root)
	}
	if machine, root, ok := route.ParseChanges(loc); ok && machine != "" && root != "" {
		return matchFirst(machine, root)
	}
	return ""
}
