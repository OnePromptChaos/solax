package main

import (
	"net/url"
	"strings"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/remotepath"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/internal/shell"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func registerTabMeta(sh *shell.Shell, rem *remote.State) {
	sh.SetTabMeta("/tasks/{id}", func(loc string, _ url.Values) shell.TabInfo {
		id, ok := route.TaskID(loc)
		if !ok {
			return shell.TabInfo{Title: loc, SVG: icon.Bot}
		}
		if j, ok := rem.Task(id); ok {
			state := ""
			if j.State.Active() || j.State == protocol.TaskFailed {
				state = string(j.State)
			}
			return shell.TabInfo{Title: j.Label(j.Title), SVG: icon.Runtime(rem.TaskRuntime(j)), State: state}
		}
		return shell.TabInfo{Title: id, SVG: icon.Bot}
	})
	sh.SetTabMeta("/workflows/{ref}", func(loc string, _ url.Values) shell.TabInfo {
		ref, ok := route.WorkflowRef(loc)
		if !ok {
			return shell.TabInfo{Title: loc, SVG: icon.Workflow}
		}
		if it, ok := rem.Workflow(ref); ok {
			if it.Run != nil {
				state := ""
				if it.Run.State.Active() || it.Run.State == protocol.WorkflowWaiting || it.Run.State == protocol.WorkflowFailed {
					state = string(it.Run.State)
				}
				return shell.TabInfo{Title: it.Run.Title, SVG: icon.Workflow, State: state}
			}
			if it.Saved != nil {
				return shell.TabInfo{Title: it.Saved.Name, SVG: icon.Workflow}
			}
		}
		return shell.TabInfo{Title: ref, SVG: icon.Workflow}
	})
	sh.SetTabMeta(route.NewSession, func(string, url.Values) shell.TabInfo {
		return shell.TabInfo{Title: locales.ProjectNewSession(), SVG: icon.Plus}
	})
	sh.SetTabMeta(route.Sessions, func(string, url.Values) shell.TabInfo {
		return shell.TabInfo{Title: locales.NavChats(), SVG: icon.NavChat}
	})
	sh.SetTabMeta(route.Workflows, func(string, url.Values) shell.TabInfo {
		return shell.TabInfo{Title: locales.NavWorkflows(), SVG: icon.Workflow}
	})
	sh.SetTabMeta(route.Bots, func(_ string, q url.Values) shell.TabInfo {
		if q.Get("new") != "" {
			return shell.TabInfo{Title: locales.NewBot(), SVG: icon.Bot}
		}
		if b, ok := rem.BotByID(q.Get("id")); ok {
			return shell.TabInfo{Title: rem.BotLabel(b), SVG: icon.Bot}
		}
		return shell.TabInfo{Title: locales.NavBots(), SVG: icon.Bot}
	})
	sh.SetTabMeta(route.Projects, func(_ string, q url.Values) shell.TabInfo {
		if id := q.Get("id"); id != "" {
			for _, pr := range rem.Projects() {
				if pr.ID == id {
					return shell.TabInfo{Title: rem.ProjectLabel(pr), SVG: icon.Folder}
				}
			}
		}
		return shell.TabInfo{Title: locales.NavProjects(), SVG: icon.Folder}
	})
	sh.SetTabMeta(route.Machines, func(_ string, q url.Values) shell.TabInfo {
		if id := q.Get("id"); id != "" {
			for _, m := range rem.Machines() {
				if m.ID == id {
					return shell.TabInfo{Title: m.Name, SVG: icon.Machine}
				}
			}
		}
		return shell.TabInfo{Title: locales.NavMachines(), SVG: icon.Machine}
	})
	sh.SetTabMeta(route.File, func(_ string, q url.Values) shell.TabInfo {
		fp := q.Get("path")
		title := remotepath.FileName(fp)
		if title == "" {
			title = locales.PanelFiles()
		}
		return shell.TabInfo{Title: title, SVG: icon.Doc, IconColor: theme.FileExtColor(fp)}
	})
	sh.SetTabMeta(route.Diff, func(_ string, q url.Values) shell.TabInfo {
		fp := strings.TrimRight(q.Get("file"), "/")
		title := locales.GitAllChanges()
		if name := remotepath.FileName(fp); name != "" {
			title = name + " · Diff"
		}
		return shell.TabInfo{Title: title, SVG: icon.GitBranch}
	})
}
