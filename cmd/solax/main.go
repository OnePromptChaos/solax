package main

import (
	"github.com/austiecodes/solax/internal/cli"
	"github.com/austiecodes/solax/internal/workflowrunner"
)

func main() {
	if workflowrunner.RunCommand() {
		return
	}
	cli.Execute()
}
