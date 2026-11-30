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
	d := newDesktop(profiles, local.New(filepath.Join(filepath.Dir(path), "app.json"), mygo.RunOnMain))
	d.readLocal = profile.ReadLocal
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { d.quit() })
	d.sh.Start(func() { go d.connect() })
	defer d.rem.Disconnect()
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func nav(path, action string, status func(*ui.Context)) *shell.NavItem {
	return &shell.NavItem{Path: path, Action: action, Icon: icon.Action(action), Status: status}
}

func register(d *desktop) {
	sh := d.sh
	confirm := &widget.Confirm{}

	chatPage := chat.New(d.rem)
	sh.Add("/chat", chatPage, nav(route.Chat(), "nav.chat", chatPage.Status))

	tasksPage := tasks.New(d.rem, d.inb, d.store, confirm, shell.ErrorText)
	sh.Add("/tasks/{id...}", tasksPage, nav(route.Tasks(), "nav.tasks", tasksPage.Status))
	sh.AddSection(tasksPage)

	d.wf.confirm = confirm
	sh.Add("/workflows/{ref...}", pageFunc(d.workflowsPage), nav(route.Workflows(), "nav.workflows", d.workflowsStatus))

	agentsPage := agents.New(d.rem, confirm)
	sh.Add("/agents", agentsPage, nav(route.Agents(), "nav.agents", nil))

	projectsPage := projects.New(d.rem, confirm)
	sh.Add("/projects", projectsPage, nav(route.Projects(), "nav.projects", nil))

	machinesPage := machines.New(d.rem)
	sh.Add("/machines", machinesPage, nav(route.Machines(), "nav.machines", nil))

	d.settings = settings.New(d.rem, d.profiles, shell.ErrorText, d.changeProfile, d.useLocal, func() { go d.checkLocal() })
	d.settings.AddSection("look", locales.Look, sh.LookView)
	d.settings.AddSection("sidebar", locales.SidebarSection, tasksPage.GroupingView)
	sh.Add("/settings", d.settings, nil)

	launch := launcher.New(d.rem, d.inb, launcher.Actions{Run: sh.Run, Handles: sh.Handles})
	sh.AddOverlay(launch)
	sh.Handle("palette.open", func(*ui.Router) { launch.Open() })
	sh.AddOverlay(overlayFunc(func(c *ui.Context, _ *ui.Router) { confirm.View(c) }))

	d.resets = []func(){
		confirm.Reset, launch.Reset, chatPage.Reset, tasksPage.Reset,
		agentsPage.Reset, projectsPage.Reset, machinesPage.Reset, d.settings.Reset,
	}

	sh.OnRoute(func(loc string) {
		if loc == route.Workflows() {
			d.rem.ReloadWorkflows()
		}
	})
	d.rem.OnTaskEnded = sh.TaskEnded
	d.rem.OnSynced = sh.TasksSynced
	d.rem.OnError = func(err error) {
		if !errors.Is(err, remote.ErrStale) {
			sh.ReportError(shell.ErrorText(err))
		}
	}
}

type pageFunc func(c *ui.Context, r *ui.Route)

func (f pageFunc) View(c *ui.Context, r *ui.Route) { f(c, r) }

type overlayFunc func(c *ui.Context, r *ui.Router)

func (f overlayFunc) View(c *ui.Context, r *ui.Router) { f(c, r) }

func (d *desktop) quit() {
	d.markSeen()
	if err := d.store.Flush(); err != nil {
		log.Printf("solax: save app.json: %v", err)
	}
}
