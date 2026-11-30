package icon

import (
	"embed"

	"github.com/egoist/mygo/ui"
)

//go:embed icons/*.svg
var files embed.FS

func load(name string) *ui.SVG {
	b, err := files.ReadFile("icons/" + name + ".svg")
	if err != nil {
		panic("solax: no icon " + name)
	}
	return ui.MustParseSVG(b)
}

var (
	Sidebar  = load("f7-sidebar-left")
	Search   = load("f7-search")
	Return   = load("f7-return")
	Gear     = load("f7-gear-alt")
	Reload   = load("f7-arrow-clockwise")
	Sparkles = load("f7-sparkles")
	Tasks    = load("f7-list-bullet-indent")
	Workflow = load("f7-flowchart")
	Agent    = load("meteor-terminal")
	Machine  = load("f7-desktopcomputer")
	Plus     = load("f7-plus")
	Close    = load("f7-xmark")
	Folder   = load("f7-folder")
	Organize = load("f7-line-horizontal-3-decrease")

	Question = load("f7-question-circle")
	Clock    = load("f7-clock")
	People   = load("f7-person-2")
	Book     = load("f7-book")
	Reply    = load("f7-arrowshape-turn-up-left")

	Thought   = load("f7-lightbulb")
	Doc       = load("f7-doc")
	Pencil    = load("f7-pencil")
	Globe     = load("f7-globe")
	Tool      = load("f7-wrench")
	Chevron   = load("f7-chevron-right")
	Send      = load("f7-arrow-up")
	ArrowDown = load("f7-arrow-down")
)

var byAction = map[string]*ui.SVG{
	"nav.chat":      Sparkles,
	"nav.tasks":     Tasks,
	"nav.workflows": Workflow,
	"nav.agents":    Agent,
	"nav.projects":  Folder,
	"nav.machines":  Machine,
}

func Action(id string) *ui.SVG { return byAction[id] }
