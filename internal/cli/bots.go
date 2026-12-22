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
	"github.com/austiecodes/solax/pkg/protocol"
)

func botCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "bot", Short: T("Manage bots on your machines")}
	cmd.AddCommand(botListCmd(g), botAddCmd(g), botEditCmd(g), &cobra.Command{
		Use:   "rm <bot>",
		Short: T("Remove a bot and keep its tasks"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			return c.DeleteBot(cmd.Context(), args[0])
		},
	})
	return cmd
}

func botListCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: T("List bots with their machine, runtime and description"),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			bots, err := c.Bots(cmd.Context())
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), bots, func(w io.Writer) {
				tw := table(w)
				fmt.Fprintln(tw, T("NAME\tMACHINE\tID\tRUNTIME\tONLINE\tMAX\tDESCRIPTION"))
				for _, bot := range bots {
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n", bot.Name, bot.Machine, bot.ID, bot.Runtime, locale.Bool(bot.Online), bot.MaxConcurrent, bot.Description)
				}
				tw.Flush()
			})
		},
	}
}

func botAddCmd(g *globals) *cobra.Command {
	var r protocol.CreateBotRequest
	var runtime string
	var instr instructionsFlags
	var opts optionsFlags
	cmd := &cobra.Command{
		Use:     "add <name>",
		Aliases: []string{"create"},
		Short:   T("Set up a bot on a machine"),
		Example: `  solax bot add reviewer --machine mac --runtime claude \
      --desc "Reviews Go code and finds bugs" --instructions-file review.md
  solax bot add planner --machine mac --runtime pi
  solax bot add coder --machine dev --runtime codex --option sandbox=workspace-write`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if r.MaxConcurrent <= 0 {
				return errors.New(T("--max-concurrent must be a positive number"))
			}
			r.Name, r.Runtime = args[0], normalizeRuntime(runtime)
			if r.Runtime == "" {
				return errors.New(T("--runtime requires a runtime name"))
			}
			c, err := g.client()
			if err != nil {
				return err
			}
			if r.Instructions, _, err = instr.read(cmd); err != nil {
				return err
			}
			r.Options = opts.get()
			if r.Machine == "" {
				r.Machine = localMachine()
			}
			bot, err := c.CreateBot(cmd.Context(), r)
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), bot, func(w io.Writer) {
				fmt.Fprintf(w, T("bot %s on %s (%s)\n"), bot.Name, bot.Machine, bot.Runtime)
				if !bot.Online {
					fmt.Fprintf(w, T("note: the machine is offline or has no working %s CLI yet\n"), bot.Runtime)
				}
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&r.Machine, "machine", "", T("machine ID or name (default: this machine)"))
	f.StringVar(&runtime, "runtime", "", T("coding runtime (claude, codex, pi, agy, or a custom fork)"))
	f.StringVar(&r.Description, "desc", "", T("what this bot does"))
	f.StringVar(&r.Model, "model", "", T("model (default: the CLI default)"))
	f.StringVar(&r.Effort, "effort", "", T("reasoning effort (default: the CLI default)"))
	f.IntVar(&r.MaxConcurrent, "max-concurrent", 4, T("maximum concurrent sessions for this bot"))
	instr.add(cmd)
	opts.add(cmd)
	_ = cmd.MarkFlagRequired("runtime")
	return cmd
}

func botEditCmd(g *globals) *cobra.Command {
	var desc, model, effort string
	var maxConcurrent int
	var instr instructionsFlags
	var opts optionsFlags
	cmd := &cobra.Command{
		Use:     "edit <bot>",
		Aliases: []string{"update"},
		Short:   T("Change the settings of a bot"),
		Example: `  solax bot edit reviewer --instructions-file review.md
  solax bot edit reviewer --instructions ""   # remove the instructions`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			var r protocol.UpdateBotRequest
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
					return errors.New(T("--max-concurrent must be a positive number"))
				}
				r.MaxConcurrent = &maxConcurrent
			}
			bot, err := c.UpdateBot(cmd.Context(), args[0], r)
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), bot, func(w io.Writer) { fmt.Fprintf(w, T("updated %s\n"), bot.Name) })
		},
	}
	f := cmd.Flags()
	f.StringVar(&desc, "desc", "", T("new description"))
	f.StringVar(&model, "model", "", T("new model"))
	f.StringVar(&effort, "effort", "", T("new reasoning effort (empty resets to default)"))
	f.IntVar(&maxConcurrent, "max-concurrent", 0, T("new maximum concurrent sessions"))
	instr.add(cmd)
	opts.add(cmd)
	return cmd
}

type optionsFlags struct{ m map[string]any }

func (fl *optionsFlags) add(cmd *cobra.Command) {
	cmd.Flags().Var(fl, "option", T("runtime option in KEY=VALUE format (repeatable). On edit, these options replace all previous options"))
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
	f.StringVar(&fl.text, "instructions", "", T("bot instructions to append to the Solax role prompt"))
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

func normalizeRuntime(raw string) protocol.Kind {
	s := strings.TrimSpace(raw)
	if strings.EqualFold(s, "antigravity") {
		return protocol.KindAgy
	}
	return protocol.Kind(s)
}
