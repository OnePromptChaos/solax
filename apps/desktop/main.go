package main

import (
	"errors"
	"log"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/agents"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/chat"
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
	profiles, err := profile.Open(path, profile.Keychain{Service: keychainService})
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
	rem.OnTaskEnded = sh.TaskEnded
	rem.OnSynced = sh.TasksSynced
	rem.OnError = func(err error) {
		if !errors.Is(err, remote.ErrStale) {
			sh.ReportError(shell.ErrorText(err))
		}
	}
	confirm := &widget.Confirm{}

	chatPage := chat.New(rem)
	sh.Add("/chat", chatPage, nav(route.Chat(), "nav.chat", chatPage.Status))
	cn.onSwitch(chatPage.Reset)

	tasksPage := tasks.New(rem, inb, store, confirm, shell.ErrorText)
	sh.Add("/tasks/{id...}", tasksPage, nav(route.Tasks(), "nav.tasks", tasksPage.Status))
	sh.AddSection(shell.Section{Sidebar: tasksPage.Sidebar, Footer: tasksPage.Footer})
	cn.onSwitch(tasksPage.Reset)

	workflowsPage := workflows.New(rem, store, confirm, shell.ErrorText, sh.ReportError)
	sh.Add("/workflows/{ref...}", workflowsPage, nav(route.Workflows(), "nav.workflows", workflowsPage.Status))
	sh.OnRoute(workflowsPage.Entered)
	cn.onSwitch(workflowsPage.Reset)

	agentsPage := agents.New(rem, confirm)
	sh.Add("/agents", agentsPage, nav(route.Agents(), "nav.agents", nil))
	cn.onSwitch(agentsPage.Reset)

	projectsPage := projects.New(rem, confirm)
	sh.Add("/projects", projectsPage, nav(route.Projects(), "nav.projects", nil))
	cn.onSwitch(projectsPage.Reset)

	machinesPage := machines.New(rem)
	sh.Add("/machines", machinesPage, nav(route.Machines(), "nav.machines", nil))
	cn.onSwitch(machinesPage.Reset)

	cn.settings = settings.New(rem, profiles, shell.ErrorText, settings.Actions{
		ChangeProfile: cn.changeProfile,
		UseLocal:      cn.useLocal,
		CheckLocal:    func() { go cn.checkLocal() },
	})
	cn.settings.AddSection("look", locales.Look, sh.LookView)
	cn.settings.AddSection("sidebar", locales.SidebarSection, tasksPage.GroupingView)
	sh.Add("/settings", cn.settings, nil)
	cn.onSwitch(cn.settings.Reset)

	launch := launcher.New(rem, inb, launcher.Actions{Run: sh.Run, Handles: sh.Handles})
	sh.AddOverlay(launch.View)
	sh.Handle("palette.open", func(*ui.Router) { launch.Open() })
	cn.onSwitch(launch.Reset)

	sh.AddOverlay(func(c *ui.Context, _ *ui.Router) { confirm.View(c) })
	cn.onSwitch(confirm.Reset)
	return cn
}

func nav(path, action string, status func(*ui.Context)) *shell.NavItem {
	return &shell.NavItem{Path: path, Action: action, Icon: icon.Action(action), Status: status}
}
