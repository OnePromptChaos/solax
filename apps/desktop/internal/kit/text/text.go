package text

import (
	"fmt"
	"strings"
	"time"

	"github.com/austiecodes/solax/apps/desktop/internal/actions"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func Clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func Count(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprint(n)
}

func Ago(at time.Time) string {
	d := time.Since(at)
	switch {
	case d < time.Minute:
		return locales.AgoNow()
	case d < time.Hour:
		return locales.AgoMinutes(int(d.Minutes()))
	case d < 24*time.Hour:
		return locales.AgoHours(int(d.Hours()))
	}
	return at.Local().Format(locales.AgoLayout())
}

func Since(at time.Time) string {
	d := time.Since(at)
	switch {
	case d < time.Minute:
		return locales.SinceNow()
	case d < time.Hour:
		return locales.SinceMinutes(int(d.Minutes()))
	case d < 24*time.Hour:
		return locales.SinceHours(int(d.Hours()))
	case d < 7*24*time.Hour:
		return locales.SinceDays(int(d.Hours() / 24))
	}
	return at.Local().Format(locales.SinceLayout())
}

func Elapsed(d time.Duration) string {
	d = max(d, 0).Truncate(time.Second)
	h, m, sec := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, sec)
	}
	return fmt.Sprintf("%d:%02d", m, sec)
}

func StateWord(state string) string {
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

var actionTitles = map[string]func() string{
	"settings.open":  locales.ActionSettings,
	"palette.open":   locales.ActionGoTo,
	"session.new":    locales.ProjectNewSession,
	"nav.home":       locales.NavHome,
	"nav.chat":       locales.NavChats,
	"nav.workflows":  locales.NavWorkflows,
	"nav.bots":       locales.NavBots,
	"nav.projects":   locales.NavProjects,
	"nav.machines":   locales.NavMachines,
	"nav.back":       locales.ActionBack,
	"nav.forward":    locales.ActionForward,
	"sidebar.toggle": locales.ActionToggleSidebar,
	"panel.toggle":   locales.ActionTogglePanel,
	"files.toggle":   locales.ActionToggleFiles,
	"changes.toggle": locales.ActionToggleChanges,
	"tab.close":      locales.CloseTab,
	"theme.toggle":   locales.ActionToggleDark,
	"data.reload":    locales.ActionReload,
}

func ActionTitle(id string) string {
	if t, ok := actionTitles[id]; ok {
		return t()
	}
	a, _ := actions.Find(id)
	return a.Title
}

func MenuTitle(menu string) string {
	switch menu {
	case actions.MenuGo:
		return locales.MenuGo()
	case actions.MenuView:
		return locales.MenuView()
	}
	return menu
}

func Tip(label, id string) string {
	a, _ := actions.Find(id)
	if k := actions.Glyphs(a.Keys); k != "" {
		return label + " (" + k + ")"
	}
	return label
}
