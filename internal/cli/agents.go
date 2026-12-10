package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/austiecodes/solax/internal/locale"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

func agentCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "agent", Short: T("Coding agents on your machines: set up, list, change")}
	cmd.AddCommand(agentListCmd(g), agentAddCmd(g), agentEditCmd(g), &cobra.Command{
		Use:   "rm <agent>",
		Short: T("Remove an agent (its tasks stay)"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			return c.DeleteAgent(cmd.Context(), args[0])
		},
	})
	return cmd
}

func agentListCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: T("List agents with their machine, runtime and description"),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			as, err := c.Agents(cmd.Context())
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), as, func(w io.Writer) {
				tw := table(w)
				fmt.Fprintln(tw, T("NAME\tMACHINE\tRUNTIME\tONLINE\tMAX\tDESCRIPTION"))
				for _, a := range as {
					name := a.Name
					if a.Role == "super" {
						name += T(" (super)")
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\n", name, a.Machine, a.Runtime, locale.Bool(a.Online), a.MaxConcurrent, a.Description)
				}
				tw.Flush()
			})
		},
	}
}

func agentAddCmd(g *globals) *cobra.Command {
	var r protocol.CreateAgentRequest
	var runtime string
	var instr instructionsFlags
	var opts optionsFlags
	cmd := &cobra.Command{
		Use:     "add <name>",
		Aliases: []string{"create"},
		Short:   T("Set up an agent on a machine"),
		Example: `  solax agent add reviewer --machine mac --runtime claude \
      --desc "Reviews Go code and finds bugs" --instructions-file review.md
  solax agent add router --machine mac --runtime pi --super
  solax agent add coder --machine dev --runtime codex --option sandbox=danger-full-access`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if r.MaxConcurrent <= 0 {
				return errors.New(T("--max-concurrent: want a positive number"))
			}
			c, err := g.client()
			if err != nil {
				return err
			}
			r.Name, r.Runtime = args[0], normalizeRuntime(runtime)
			if r.Instructions, _, err = instr.read(cmd); err != nil {
				return err
			}
			r.Options = opts.get()
			if r.Machine == "" {
				r.Machine = localMachine()
			}
			a, err := c.CreateAgent(cmd.Context(), r)
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), a, func(w io.Writer) {
				fmt.Fprintf(w, T("agent %s on %s (%s)\n"), a.Name, a.Machine, a.Runtime)
				if !a.Online {
					fmt.Fprintf(w, T("note: the machine is offline or has no working %s CLI yet\n"), a.Runtime)
				}
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&r.Machine, "machine", "", T("machine ID or name (default: this machine)"))
	f.StringVar(&runtime, "runtime", "", T("claude, codex, pi, agy, or a fork of Claude Code that the machine reports"))
	f.StringVar(&r.Description, "desc", "", T("what this agent is good at; the Super Agent routes by it"))
	f.StringVar(&r.Model, "model", "", T("model (default: the CLI default)"))
	f.StringVar(&r.Effort, "effort", "", T("reasoning effort (default: the CLI default)"))
	f.IntVar(&r.MaxConcurrent, "max-concurrent", 4, T("maximum concurrent sessions of this agent"))
	f.BoolVar(&r.Super, "super", false, T("make this agent the Super Agent (the router)"))
	instr.add(cmd)
	opts.add(cmd)
	_ = cmd.MarkFlagRequired("runtime")
	return cmd
}

