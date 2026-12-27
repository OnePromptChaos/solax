package icon

import (
	"embed"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/pkg/protocol"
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
	NavChat      = load("nav-chat")
	NavWorkflows = load("nav-workflows")
	NavBots      = load("nav-agents")
	NavProjects  = load("nav-projects")
	NavMachines  = load("nav-machines")
	Brand        = load("solax-mark")

	Sidebar     = load("f7-sidebar-left")
	Panel       = load("f7-sidebar-right")
	Back        = load("f7-chevron-left")
	ArrowLeft   = load("f7-arrow-left")
	ArrowRight  = load("f7-arrow-right")
	Promote     = load("f7-arrow-up-right")
	Widen       = load("f7-arrow-up-left-arrow-down-right")
	Narrow      = load("f7-arrow-down-right-arrow-up-left")
	Search      = load("f7-search")
	Return      = load("f7-return")
	Gear        = load("f7-gear-alt")
	Reload      = load("f7-arrow-clockwise")
	Sparkles    = load("f7-sparkles")
	Chat        = load("f7-chat-bubble")
	Bell        = load("f7-bell")
	Play        = load("f7-play")
	Tasks       = load("f7-list-bullet-indent")
	Workflow    = load("f7-flowchart")
	Bot         = load("meteor-terminal")
	Machine     = load("f7-desktopcomputer")
	Plus        = load("f7-plus")
	Minus       = load("f7-minus")
	Close       = load("f7-xmark")
	Folder      = load("f7-folder")
	FolderPlus  = load("folder-plus")
	GitBranch   = load("git-branch")
	CollapseAll = load("collapse-all")
	All         = load("f7-square-grid-2x2")

	Question = load("f7-question-circle")
	Clock    = load("f7-clock")
	People   = load("f7-person-2")
	Book     = load("f7-book")
	Reply    = load("f7-arrowshape-turn-up-left")

	Thought   = load("f7-lightbulb")
	Doc       = load("f7-doc")
	Image     = load("image")
	Copy      = load("f7-doc-on-doc")
	Pencil    = load("f7-pencil")
	Globe     = load("f7-globe")
	Tool      = load("f7-wrench")
	Chevron   = load("f7-chevron-right")
	Send      = load("f7-arrow-up")
	ArrowDown = load("f7-arrow-down")

	Claude = load("simple-icons-claude")
	Codex  = load("devicon-plain-codex")
	Pi     = load("pidev-pi")
	Agy    = load("antigravity-agy")
)

var byAction = map[string]*ui.SVG{
	"settings.open":  Gear,
	"session.new":    Plus,
	"nav.home":       Brand,
	"nav.chat":       Chat,
	"nav.workflows":  Workflow,
	"nav.bots":       Bot,
	"nav.projects":   Folder,
	"nav.machines":   Machine,
	"files.toggle":   Folder,
	"changes.toggle": GitBranch,
}

func Action(id string) *ui.SVG { return byAction[id] }

var byRuntime = map[protocol.Kind]*ui.SVG{
	protocol.KindClaude: Claude,
	protocol.KindCodex:  Codex,
	protocol.KindPi:     Pi,
	protocol.KindAgy:    Agy,
}

func Runtime(k protocol.Kind) *ui.SVG {
	if svg, ok := byRuntime[k]; ok {
		return svg
	}
	return Bot
}
