package cli

import (
	"bufio"
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	"github.com/spf13/cobra"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func chatCmd(g *globals) *cobra.Command {
	var bot, runtime, project, session, modelName, effort string
	cmd := &cobra.Command{
		Use:   "chat [message]",
		Short: T("Start or resume a project session (one message per line)"),
		Example: `  solax chat --project app
  solax chat --project app --runtime codex --model gpt-5.5 --effort high "Review the login flow"
  solax chat --project app --bot reviewer "Review the login flow"
  solax chat --session T-12 "Add tests"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			session = strings.TrimSpace(session)
			setup := protocol.ACPSetup{
				Kind: "task", Project: strings.TrimSpace(project),
				Bot: strings.TrimSpace(bot), Runtime: protocol.Kind(strings.TrimSpace(runtime)),
				Model: strings.TrimSpace(modelName), Effort: strings.TrimSpace(effort),
			}
			switch {
			case f.Changed("session") && (session == "" || f.Changed("project") || f.Changed("runtime") || f.Changed("bot") || f.Changed("model") || f.Changed("effort")):
				return errors.New(T("use --session with a task ID or number and omit --project, --runtime, --bot, --model and --effort"))
			case session == "" && setup.Project == "":
				return errors.New(T("use --project to start a session or --session to resume one"))
			case f.Changed("bot") && f.Changed("runtime"):
				return errors.New(T("choose either --bot or --runtime"))
			case f.Changed("bot") && setup.Bot == "":
				return errors.New(T("--bot requires a bot name or ID"))
			case f.Changed("runtime") && setup.Runtime == "":
				return errors.New(T("--runtime requires a runtime name"))
			}
			c, err := g.client()
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			view := chatView{out: cmd.OutOrStdout(), json: g.json}
			if session != "" {
				ref := strings.TrimPrefix(session, "task/")
				if ref == "" || strings.Contains(ref, "/") {
					return errors.New(T("only a project session that you started can be resumed"))
				}
				j, err := c.Task(ctx, ref)
				if err != nil {
					return err
				}
				if j.ID == "" || j.RequestedBy != "human" || j.ParentSessionID != "" || j.WorkflowID != "" || j.State == protocol.TaskCancelled {
					return errors.New(T("only a project session that you started can be resumed"))
				}
				view.root, view.label = acp.SessionID(protocol.PublicSessionID("task", j.ID)), j.TargetLabel()
			} else {
				if setup.Bot == "" && setup.Runtime == "" {
					setup.Runtime, err = projectRuntime(ctx, c, setup.Project)
					if err != nil {
						return err
					}
				}
				view.label = cmp.Or(setup.Bot, string(setup.Runtime))
			}
			h := client.ACPHandlers{Name: "solax-cli", Update: view.update}
			var lines <-chan chatLine
			var announced bool
			pending := chatPrompt(strings.Join(args, " "))
			return follow(ctx, c, cmd.ErrOrStderr(), h, func(wire *client.ACP) error {
				id, err := view.open(ctx, wire, setup)
				if err != nil {
					return err
				}
				if !announced {
					fmt.Fprintf(cmd.ErrOrStderr(), T("Session %s\n"), id)
					announced = true
				}
				for {
					if pending != nil {
						pending.SessionID = id
						if _, err := wire.Prompt(ctx, *pending); err != nil {
							if lines == nil || client.Retryable(err) {
								return err
							}
							fmt.Fprintln(cmd.ErrOrStderr(), T("send:"), err)
						}
						pending = nil
					}
					if lines == nil {
						lines = readChatLines(ctx, cmd.InOrStdin())
					}
					select {
					case <-wire.Done():
						return wire.Wait()
					case l, ok := <-lines:
						if !ok {
							return wire.Wait()
						}
						if l.err != nil {
							return l.err
						}
						pending = chatPrompt(l.text)
					}
				}
			})
		},
	}
	cmd.Flags().StringVar(&project, "project", "", T("project name or ID for a new session"))
	cmd.Flags().StringVar(&runtime, "runtime", "", T("coding runtime on the project machine (claude, codex, pi, agy, or a custom fork). Defaults to the first ready runtime"))
	cmd.Flags().StringVar(&bot, "bot", "", T("bot name or ID for a new session. Omit --runtime to use a bot"))
	cmd.Flags().StringVar(&modelName, "model", "", T("model override for a new session"))
	cmd.Flags().StringVar(&effort, "effort", "", T("reasoning effort override for a new session"))
	cmd.Flags().StringVar(&session, "session", "", T("resume by public task session ID, task ID or task number"))
	return cmd
}

func projectRuntime(ctx context.Context, c *client.Client, ref string) (protocol.Kind, error) {
	projects, err := c.Projects(ctx)
	if err != nil {
		return "", err
	}
	var project *protocol.Project
	for _, p := range projects {
		if p.ID != ref && p.Name != ref {
			continue
		}
		if project != nil {
			return "", fmt.Errorf(T("project %q matches more than one project. Use a unique name or ID"), ref)
		}
		project = &p
	}
	if project == nil {
		return "", fmt.Errorf(T("project %q was not found"), ref)
	}
	machines, err := c.Machines(ctx)
	if err != nil {
		return "", err
	}
	for _, m := range machines {
		if project.MachineID != "" {
			if m.ID != project.MachineID {
				continue
			}
		} else if project.Machine == "" || m.Name != project.Machine {
			continue
		}
		for _, rt := range m.Runtimes {
			if rt.OK {
				return rt.Kind, nil
			}
		}
		return "", fmt.Errorf(T("no runtime is ready for project %q. Install a coding CLI on its machine or specify --runtime or --bot"), ref)
	}
	return "", fmt.Errorf(T("cannot find the machine for project %q"), ref)
}

func chatPrompt(text string) *acp.PromptRequest {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	req := protocol.Prompt(text, rand.Text())
	return &req
}

type chatLine struct {
	text string
	err  error
}

func readChatLines(ctx context.Context, in io.Reader) <-chan chatLine {
	lines := make(chan chatLine)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(in)
		sc.Buffer(nil, 8<<20)
		for sc.Scan() {
			select {
			case lines <- chatLine{text: sc.Text()}:
			case <-ctx.Done():
				return
			}
		}
		if err := sc.Err(); err != nil {
			select {
			case lines <- chatLine{err: err}:
			case <-ctx.Done():
			}
		}
	}()
	return lines
}

type chatView struct {
	out   io.Writer
	json  bool
	label string

	mu        sync.Mutex
	root      acp.SessionID
	high      uint64
	replaying bool
}

func (v *chatView) open(ctx context.Context, wire *client.ACP, setup protocol.ACPSetup) (acp.SessionID, error) {
	v.mu.Lock()
	id := v.root
	v.replaying = id != ""
	v.mu.Unlock()
	if id != "" {
		_, err := wire.Resume(ctx, acp.ResumeSessionRequest{SessionID: id, Cwd: "/", ReplayFrom: acp.ReplayFromStart{}})
		return id, err
	}
	out, err := wire.CreateSession(ctx, setup)
	if err != nil {
		return "", err
	}
	id = out.SessionID
	if id == "" {
		return "", errors.New(T("the server did not identify the task session"))
	}
	v.mu.Lock()
	v.root = id
	v.mu.Unlock()
	return id, nil
}

func (v *chatView) update(e protocol.Event) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if e.SessionID != v.root || e.Seq != 0 && e.Seq <= v.high {
		return
	}
	v.high = max(v.high, e.Seq)
	switch u := e.Update.(type) {
	case acp.SessionUpdateReplayComplete:
		v.replaying = false
		return
	case acp.SessionUpdateAgentMessage:
		if text := protocol.Text(u.Content.Or(nil)); !v.json && text != "" {
			fmt.Fprintf(v.out, "[%s] %s\n", v.label, text)
		}
	case acp.SessionUpdateSessionMessage:
		if text := protocol.Text(u.Content.Or(nil)); !v.json && text != "" {
			fmt.Fprintf(v.out, "[%s] %s\n", u.SenderSessionID.Or(acp.SessionID(T("system"))), text)
		}
	case acp.SessionUpdateSubagentUpdate:
		if !v.json && !u.State.IsZero() {
			fmt.Fprintln(v.out, "  ·", childSummary(u))
		}
	case acp.SessionUpdateUserMessage:
		if text := protocol.Text(u.Content.Or(nil)); v.replaying && !v.json && text != "" {
			fmt.Fprintf(v.out, "[%s] %s\n", T("you"), text)
		}
	default:
		return
	}
	if v.json {
		printEvent(v.out, e, true, false)
	}
}
