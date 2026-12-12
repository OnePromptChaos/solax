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

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/runtime"
	"github.com/austiecodes/solax/pkg/protocol"
)

func tryCmd(g *globals) *cobra.Command {
	var (
		dir, model, instructions string
		follow                   []string
		raw                      bool
	)
	cmd := &cobra.Command{
		Use:   "try <pi|codex|claude|agy> <prompt>",
		Short: T("Run one local agent session and print its unified events"),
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
			drv, err := agent.Find(ds, normalizeRuntime(args[0]))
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
				Dir:       dir, Model: model, Instructions: instructions,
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
					if e.Type() != protocol.TurnCompleted {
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
	f.StringVar(&dir, "dir", "", T("working folder of the agent (default: current folder)"))
	f.StringVar(&model, "model", "", T("model of the agent"))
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
	if e.Type() == protocol.ItemDelta && !deltas {
		return
	}
	if asJSON {
		b, _ := json.Marshal(e)
		fmt.Fprintln(w, string(b))
		return
	}
	line := fmt.Sprintf("%4d %-16s", e.Seq, e.Type())
	session, turn, item, notice, usage := e.Session(), e.Turn(), e.Item(), e.Notice(), e.Usage()
	switch {
	case session != nil:
		line += fmt.Sprintf(" %s %s model=%s", session.Ref.Kind, session.Ref.NativeID, session.Model)
		if session.ExitCode != nil {
			line += fmt.Sprintf(" exit=%d %s", *session.ExitCode, session.Reason)
		}
	case turn != nil:
		line += fmt.Sprintf(" %s%s", turn.Cause, turn.Status)
		if turn.Error != nil {
			line += ": " + turn.Error.Message
		}
	case item != nil:
		line += fmt.Sprintf(" %-13s %-11s", item.Kind, item.Status)
		if t := item.Tool; t != nil {
			line += fmt.Sprintf(" %s[%s] %s", t.Name, t.Class, short(string(t.Input)))
			if t.Output != "" {
				line += " → " + short(t.Output)
			}
		} else {
			line += " " + short(item.Text)
		}
	case e.Type() == protocol.ItemDelta:
		if delta, ok := e.TextDelta(); ok {
			line += fmt.Sprintf(" %s %q", delta.Kind, delta.Text)
		}
	case usage != nil:
		line += fmt.Sprintf(" in=%d out=%d cache=%d $%.4f", usage.Input, usage.Output, usage.CacheRead, usage.CostUSD)
	case notice != nil:
		line += fmt.Sprintf(" [%s] %s: %s", notice.Level, notice.Code, notice.Message)
	}
	fmt.Fprintln(w, line)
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
	return runtime.All("", cfg.Runtimes.ClaudeCompatible...)
}
