package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/austiecodes/solax/internal/locale"
	"github.com/austiecodes/solax/pkg/protocol"
)

func machineCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "machine", Short: T("Machines that run a daemon")}
	cmd.AddCommand(&cobra.Command{
		Use:   "approve <pair-code>",
		Short: T("Approve a pending machine by the code that its daemon printed"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			m, err := c.ApproveMachine(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), m, func(w io.Writer) { fmt.Fprintf(w, T("approved %s (%s)\n"), m.Name, m.ID) })
		},
	}, &cobra.Command{
		Use:   "revoke <machine-id>",
		Short: T("Make the token of a machine invalid"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			return c.RevokeMachine(cmd.Context(), args[0])
		},
	}, &cobra.Command{
		Use:   "list",
		Short: T("List machines"),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			ms, err := c.Machines(cmd.Context())
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), ms, func(w io.Writer) {
				tw := table(w)
				fmt.Fprintln(tw, T("ID\tNAME\tSTATE\tONLINE\tRUNTIMES"))
				for _, m := range ms {
					var found []string
					for _, d := range m.Runtimes {
						if d.OK {
							found = append(found, string(d.Kind)+" "+d.Version)
						}
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", m.ID, m.Name, T(string(m.State)), locale.Bool(m.Online), strings.Join(found, ", "))
				}
				tw.Flush()
			})
		},
	}, machineModelsCmd(g))
	return cmd
}

type machineRuntimeModels struct {
	MachineID string               `json:"machine_id"`
	Machine   string               `json:"machine"`
	Runtime   protocol.Kind        `json:"runtime"`
	Models    []protocol.ModelInfo `json:"models"`
}

func machineModelsCmd(g *globals) *cobra.Command {
	var runtimeFilter string
	cmd := &cobra.Command{
		Use:   "models [machine]",
		Short: T("List models discovered on machines"),
		Example: `  solax machine models
  solax machine models mac --runtime agy`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			runtimeFilter = strings.TrimSpace(runtimeFilter)
			if cmd.Flags().Changed("runtime") && runtimeFilter == "" {
				return errors.New(T("--runtime requires a runtime name"))
			}
			c, err := g.client()
			if err != nil {
				return err
			}
			ms, err := c.Machines(cmd.Context())
			if err != nil {
				return err
			}
			var machineRef string
			if len(args) == 1 {
				machineRef = strings.TrimSpace(args[0])
			}
			if machineRef != "" {
				filtered := make([]protocol.Machine, 0, len(ms))
				for _, m := range ms {
					if m.ID == machineRef || m.Name == machineRef {
						filtered = append(filtered, m)
					}
				}
				if len(filtered) == 0 {
					return fmt.Errorf(T("machine %q was not found"), machineRef)
				}
				ms = filtered
			}
			entries := make([]machineRuntimeModels, 0)
			for _, m := range ms {
				for _, rt := range m.Runtimes {
					if runtimeFilter != "" && rt.Kind != protocol.Kind(runtimeFilter) {
						continue
					}
					if len(rt.Models) == 0 {
						continue
					}
					entries = append(entries, machineRuntimeModels{
						MachineID: m.ID,
						Machine:   m.Name,
						Runtime:   rt.Kind,
						Models:    rt.Models,
					})
				}
			}
			return g.print(cmd.OutOrStdout(), entries, func(w io.Writer) {
				tw := table(w)
				fmt.Fprintln(tw, T("MACHINE\tRUNTIME\tMODEL\tNAME\tEFFORTS\tDEFAULT"))
				for _, e := range entries {
					machineLabel := cmp.Or(e.Machine, e.MachineID)
					for _, mi := range e.Models {
						defMark := ""
						if mi.Default {
							defMark = "*"
						}
						fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
							machineLabel, e.Runtime, mi.ID, orDash(mi.Name), formatModelEfforts(e.Runtime, mi), defMark)
					}
				}
				tw.Flush()
			})
		},
	}
	cmd.Flags().StringVar(&runtimeFilter, "runtime", "", T("filter by runtime name"))
	return cmd
}

func formatModelEfforts(kind protocol.Kind, m protocol.ModelInfo) string {
	if m.NoEffort {
		return "-"
	}
	levels := protocol.OrderEfforts(m.Efforts)
	if len(levels) == 0 {
		levels = kind.EffortLevels()
	}
	if len(levels) == 0 {
		return "-"
	}
	def := strings.TrimSpace(m.DefaultEffort)
	out := make([]string, len(levels))
	for i, lv := range levels {
		if def != "" && lv == def {
			out[i] = lv + "*"
		} else {
			out[i] = lv
		}
	}
	return strings.Join(out, ", ")
}

func recallCmd(g *globals) *cobra.Command {
	kinds := []string{"bot", "machine", "project"}
	cmd := &cobra.Command{
		Use:     "recall",
		Short:   T("Show an object and related IDs. Select one object type."),
		Example: "  solax recall --bot bot_123",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var kind, id string
			for _, k := range kinds {
				if f := cmd.Flags().Lookup(k); f.Changed {
					kind, id = k, strings.TrimSpace(f.Value.String())
					break
				}
			}
			if id == "" {
				return errors.New(T("an object ID is required"))
			}
			c, err := g.client()
			if err != nil {
				return err
			}
			o, err := c.Recall(cmd.Context(), kind, id)
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), o, func(w io.Writer) {
				fmt.Fprintf(w, "%s (%s)\n%s\n", o.ID, o.Type, o.Summary)
				for rel, id := range o.Links {
					fmt.Fprintf(w, "  %s: %s\n", rel, id)
				}
			})
		},
	}
	for _, kind := range kinds {
		cmd.Flags().String(kind, "", T(kind+" ID"))
	}
	cmd.MarkFlagsOneRequired(kinds...)
	cmd.MarkFlagsMutuallyExclusive(kinds...)
	return cmd
}
