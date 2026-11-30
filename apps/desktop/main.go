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
	"github.com/austiecodes/solax/apps/desktop/internal/feature/machines"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/projects"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/settings"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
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

var navIcons = map[string]*ui.SVG{
	"nav.chat":      icon.Sparkles,
	"nav.tasks":     icon.Tasks,
	"nav.workflows": icon.Workflow,
	"nav.agents":    icon.Agent,
	"nav.projects":  icon.Folder,
	"nav.machines":  icon.Machine,
}

func nav(path, action string, status func(*ui.Context)) *shell.NavItem {
	return &shell.NavItem{Path: path, Action: action, Icon: navIcons[action], Status: status}
}

func register(d *desktop) {
	sh := d.sh
	sh.Add("/chat", pageFunc(d.chatPage), nav(route.Chat(), "nav.chat", d.chatStatus))
	sh.Add("/tasks/{id...}", pageFunc(d.tasksPage), nav(route.Tasks(), "nav.tasks", d.tasksStatus))
	sh.Add("/workflows/{ref...}", pageFunc(d.workflowsPage), nav(route.Workflows(), "nav.workflows", d.workflowsStatus))

	agentsPage := agents.New(d.rem, &d.confirm)
	sh.Add("/agents", agentsPage, nav(route.Agents(), "nav.agents", nil))

	projectsPage := projects.New(d.rem, &d.confirm)
	sh.Add("/projects", projectsPage, nav(route.Projects(), "nav.projects", nil))

	machinesPage := machines.New(d.rem)
	sh.Add("/machines", machinesPage, nav(route.Machines(), "nav.machines", nil))

	d.settings = settings.New(d.rem, d.profiles, shell.ErrorText, d.changeProfile, d.useLocal, func() { go d.checkLocal() })
	d.settings.AddSection("look", locales.Look, sh.LookView)
	d.settings.AddSection("sidebar", locales.SidebarSection, d.groupingView)
	sh.Add("/settings", d.settings, nil)

	d.resets = []func(){agentsPage.Reset, projectsPage.Reset, machinesPage.Reset, d.settings.Reset}

	sh.AddSection(sectionFuncs{sidebar: d.taskTree, footer: d.taskChips})
	sh.AddOverlay(overlayFunc(d.paletteView))
	sh.AddOverlay(overlayFunc(func(c *ui.Context, _ *ui.Router) { d.confirm.View(c) }))
	sh.Handle("palette.open", func(*ui.Router) { d.openPalette() })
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

type sectionFuncs struct {
	sidebar, footer func(c *ui.Context, r *ui.Router)
}

func (s sectionFuncs) Sidebar(c *ui.Context, r *ui.Router) { s.sidebar(c, r) }

func (s sectionFuncs) Footer(c *ui.Context, r *ui.Router) { s.footer(c, r) }

func (d *desktop) quit() {
	d.markSeen()
	d.savePrefs()
	if err := d.store.Flush(); err != nil {
		log.Printf("solax: save app.json: %v", err)
	}
}
