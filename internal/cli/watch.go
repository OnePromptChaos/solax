package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func watchCmd(g *globals) *cobra.Command {
	var deltas bool
	cmd := &cobra.Command{
		Use:   "watch",
		Short: T("Follow runtime events, tasks and session messages live"),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			out := cmd.OutOrStdout()
			h := client.ACPHandlers{
				Name: "solax-cli", Watch: true,
				Update: func(e protocol.Event) { printUpdate(out, e, g.json, deltas) },
				Push:   func(p protocol.Push) { printPush(out, p, g.json) },
			}
			return follow(ctx, c, cmd.ErrOrStderr(), h, (*client.ACP).Wait)
		},
	}
	cmd.Flags().BoolVar(&deltas, "deltas", false, T("also print streamed deltas"))
	return cmd
}

func follow(ctx context.Context, c *client.Client, stderr io.Writer, h client.ACPHandlers, read func(*client.ACP) error) error {
	for {
		wire, err := c.DialACP(ctx, h)
		if err == nil {
			err = read(wire)
			wire.Close()
		}
		if ctx.Err() != nil {
			return nil
		}
		if !client.Retryable(err) {
			return err
		}
		fmt.Fprintf(stderr, T("stream: %v; reconnecting\n"), err)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
	}
}

func printUpdate(w io.Writer, e protocol.Event, asJSON, deltas bool) {
	if asJSON {
		printEvent(w, e, true, deltas)
		return
	}
	var b strings.Builder
	printEvent(&b, e, false, deltas)
	if b.Len() > 0 {
		fmt.Fprintf(w, "%-28s %s", short(string(e.SessionID)), b.String())
	}
}

func printPush(w io.Writer, p protocol.Push, asJSON bool) {
	if asJSON {
		_ = json.NewEncoder(w).Encode(p)
		return
	}
	switch p.Event {
	case "task":
		var j protocol.Task
		if json.Unmarshal(p.Payload, &j) == nil {
			fmt.Fprintf(w, T("== task %s (%s): %s %s\n"), taskLabel(j), j.TargetLabel(), T(string(j.State)), j.Error)
		}
	default:
		fmt.Fprintf(w, "== %s\n", p.Event)
	}
}
