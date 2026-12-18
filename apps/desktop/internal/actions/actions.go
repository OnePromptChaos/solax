package actions

import (
	"runtime"
	"strings"
)

type Action struct {
	ID       string
	Title    string
	Menu     string
	Keys     string
	NewGroup bool
}

const (
	MenuApp  = "Solax"
	MenuGo   = "Go"
	MenuView = "View"
)

var All = []Action{
	{ID: "settings.open", Title: "Settings…", Menu: MenuApp, Keys: "CmdOrCtrl+,"},

	{ID: "palette.open", Title: "Go to…", Menu: MenuGo, Keys: "CmdOrCtrl+K"},
	{ID: "nav.chat", Title: "Chats", Menu: MenuGo, Keys: "CmdOrCtrl+1"},
	{ID: "nav.activity", Title: "Activity", Menu: MenuGo, Keys: "CmdOrCtrl+2"},
	{ID: "nav.workflows", Title: "Workflows", Menu: MenuGo, Keys: "CmdOrCtrl+3"},
	{ID: "nav.agents", Title: "Agents", Menu: MenuGo, Keys: "CmdOrCtrl+4"},
	{ID: "nav.projects", Title: "Projects", Menu: MenuGo, Keys: "CmdOrCtrl+5"},
	{ID: "nav.machines", Title: "Machines", Menu: MenuGo, Keys: "CmdOrCtrl+6"},
	{ID: "nav.back", Title: "Back", Menu: MenuGo, Keys: "CmdOrCtrl+[", NewGroup: true},
	{ID: "nav.forward", Title: "Forward", Menu: MenuGo, Keys: "CmdOrCtrl+]"},

	{ID: "sidebar.toggle", Title: "Toggle Sidebar", Menu: MenuView, Keys: "CmdOrCtrl+B"},
	{ID: "panel.toggle", Title: "Toggle Panel", Menu: MenuView, Keys: "CmdOrCtrl+Alt+B"},
	{ID: "tab.close", Title: "Close Tab", Menu: MenuView, Keys: "CmdOrCtrl+W"},
	{ID: "theme.toggle", Title: "Toggle Dark Mode", Menu: MenuView, Keys: "CmdOrCtrl+Shift+L"},
	{ID: "data.reload", Title: "Reload", Menu: MenuView, Keys: "CmdOrCtrl+R"},
}

func Find(id string) (Action, bool) {
	for _, a := range All {
		if a.ID == id {
			return a, true
		}
	}
	return Action{}, false
}

func InMenu(menu string) []Action {
	var out []Action
	for _, a := range All {
		if a.Menu == menu {
			out = append(out, a)
		}
	}
	return out
}

func Glyphs(accel string) string {
	return glyphs(accel, runtime.GOOS == "darwin")
}

type modifier struct {
	on    bool
	label string
}

func glyphs(accel string, mac bool) string {
	if accel == "" {
		return ""
	}
	parts := strings.Split(accel, "+")
	key := parts[len(parts)-1]
	if key == "" && len(parts) > 1 {
		key = "+"
	}
	var ctrl, alt, shift, cmd bool
	for _, m := range parts[:len(parts)-1] {
		switch strings.ToLower(m) {
		case "cmdorctrl", "commandorcontrol":
			if mac {
				cmd = true
			} else {
				ctrl = true
			}
		case "cmd", "command", "super", "meta":
			cmd = true
		case "ctrl", "control":
			ctrl = true
		case "alt", "option":
			alt = true
		case "shift":
			shift = true
		}
	}
	key = keyName(key, mac)
	if !mac {
		var out []string
		for _, m := range []modifier{{cmd, "Super"}, {ctrl, "Ctrl"}, {alt, "Alt"}, {shift, "Shift"}} {
			if m.on {
				out = append(out, m.label)
			}
		}
		return strings.Join(append(out, key), "+")
	}
	var b strings.Builder
	for _, m := range []modifier{{ctrl, "⌃"}, {alt, "⌥"}, {shift, "⇧"}, {cmd, "⌘"}} {
		if m.on {
			b.WriteString(m.label)
		}
	}
	b.WriteString(key)
	return b.String()
}

func keyName(key string, mac bool) string {
	macNames := map[string]string{
		"enter": "↩", "return": "↩", "tab": "⇥", "space": "Space", "backspace": "⌫", "delete": "⌦",
		"escape": "⎋", "esc": "⎋", "up": "↑", "down": "↓", "left": "←", "right": "→",
	}
	pcNames := map[string]string{
		"enter": "Enter", "return": "Enter", "tab": "Tab", "space": "Space", "backspace": "Backspace", "delete": "Del",
		"escape": "Esc", "esc": "Esc", "up": "↑", "down": "↓", "left": "←", "right": "→",
	}
	names := pcNames
	if mac {
		names = macNames
	}
	if n, ok := names[strings.ToLower(key)]; ok {
		return n
	}
	return strings.ToUpper(key)
}
