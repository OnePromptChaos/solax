package main

import (
	"embed"

	"github.com/egoist/mygo/ui"
)

//go:embed icons/*.svg
var iconFiles embed.FS

func glyph(name string) *ui.SVG {
	b, err := iconFiles.ReadFile("icons/" + name + ".svg")
	if err != nil {
		panic("solax: no icon " + name)
	}
	return ui.MustParseSVG(b)
}

var (
	sidebarIcon  = glyph("f7-sidebar-left")
	searchIcon   = glyph("f7-search")
	returnIcon   = glyph("f7-return")
	gearIcon     = glyph("f7-gear-alt")
	reloadIcon   = glyph("f7-arrow-clockwise")
	sparklesIcon = glyph("f7-sparkles")
	tasksIcon    = glyph("f7-list-bullet-indent")
	workflowIcon = glyph("f7-flowchart")
	agentIcon    = glyph("meteor-terminal")
	machineIcon  = glyph("f7-desktopcomputer")
	plusIcon     = glyph("f7-plus")
	closeIcon    = glyph("f7-xmark")
	folderIcon   = glyph("f7-folder")
	organizeIcon = glyph("f7-line-horizontal-3-decrease")

	questionIcon = glyph("f7-question-circle")
	clockIcon    = glyph("f7-clock")
	peopleIcon   = glyph("f7-person-2")
	bookIcon     = glyph("f7-book")
	replyIcon    = glyph("f7-arrowshape-turn-up-left")

	thoughtIcon   = glyph("f7-lightbulb")
	docIcon       = glyph("f7-doc")
	pencilIcon    = glyph("f7-pencil")
	globeIcon     = glyph("f7-globe")
	toolIcon      = glyph("f7-wrench")
	chevronIcon   = glyph("f7-chevron-right")
	sendIcon      = glyph("f7-arrow-up")
	arrowDownIcon = glyph("f7-arrow-down")
)