func agentEditCmd(g *globals) *cobra.Command {
	var desc, model, effort string
	var maxConcurrent int
	var super bool
	var instr instructionsFlags
	var opts optionsFlags
	cmd := &cobra.Command{
		Use:     "edit <agent>",
		Aliases: []string{"update"},
		Short:   T("Change the description, instructions, model or role of an agent"),
		Example: `  solax agent edit reviewer --instructions-file review.md
  solax agent edit reviewer --instructions ""   # remove the instructions`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			var r protocol.UpdateAgentRequest
			f := cmd.Flags()
			if f.Changed("desc") {
				r.Description = &desc
			}
			if text, ok, err := instr.read(cmd); err != nil {
				return err
			} else if ok {
				r.Instructions = &text
			}
			if f.Changed("model") {
				r.Model = &model
			}
			if f.Changed("effort") {
				r.Effort = &effort
			}
			if f.Changed("option") {
				r.Options = opts.get()
			}
			if f.Changed("max-concurrent") {
				if maxConcurrent <= 0 {
					return errors.New(T("--max-concurrent: want a positive number"))
				}
				r.MaxConcurrent = &maxConcurrent
			}
			if f.Changed("super") {
				r.Super = &super
			}
			a, err := c.UpdateAgent(cmd.Context(), args[0], r)
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), a, func(w io.Writer) { fmt.Fprintf(w, T("updated %s\n"), a.Name) })
		},
	}
	f := cmd.Flags()
	f.StringVar(&desc, "desc", "", T("new description"))
	f.StringVar(&model, "model", "", T("new model"))
	f.StringVar(&effort, "effort", "", T("new reasoning effort (empty resets to default)"))
	f.IntVar(&maxConcurrent, "max-concurrent", 0, T("new maximum concurrent sessions"))
	f.BoolVar(&super, "super", false, T("make it the Super Agent (--super=false to undo)"))
	instr.add(cmd)
	opts.add(cmd)
	return cmd
}

type optionsFlags struct{ m map[string]any }

func (fl *optionsFlags) add(cmd *cobra.Command) {
	cmd.Flags().Var(fl, "option", T("option of the agent runtime, KEY=VALUE (repeatable), for example sandbox=danger-full-access; on edit it replaces all the options"))
}

func (fl *optionsFlags) get() map[string]any {
	if len(fl.m) == 0 {
		return nil
	}
	return fl.m
}

func (fl *optionsFlags) String() string {
	if fl.m == nil {
		return ""
	}
	b, _ := json.Marshal(fl.m)
	return string(b)
}

func (fl *optionsFlags) Set(s string) error {
	k, v, ok := strings.Cut(s, "=")
	if !ok || strings.TrimSpace(k) == "" {
		return fmt.Errorf(T("--option wants KEY=VALUE, got %q"), s)
	}
	var val any = v
	if json.Valid([]byte(v)) {
		var j any
		if err := json.Unmarshal([]byte(v), &j); err != nil {
			return fmt.Errorf(T("--option %s: %w"), k, err)
		}
		val = j
	}
	if fl.m == nil {
		fl.m = map[string]any{}
	}
	fl.m[k] = val
	return nil
}

func (fl *optionsFlags) Type() string { return "KEY=VALUE" }

type instructionsFlags struct{ text, file string }

func (fl *instructionsFlags) add(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringVar(&fl.text, "instructions", "", T("instructions of the agent: its system prompt, after the Solax role prompt"))
	f.StringVar(&fl.file, "instructions-file", "", T(`read the instructions from a file ("-": stdin)`))
	cmd.MarkFlagsMutuallyExclusive("instructions", "instructions-file")
}

func (fl *instructionsFlags) read(cmd *cobra.Command) (string, bool, error) {
	f := cmd.Flags()
	switch {
	case f.Changed("instructions"):
		return fl.text, true, nil
	case !f.Changed("instructions-file"):
		return "", false, nil
	}
	var (
		b   []byte
		err error
	)
	if fl.file == "-" {
		b, err = io.ReadAll(cmd.InOrStdin())
	} else {
		b, err = os.ReadFile(fl.file)
	}
	if err != nil {
		return "", false, err
	}
	return string(b), true, nil
}

func localMachine() string {
	p, err := paths()
	if err != nil {
		return ""
	}
	creds, err := p.LoadCredentials()
	if err != nil {
		return ""
	}
	return creds.MachineID
}

func expandDir(d string) string {
	if d == "" || strings.HasPrefix(d, "~") || filepath.IsAbs(d) {
		return d
	}
	if wd, err := os.Getwd(); err == nil {
		return filepath.Join(wd, d)
	}
	return d
}

func normalizeRuntime(raw string) ir.Kind {
	s := strings.TrimSpace(raw)
	if strings.EqualFold(s, "antigravity") {
		return ir.KindAgy
	}
	return ir.Kind(s)
}
