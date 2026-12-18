package workflowrunner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/austiecodes/solax/internal/workflowrpc"
)

func RunCommand() bool {
	if len(os.Args) != 2 || os.Args[1] != workflowrpc.Command {
		return false
	}
	if err := Serve(context.Background(), os.Stdin, os.Stdout); err != nil && !errors.Is(err, io.EOF) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return true
}
