package main

import (
	"errors"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"

	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

var actionTitles = map[string]func() string{
	"settings.open":  locales.ActionSettings,
	"palette.open":   locales.ActionGoTo,
	"nav.chat":       locales.NavChat,
	"nav.tasks":      locales.NavTasks,
	"nav.workflows":  locales.NavWorkflows,
	"nav.agents":     locales.NavAgents,
	"nav.projects":   locales.NavProjects,
	"nav.machines":   locales.NavMachines,
	"sidebar.toggle": locales.ActionToggleSidebar,
	"theme.toggle":   locales.ActionToggleDark,
	"data.reload":    locales.ActionReload,
}

func menuTitle(menu string) string {
	switch menu {
	case "Go":
		return locales.MenuGo()
	case "View":
		return locales.MenuView()
	}
	return menu
}

func stateWord(state string) string {
	switch state {
	case "queued":
		return locales.StateQueued()
	case "running":
		return locales.StateRunning()
	case "waiting":
		return locales.StateWaiting()
	case "done":
		return locales.StateDone()
	case "failed":
		return locales.StateFailed()
	case "cancelled":
		return locales.StateCancelled()
	case string(protocol.MachinePending):
		return locales.StatePending()
	case string(protocol.MachineApproved):
		return locales.StateApproved()
	case string(protocol.MachineRevoked):
		return locales.StateRevoked()
	case "connecting":
		return locales.ConnConnecting()
	case "connected":
		return locales.ConnConnected()
	case "disconnected":
		return locales.ConnDisconnected()
	}
	return state
}

func errText(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, profile.ErrNoProfile):
		return locales.ErrNoProfile()
	case errors.Is(err, remote.ErrNoClient):
		return locales.NotConnected()
	case errors.Is(err, remote.ErrStreamClosed):
		return locales.StreamClosed()
	}
	return err.Error()
}

const langSystem = ""

func languages() []string { return []string{langSystem, "en", "zh-Hans"} }

func languageLabel(tag string) string {
	if tag == langSystem {
		return locales.LanguageSystem()
	}
	return i18n.Autonym(tag)
}

func (d *desktop) setLanguage(tag string) {
	d.lang = tag
	if d.win != nil {
		mygo.App.SetLocale(tag)
	}
}

func (d *desktop) localeChanged() {
	mygo.App.SetMenu(d.menu())
}
