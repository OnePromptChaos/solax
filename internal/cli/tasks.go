package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"

	"github.com/austiecodes/solax/internal/auth"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func taskCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "task", Short: T("Give work to an agent; the result comes back later")}
	cmd.AddCommand(
		taskSendCmd(g),
		&cobra.Command{
			Use:   "list",
			Short: T("List recent tasks"),
			RunE: func(cmd *cobra.Command, args []string) error {
				c, err := g.client()
				if err != nil {
					return err
				}
				js, err := c.Tasks(cmd.Context(), 30)
				if err != nil {
					return err
				}
				return g.print(cmd.OutOrStdout(), js, func(w io.Writer) {
					tw := table(w)
					fmt.Fprintln(tw, T("CODE\tID\tAGENT\tPROJECT\tSTATE\tAGE\tTITLE"))
					for _, j := range js {
						fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", j.Code(), j.ID, j.Agent, orDash(j.Project), T(string(j.State)), age(j.CreatedAt), j.Title)
					}
					tw.Flush()
				})
			},
		},
		&cobra.Command{
			Use:   "show <task>",
			Short: T("Show the state and result of a task"),
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				c, err := g.client()
				if err != nil {
					return err
				}
				j, err := c.Task(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				return g.print(cmd.OutOrStdout(), j, func(w io.Writer) { printTask(w, j) })
			},
		},
		taskReplyCmd(g),
		&cobra.Command{
			Use:   "cancel <task>",
			Short: T("Stop a task"),
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				c, err := g.client()
				if err != nil {
					return err
				}
				j, err := c.CancelTask(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				return g.print(cmd.OutOrStdout(), j, func(w io.Writer) { fmt.Fprintf(w, T("task %s: %s\n"), taskLabel(j), T(string(j.State))) })
			},
		},
		taskEventsCmd(g),
	)
	return cmd
}

func taskEventsCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "events <task>",
		Short: T("Print the stored agent events of a task"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			j, err := c.Task(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			id := acp.SessionID(protocol.PublicSessionID("task", j.ID))
			out := cmd.OutOrStdout()
			var complete atomic.Bool
			wire, err := c.DialACP(cmd.Context(), client.ACPHandlers{
				Name: "solax-cli",
				Update: func(e protocol.Event) {
					if e.SessionID != id || complete.Load() {
						return
					}
					if _, ok := e.Update.(acp.SessionUpdateReplayComplete); ok {
						complete.Store(true)
					} else if e.Seq != 0 {
						printEvent(out, e, g.json, false)
					}
				},
			})
			if err != nil {
				return err
			}
			defer wire.Close()
			status, err := wire.Status(cmd.Context(), id)
			if err != nil {
				return err
			}
			obj, ok, err := status.Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
			if err != nil || !ok || obj.Kind != "task" || obj.ID != j.ID || obj.RootID == "" {
				return errors.New(T("the server did not identify the task session"))
			}
			_, err = wire.Resume(cmd.Context(), acp.ResumeSessionRequest{
				SessionID: acp.SessionID(obj.RootID), Cwd: "/", ReplayFrom: acp.ReplayFromStart{},
			})
			if err != nil {
				return err
			}
			if !complete.Load() {
				return errors.New(T("the server did not finish the task history"))
			}
			return nil
		},
	}
}

func printTask(w io.Writer, j protocol.Task) {
	fmt.Fprintf(w, T("task:     %s\nagent:   %s\nstate:   %s\ncreated: %s\n"), taskLabel(j), j.Agent, T(string(j.State)), j.CreatedAt.Local().Format(time.DateTime))
	if j.Error != "" {
		fmt.Fprintf(w, T("error:   %s\n"), j.Error)
	}
	fmt.Fprintf(w, T("prompt:\n%s\n"), indent(j.Prompt))
	if j.Result != "" {
		fmt.Fprintf(w, T("result:\n%s\n"), indent(j.Result))
	}
}

func indent(s string) string { return "  " + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n  ") }

func age(t time.Time) string {
	d := time.Since(t).Round(time.Second)
	switch {
	case d < time.Minute:
		return d.String()
	case d < time.Hour:
		return d.Round(time.Minute).String()
	}
	return d.Round(time.Hour).String()
}

func taskReplyCmd(g *globals) *cobra.Command {
	var steer bool
	cmd := &cobra.Command{
		Use:   "reply <task> <text>",
		Short: T("Send more input for a task"),
		Long: T(`Send more input for a task.

For a task you started, the input starts a new turn after the current one.
Use --steer to add the input to the current turn if the agent is busy.

For a task the Super Agent started, the Super Agent receives your message
and decides how to continue. Only a workflow can reply to its own tasks.`),
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			send := c.FollowUp
			if steer {
				send = c.Steer
			}
			j, err := send(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), j, func(w io.Writer) {
				if kind, _ := auth.KindOf(c.Token); kind == auth.KindClient && j.RequestedBy == "super" {
					fmt.Fprintf(w, T("sent your message about task %s to the Super Agent.\n"), taskLabel(j))
					return
				}
				if steer && j.State == "running" {
					fmt.Fprintf(w, T("steered task %s (%s).\n"), taskLabel(j), j.Agent)
					return
				}
				fmt.Fprintf(w, T("sent to task %s (%s). The new result comes back when the agent is done.\n"), taskLabel(j), j.Agent)
			})
		},
	}
	cmd.Flags().BoolVar(&steer, "steer", false, T("add the input to the running turn"))
	return cmd
}

func taskSendCmd(g *globals) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "send <agent> <prompt>",
		Short: T("Give a task to an agent and return at once"),
		Long: T(`Send gives a task to an agent and returns the task ID at once. It does not
wait. When the agent finishes, the task is done and has a result. If the
Super Agent sent the task, the result comes back to it as a new message.

The task works in the folder of --project. Without --project, Solax
launches a new project for the task in ~/.solax/projects on the machine of
the agent. The output names the project; give it to later tasks with
--project.`),
		Example: `  solax task send coder --project app "fix the failing test in ./auth"
  solax task send writer "draft a release note for v2"`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			j, err := c.Dispatch(cmd.Context(), protocol.DispatchRequest{Agent: args[0], Project: project, Prompt: args[1]})
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), j, func(w io.Writer) {
				fmt.Fprintf(w, T("task %s queued for agent %s in project %s. Do not wait for it: the result comes back when the task is done.\n"), taskLabel(j), j.Agent, j.Project)
			})
		},
	}
	cmd.Flags().StringVar(&project, "project", "", T("project to work in, by name or ID (default: a new project)"))
	return cmd
}

func taskLabel(j protocol.Task) string {
	if j.Number > 0 {
		return fmt.Sprintf("%s (%s)", j.Code(), j.ID)
	}
	return j.ID
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
