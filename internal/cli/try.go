package cli

import (
	"cmp"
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

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/runtime"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func tryCmd(g *globals) *cobra.Command {
	var (
		dir, model, effort, instructions string
		follow                           []string
		raw                              bool
	)
	cmd := &cobra.Command{
		Use:   "try <pi|codex|claude|agy> <prompt>",
		Short: T("Run a local coding runtime and print its session events"),
		Example: `  solax try claude "list the files here"
  solax try codex --dir ~/src/app "run the tests" --json
  solax try agy "explain this folder"
  solax try pi "say hi" --follow-up "now say bye"`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			ds, err := tryRuntimes()
			if err != nil {
				return err
			}
			drv, err := agent.Find(ds, protocol.Kind(strings.TrimSpace(args[0])))
			if err != nil {
				return err
			}
			if dir == "" {
				if dir, err = os.Getwd(); err != nil {
					return err
				}
			}
			sess, err := drv.Start(ctx, agent.SessionSpec{
				SessionID: fmt.Sprintf("try_%d", time.Now().Unix()),
				Dir:       dir, Model: model, Effort: effort, Instructions: instructions,
			})
			if err != nil {
				return err
			}
			defer sess.Close(context.WithoutCancel(ctx))

			inputs := append([]string{args[1]}, follow...)
			out := cmd.OutOrStdout()
			if err := send(ctx, sess, inputs[0]); err != nil {
				return err
			}
			inputs = inputs[1:]
			for {
				select {
				case <-ctx.Done():
					fmt.Fprintln(cmd.ErrOrStderr(), T("interrupt: stopping the session"))
					return nil
				case e, ok := <-sess.Events():
					if !ok {
						return nil
					}
					printEvent(out, e, g.json, raw)
					if _, ok := protocol.StateOf(e.Update).(acp.StateUpdateIdle); !ok {
						continue
					}
					if len(inputs) == 0 {
						return nil
					}
					if err := send(ctx, sess, inputs[0]); err != nil {
						return err
					}
					inputs = inputs[1:]
				}
			}
		},
	}
	f := cmd.Flags()
	f.StringVar(&dir, "dir", "", T("working folder of the runtime (default: current folder)"))
	f.StringVar(&model, "model", "", T("model for the runtime"))
	f.StringVar(&effort, "effort", "", T("reasoning effort for the runtime"))
	f.StringVar(&instructions, "instructions", "", T("text appended to the system prompt"))
	f.StringArrayVar(&follow, "follow-up", nil, T("another prompt, sent after the previous turn ends (repeatable)"))
	f.BoolVar(&raw, "deltas", false, T("also print streamed deltas"))
	return cmd
}

func send(ctx context.Context, s agent.Session, text string) error {
	_, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt(text, "")})
	return err
}

