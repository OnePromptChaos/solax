package main

import (
	"errors"
	"log"
	"path/filepath"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/activity"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/agents"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/chat"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/launcher"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/machines"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/projects"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/settings"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/tasks"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/workflows"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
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

	chatPage := chat.New(rem, sh.Open)
	side := activity.New(rem, inb, store, sh.Open)
	sh.Add(shell.Main, "/chat", chatPage.View)
	sh.Add(shell.Main, "/chat/{id}", chatPage.View)
	sh.AddSidebarView(shell.SidebarView{
		ID:     "chats",
		Group:  shell.RailWork,
		Action: "nav.chat",
		Path:   route.Chat,
		Icon:   icon.Action("nav.chat"),
		Badge: func() shell.Badge {
			if n := side.NeedsCount(); n > 0 {
				return shell.Badge{Count: n, Mark: widget.MarkWarn}
			}
			return shell.Badge{Dot: chatPage.SidebarBusy(), Mark: widget.MarkAccent}
		},
		Subtitle: func() string {
			sc, ac := len(rem.Chats()), side.ActiveCount()
			if sc == 0 && ac == 0 {
				return ""
			}
			return locales.SideChatsUnifiedSub(sc, ac)
		},
		Actions: chatPage.SidebarActions,
		View: func(shown func(loc string) bool) {
			chatPage.SidebarSection(shown)
			ui.Box().Style(s.Height(1), s.Margin(8, 4, 4, 4), s.Background(theme.Divider), s.NoShrink(true))
			side.ViewMain(shown)
		},
		Dock: side.Dock,
	})
	cn.onSwitch(chatPage.Reset)
	cn.onSwitch(side.Reset)

	tasksPage := tasks.New(rem, confirm, shell.ErrorText, sh.Open)
	sh.Add(shell.Detail, "/tasks/{id}", tasksPage.View)
	cn.onSwitch(tasksPage.Reset)

	workflowsPage := workflows.New(rem, store, confirm, shell.ErrorText, sh.ReportError, sh.Open)
	sh.Add(shell.Main, "/workflows", workflowsPage.List)
	sh.Add(shell.Detail, "/workflows/{ref}", workflowsPage.View)
	sh.AddSidebarView(shell.SidebarView{
		ID:       "workflows",
		Group:    shell.RailWork,
		Action:   "nav.workflows",
		Path:     route.Workflows,
		Icon:     icon.Action("nav.workflows"),
		Badge:    func() shell.Badge { return shell.Badge{Dot: workflowsPage.SidebarWaiting(), Mark: widget.MarkWarn} },
		Subtitle: workflowsPage.SidebarSubtitle,
		Actions:  workflowsPage.SidebarActions,
		OnSelect: rem.ReloadWorkflows,
		View:     workflowsPage.Sidebar,
	})
	sh.OnRoute(workflowsPage.Entered)
	cn.onSwitch(workflowsPage.Reset)

	agentsPage := agents.New(rem, confirm, sh.Open)
	sh.Add(shell.Main, "/agents", agentsPage.View)
	sh.AddSidebarView(shell.SidebarView{
		ID:       "agents",
		Group:    shell.RailSetup,
		Action:   "nav.agents",
		Path:     route.Agents,
		Icon:     icon.Action("nav.agents"),
		Subtitle: agentsPage.SidebarSubtitle,
		Actions:  agentsPage.SidebarActions,
		View:     agentsPage.Sidebar,
	})
	cn.onSwitch(agentsPage.Reset)

	projectsPage := projects.New(rem, confirm, sh.Open)
	sh.Add(shell.Main, "/projects", projectsPage.View)
	sh.AddSidebarView(shell.SidebarView{
		ID:       "projects",
		Group:    shell.RailSetup,
		Action:   "nav.projects",
		Path:     route.Projects,
		Icon:     icon.Action("nav.projects"),
		Subtitle: projectsPage.SidebarSubtitle,
		Actions:  projectsPage.SidebarActions,
		View:     projectsPage.Sidebar,
	})
	cn.onSwitch(projectsPage.Reset)

	machinesPage := machines.New(rem, confirm, sh.Open)
	sh.Add(shell.Main, "/machines", machinesPage.View)
	sh.AddSidebarView(shell.SidebarView{
		ID:       "machines",
		Group:    shell.RailSetup,
		Action:   "nav.machines",
		Path:     route.Machines,
		Icon:     icon.Action("nav.machines"),
		Badge:    func() shell.Badge { return shell.Badge{Count: machinesPage.SidebarPending(), Mark: widget.MarkWarn} },
		Subtitle: machinesPage.SidebarSubtitle,
		Actions:  machinesPage.SidebarActions,
		View:     machinesPage.Sidebar,
	})
	cn.onSwitch(machinesPage.Reset)

	sh.SetDefaultView("chats")
	sh.OnNewTab(chatPage.NewChat)

	cn.settings = settings.New(rem, profiles, shell.ErrorText, settings.Actions{
		ChangeProfile: cn.changeProfile,
		UseLocal:      cn.useLocal,
		CheckLocal:    func() { go cn.checkLocal() },
	})
	cn.settings.AddSection("look", locales.Look, sh.LookView)
	sh.Add(shell.Main, "/settings", cn.settings.View)
	cn.onSwitch(cn.settings.Reset)

	launch := launcher.New(rem, inb, launcher.Actions{Run: sh.Run, Handles: sh.Handles, Open: sh.Open})
	sh.AddOverlay(launch.View)
	sh.Handle("palette.open", launch.Open)
	cn.onSwitch(launch.Reset)

	sh.AddOverlay(confirm.View)
	cn.onSwitch(confirm.Reset)
	return cn
}
