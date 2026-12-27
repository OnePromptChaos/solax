package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func taskCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "task", Short: T("Send and manage tasks for bots and coding runtimes")}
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
					fmt.Fprintln(tw, T("CODE\tID\tTARGET\tPROJECT\tSTATE\tAGE\tTITLE"))
					for _, j := range js {
						fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", j.Code(), j.ID, j.TargetLabel(), orDash(j.Project), T(string(j.State)), age(j.CreatedAt), j.Title)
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
		Short: T("Print the stored events of a task"),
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
	fmt.Fprintf(w, T("task:    %s\ntarget:  %s\nstate:   %s\ncreated: %s\n"), taskLabel(j), j.TargetLabel(), T(string(j.State)), j.CreatedAt.Local().Format(time.DateTime))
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

The input starts a new turn after the current turn ends. Use --steer
to add input to the current turn. Only a workflow can reply to its own
tasks.`),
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
				if steer && j.State == protocol.TaskRunning {
					fmt.Fprintf(w, T("steered task %s (%s).\n"), taskLabel(j), j.TargetLabel())
					return
				}
				fmt.Fprintf(w, T("sent to task %s (%s). The result will follow when the turn ends.\n"), taskLabel(j), j.TargetLabel())
			})
		},
	}
	cmd.Flags().BoolVar(&steer, "steer", false, T("add the input to the running turn"))
	return cmd
}

func taskSendCmd(g *globals) *cobra.Command {
	var project, runtime, machine string
	cmd := &cobra.Command{
		Use:   "send [<bot>] <prompt>",
		Short: T("Send a task to a bot or a coding runtime"),
		Long: T(`Send a task to a bot or a coding runtime. Solax returns the task ID
immediately. A delegated task reports its result to the parent session.

Use a bot name or ID followed by the prompt. For a direct task, use
--runtime and supply only the prompt. The project selects the machine.
Without --project, a direct task uses --machine or this machine.

A delegated task uses the parent project by default. If you start a task
without a project, Solax creates one under ~/.solax/projects.`),
		Example: `  solax task send reviewer "Review the login flow" --project app
  solax task send --runtime codex --project app "Fix the failing test"
  solax task send --runtime pi --machine dev "Draft a release note"`,
		Args: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("runtime") {
				if strings.TrimSpace(runtime) == "" {
					return errors.New(T("--runtime requires a runtime name"))
				}
				if len(args) != 1 {
					return errors.New(T("with --runtime, supply one prompt and omit the bot name"))
				}
				return nil
			}
			if cmd.Flags().Changed("machine") {
				return errors.New(T("--machine requires --runtime"))
			}
			if len(args) != 2 || strings.TrimSpace(args[0]) == "" {
				return errors.New(T("supply a bot and a prompt or use --runtime with a prompt"))
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			req := protocol.DispatchRequest{Project: strings.TrimSpace(project)}
			if cmd.Flags().Changed("runtime") {
				req.Runtime, req.Machine, req.Prompt = protocol.Kind(strings.TrimSpace(runtime)), strings.TrimSpace(machine), args[0]
				if req.Machine == "" && req.Project == "" {
					req.Machine = localMachine()
				}
			} else {
				req.Bot, req.Prompt = strings.TrimSpace(args[0]), args[1]
			}
			j, err := c.Dispatch(cmd.Context(), req)
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), j, func(w io.Writer) {
				fmt.Fprintf(w, T("task %s queued for %s in project %s. Solax will report the result when the task ends.\n"), taskLabel(j), j.TargetLabel(), j.Project)
			})
		},
	}
	cmd.Flags().StringVar(&runtime, "runtime", "", T("coding runtime (claude, codex, pi, agy, or a custom fork)"))
	cmd.Flags().StringVar(&machine, "machine", "", T("machine name or ID for --runtime (default: the project machine or this machine)"))
	cmd.Flags().StringVar(&project, "project", "", T("project name or ID (default: the parent project or a new project)"))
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