func printEvent(w io.Writer, e protocol.Event, asJSON, deltas bool) {
	if protocol.ChannelOf(e.Update) == protocol.ChannelLive && !deltas {
		return
	}
	if asJSON {
		b, _ := json.Marshal(e)
		fmt.Fprintln(w, string(b))
		return
	}
	line := fmt.Sprintf("%4d %-25s", e.Seq, e.Update.Tag())
	switch u := e.Update.(type) {
	case acp.SessionUpdateCustom:
		l, _ := protocol.LifecycleOf(e.Update)
		if l.Ref != nil {
			line += fmt.Sprintf(" %s %s", l.Ref.Kind, l.Ref.NativeID)
		}
		if l.ExitCode != nil {
			line += fmt.Sprintf(" exit=%d %s", *l.ExitCode, l.Reason)
		}
	case acp.SessionUpdateConfigOptionUpdate:
		if model, ok := protocol.ModelOf(u); ok && model != "" {
			line += " model=" + model
		}
		if effort, ok := protocol.EffortOf(u); ok && effort != "" {
			line += " effort=" + effort
		}
	case acp.SessionUpdateStateUpdate:
		switch s := u.Value.(type) {
		case acp.StateUpdateRunning:
			line += " running " + string(protocol.CauseOf(s))
		case acp.StateUpdateRequiresAction:
			line += " requires_action"
		case acp.StateUpdateIdle:
			line += " " + s.Value.Tag()
			switch end := s.Value.(type) {
			case acp.IdleStateUpdateEndTurn:
				line += tokens(end.Usage)
			case acp.IdleStateUpdateCancelled:
				line += tokens(end.Usage)
			case acp.IdleStateUpdateError:
				line += tokens(end.Usage)
				if end.Error != nil {
					line += ": " + end.Error.Message
				}
			}
		}
	case acp.SessionUpdateUserMessage:
		text := protocol.Text(u.Content.Or(nil))
		if n := len(protocol.Images(u.Content.Or(nil))); n > 0 {
			tag := "[image]"
			if n > 1 {
				tag = fmt.Sprintf("[%d images]", n)
			}
			if text == "" {
				text = tag
			} else {
				text += " " + tag
			}
		}
		line += " " + short(text)
	case acp.SessionUpdateAgentMessage:
		line += " " + short(protocol.Text(u.Content.Or(nil)))
	case acp.SessionUpdateAgentThought:
		line += " " + short(protocol.Text(u.Content.Or(nil)))
	case acp.SessionUpdateSessionMessage:
		line += fmt.Sprintf(" %s → %s %s", u.SenderSessionID.Or(""), u.RecipientSessionID.Or(""), short(protocol.Text(u.Content.Or(nil))))
	case acp.SessionUpdateSubagentUpdate:
		line += " " + childSummary(u)
	case acp.SessionUpdateSessionMessageChunk:
		line += fmt.Sprintf(" %q", protocol.Text([]acp.ContentBlock{u.Content}))
	case acp.SessionUpdateUserMessageChunk:
		line += fmt.Sprintf(" %q", protocol.Text([]acp.ContentBlock{u.Content}))
	case acp.SessionUpdateAgentMessageChunk:
		line += fmt.Sprintf(" %q", protocol.Text([]acp.ContentBlock{u.Content}))
	case acp.SessionUpdateAgentThoughtChunk:
		line += fmt.Sprintf(" %q", protocol.Text([]acp.ContentBlock{u.Content}))
	case acp.SessionUpdateToolCallContentChunk:
		line += fmt.Sprintf(" %q", protocol.ToolText([]acp.ToolCallContent{u.Content}))
	case acp.SessionUpdateToolCallUpdate:
		status, _ := u.Status.Get()
		kind, _ := u.Kind.Get()
		line += fmt.Sprintf(" %-11s %s[%s] %s", status, u.Name.Or(""), kind, short(string(u.RawInput)))
		if out := protocol.ToolText(u.Content.Or(nil)); out != "" {
			line += " → " + short(out)
		}
	case acp.SessionUpdateCompactionUpdate:
		status, _ := u.Status.Get()
		line += " " + string(status)
	case acp.SessionUpdateAvailableCommandsUpdate:
		line += fmt.Sprintf(" %d commands", len(u.AvailableCommands))
	case acp.SessionUpdateNotice:
		line += fmt.Sprintf(" [%s] %s: %s", u.Severity, protocol.NoticeCode(u), u.Title)
	}
	fmt.Fprintln(w, line)
}

func childSummary(u acp.SessionUpdateSubagentUpdate) string {
	obj, _, _ := u.Meta.Or(nil).Get[protocol.ACPObject](protocol.ACPObjectKey)
	parts := []string{cmp.Or(obj.Code, string(u.SessionID))}
	if state, ok := u.State.Get(); ok {
		name := state.Tag()
		switch s := state.(type) {
		case acp.StateUpdateRequiresAction:
			name = "waiting"
		case acp.StateUpdateIdle:
			switch s.Value.(type) {
			case acp.IdleStateUpdateEndTurn:
				name = "done"
			case acp.IdleStateUpdateCancelled:
				name = "cancelled"
			case acp.IdleStateUpdateError:
				name = "failed"
			}
		}
		parts = append(parts, T(name))
	}
	if title := u.Title.Or(""); title != "" {
		parts = append(parts, short(title))
	}
	return strings.Join(parts, " ")
}

func tokens(u *acp.Usage) string {
	if u == nil {
		return ""
	}
	var cache uint64
	if u.CachedReadTokens != nil {
		cache = *u.CachedReadTokens
	}
	return fmt.Sprintf(" in=%d out=%d cache=%d", u.InputTokens, u.OutputTokens, cache)
}

func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 80 {
		return string(r[:80]) + "…"
	}
	return s
}

func tryRuntimes() ([]agent.Runtime, error) {
	p, err := paths()
	if err != nil {
		return nil, err
	}
	cfg, err := p.Load()
	if err != nil {
		return nil, err
	}
	return runtime.Build(runtime.Options{
		Runtimes:   cfg.Runtimes,
		BackendURL: cfg.Backend.URL,
	})
}
