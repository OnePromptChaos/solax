package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/austiecodes/solax/pkg/protocol"
)

func workflowCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "workflow", Short: T("Run TypeScript workflows that start and combine tasks on the server")}
	cmd.AddCommand(workflowRunCmd(g), workflowApproveCmd(g), workflowSaveCmd(g), workflowListCmd(g), workflowCancelCmd(g), workflowAnswerCmd(g))
	return cmd
}

func workflowRunCmd(g *globals) *cobra.Command {
	var name, args, resume string
	var preview bool
	cmd := &cobra.Command{
		Use:   "run [file]",
		Short: T("Start a workflow script; it runs on the server and the result comes back later"),
		Long: T(`Start a workflow: a TypeScript file that exports
"async function run(wf, args)". "-" reads the script from stdin. The
command prints the workflow ID and returns at once; the server runs the
script and reports when it ends.

--name runs a saved workflow instead of a file. --resume starts a new run
that reuses matching successful task and reply results. It asks questions
again. Without a file or --name, it runs the script of the earlier
run again; without --args, it uses the args of the earlier run.`),
		Example: `  solax workflow run review.ts --args '{"pkg":"internal/auth"}'
  solax workflow run - <<'EOF'
  export async function run(wf) { return (await wf.task("coder", "fix the build")).result; }
  EOF
  solax workflow run --name fix-until-pass --args '{"goal":"add tests"}'
  solax workflow run --resume wfl_01J...
  solax workflow run --resume wfl_01J... review.ts`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, a []string) error {
			r := protocol.StartWorkflowRequest{Name: name, Resume: resume, Preview: preview}
			switch {
			case name != "" && len(a) > 0:
				return errors.New(T("give a file or --name, not both"))
			case name == "" && len(a) == 0 && resume == "":
				return errors.New(T("give a script file (\"-\": stdin), --name or --resume"))
			case len(a) > 0:
				src, err := readSource(cmd, a[0])
				if err != nil {
					return err
				}
				r.Source = src
			}
			if args != "" {
				if !json.Valid([]byte(args)) {
					return errors.New(T("--args is not valid JSON"))
				}
				r.Args = json.RawMessage(args)
			}
			c, err := g.client()
			if err != nil {
				return err
			}
			w, err := c.StartWorkflow(cmd.Context(), r)
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), w, func(w2 io.Writer) {
				if w.State == protocol.WorkflowPending {
					fmt.Fprintf(w2, T("workflow %s is waiting for approval (%s). The user can review its blueprint in the desktop app; do not wait for it.\n"), w.ID, w.Title)
					return
				}
				fmt.Fprintf(w2, T("workflow %s started (%s). Do not wait for it: the result comes back when it ends.\n"), w.ID, w.Title)
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", T("run the saved workflow with this name"))
	f.StringVar(&args, "args", "", T("the args of run(wf, args), as JSON"))
	f.StringVar(&resume, "resume", "", T("reuse successful task and reply results from this workflow ID"))
	f.BoolVar(&preview, "preview", false, T("create in pending state for visual review before running"))
	return cmd
}

func workflowApproveCmd(g *globals) *cobra.Command {
	var args string
	cmd := &cobra.Command{
		Use:   "approve <workflow>",
		Short: T("Approve and launch a pending workflow"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, a []string) error {
			var r protocol.ApproveWorkflowRequest
			if args != "" {
				if !json.Valid([]byte(args)) {
					return errors.New(T("--args is not valid JSON"))
				}
				r.Args = json.RawMessage(args)
			}
			c, err := g.client()
			if err != nil {
				return err
			}
			w, err := c.ApproveWorkflow(cmd.Context(), a[0], r)
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), w, func(w2 io.Writer) {
				fmt.Fprintf(w2, T("workflow %s started (%s).\n"), w.ID, w.Title)
			})
		},
	}
	cmd.Flags().StringVar(&args, "args", "", T("optional JSON args to override the pending run arguments"))
	return cmd
}

func workflowSaveCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "save <file>",
		Short: T("Keep a workflow script under its meta.name, to run again with --name"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, a []string) error {
			src, err := readSource(cmd, a[0])
			if err != nil {
				return err
			}
			c, err := g.client()
			if err != nil {
				return err
			}
			sw, err := c.SaveWorkflow(cmd.Context(), src)
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), sw, func(w io.Writer) {
				fmt.Fprintf(w, T("saved workflow %s.\n"), sw.Name)
			})
		},
	}
}

func workflowListCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "list [name | workflow]",
		Short: T("List saved workflows and recent runs, or show one of them"),
		Long: T(`With no argument, list the saved workflows and the recent runs. With a
workflow ID (wfl_...), show that run: its state, steps, log and result.
With a name, show that saved workflow: its description, source and runs.`),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, a []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(a) == 0 {
				l, err := c.Workflows(cmd.Context())
				if err != nil {
					return err
				}
				return g.print(out, l, func(w io.Writer) { printWorkflowList(w, l) })
			}
			item, err := c.Workflow(cmd.Context(), a[0])
			if err != nil {
				return err
			}
			return g.print(out, item, func(w io.Writer) {
				if item.Run != nil {
					printRun(w, *item.Run)
				} else if item.Saved != nil {
					printSaved(w, *item.Saved, item.Runs)
				}
			})
		},
	}
}

func workflowCancelCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "cancel <workflow>",
		Short: T("Stop a workflow and its active tasks"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, a []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			w, err := c.CancelWorkflow(cmd.Context(), a[0])
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), w, func(w2 io.Writer) {
				fmt.Fprintf(w2, T("workflow %s is %s.\n"), w.ID, T(string(w.State)))
			})
		},
	}
}

func workflowAnswerCmd(g *globals) *cobra.Command {
	var answer protocol.AnswerRequest
	cmd := &cobra.Command{
		Use:     "answer <workflow> --step <key> [choice]",
		Short:   T("Answer a workflow question by step key"),
		Example: "  solax workflow answer wfl_01J... --step ask_abc_1 yes --text 'After lunch'\n  solax workflow answer wfl_01J... --step ask_def_1 --text 'Run the unit tests'",
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, a []string) error {
			if len(a) == 2 {
				answer.Choice = a[1]
			}
			c, err := g.client()
			if err != nil {
				return err
			}
			w, err := c.AnswerWorkflow(cmd.Context(), a[0], answer)
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), w, func(w2 io.Writer) {
				fmt.Fprintf(w2, T("answered step %s of workflow %s\n"), answer.StepKey, w.ID)
			})
		},
	}
	cmd.Flags().StringVar(&answer.StepKey, "step", "", T("question key from workflow list"))
	cmd.Flags().StringVar(&answer.Text, "text", "", T("free-text answer or note for the selected choice"))
	_ = cmd.MarkFlagRequired("step")
	return cmd
}

func readSource(cmd *cobra.Command, path string) (string, error) {
	var (
		b   []byte
		err error
	)
	if path == "-" {
		b, err = io.ReadAll(cmd.InOrStdin())
	} else {
		b, err = os.ReadFile(path)
	}
	return string(b), err
}

func printWorkflowList(w io.Writer, l protocol.WorkflowList) {
	fmt.Fprintln(w, T("Saved workflows:"))
	if len(l.Saved) == 0 {
		fmt.Fprintln(w, T("  (none)"))
	} else {
		tw := table(w)
		fmt.Fprintln(tw, T("NAME\tDESCRIPTION"))
		for _, s := range l.Saved {
			fmt.Fprintf(tw, "%s\t%s\n", s.Name, s.Description)
		}
		tw.Flush()
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, T("Recent runs:"))
	if len(l.Runs) == 0 {
		fmt.Fprintln(w, T("  (none)"))
		return
	}
	tw := table(w)
	fmt.Fprintln(tw, T("ID\tSTATE\tAGE\tTITLE"))
	for _, r := range l.Runs {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.ID, T(string(r.State)), age(r.CreatedAt), r.Title)
	}
	tw.Flush()
}

func printRun(w io.Writer, r protocol.Workflow) {
	fmt.Fprintf(w, T("workflow %s (%s): %s\n"), r.ID, r.Title, T(string(r.State)))
	if r.ResumeFrom != "" {
		fmt.Fprintf(w, T("resumes: %s\n"), r.ResumeFrom)
	}
	printPhases(w, r.Meta.Phases)
	if len(r.Steps) > 0 {
		fmt.Fprintln(w)
		tw := table(w)
		fmt.Fprintln(tw, T("STEP\tKIND\tSTATE\tPHASE\tROUND\tTARGET"))
		for _, s := range r.Steps {
			target := s.Target
			key := cmp.Or(s.Label, s.Key)
			if q := s.Question; q != nil {
				key, target = s.Key, q.Prompt
				if len(q.Options) > 0 {
					target += " [" + strings.Join(q.Options, " | ") + "]"
				}
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", key, s.Kind, T(string(s.State)), s.Phase, roundText(s), target)
		}
		tw.Flush()
	}
	if r.Logs != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, T("log:"))
		for _, line := range strings.Split(r.Logs, "\n") {
			fmt.Fprintln(w, "  "+line)
		}
	}
	if r.Error != "" {
		fmt.Fprintln(w)
		fmt.Fprintf(w, T("error: %s\n"), r.Error)
	}
	if len(r.Result) > 0 && string(r.Result) != "null" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, T("result:"))
		fmt.Fprintln(w, resultText(r.Result))
	}
}

func printPhases(w io.Writer, phases []protocol.WorkflowPhase) {
	for _, p := range phases {
		fmt.Fprintf(w, T("phase: %s %s\n"), p.Title, p.Detail)
	}
}

func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

func printSaved(w io.Writer, s protocol.SavedWorkflow, runs []protocol.Workflow) {
	fmt.Fprintf(w, T("saved workflow %s: %s\n"), s.Name, s.Description)
	if s.Meta.WhenToUse != "" {
		fmt.Fprintf(w, T("when to use: %s\n"), s.Meta.WhenToUse)
	}
	printPhases(w, s.Meta.Phases)
	if len(runs) > 0 {
		fmt.Fprintln(w)
		tw := table(w)
		fmt.Fprintln(tw, T("ID\tSTATE\tAGE\tTITLE"))
		for _, r := range runs {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.ID, T(string(r.State)), age(r.CreatedAt), r.Title)
		}
		tw.Flush()
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, T("source:"))
	fmt.Fprintln(w, s.Source)
}

func roundText(s protocol.WorkflowStep) string {
	switch {
	case s.Loop == "":
		return ""
	case s.MaxRounds > 0:
		return fmt.Sprintf("%s %d/%d", s.Loop, s.Round, s.MaxRounds)
	}
	return fmt.Sprintf("%s %d", s.Loop, s.Round)
}
