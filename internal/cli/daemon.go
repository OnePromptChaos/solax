package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/daemon"
	"github.com/austiecodes/solax/internal/localconfig"
	"github.com/austiecodes/solax/internal/locale"
	"github.com/austiecodes/solax/internal/svc"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func daemonCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "daemon", Short: T("Control the daemon of this machine")}
	cmd.AddCommand(
		daemonRunCmd(),
		daemonStartCmd(g),
		daemonStopCmd(),
		daemonRestartCmd(g),
		daemonCtlCmd("reload", T("Reload config.toml and probe the agent CLIs again"), func(ctx context.Context, c *daemon.Client, _ io.Writer) error {
			return c.Reload(ctx)
		}),
		daemonStatusCmd(g),
		daemonLogsCmd(),
	)
	return cmd
}

func daemonRunCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "run",
		Short: T("Run the daemon in the foreground"),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := paths()
			if err != nil {
				return err
			}
			lock, err := svc.Acquire("daemon", p.PID())
			if err != nil {
				return err
			}
			defer lock.Release()
			log := slog.New(slog.NewTextHandler(os.Stderr, nil))
			d, err := daemon.New(p, log)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return d.Run(ctx)
		},
	}
}

func daemonStartCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "start",
		Short: T("Set up this machine on first use, and start the daemon in the background"),
		Long: T(`On first use, start generates the machine token on this machine and
sends only its hash to the server:

  - With a client token on this machine, the machine is approved at once.
  - Without one, the machine enrolls as pending and start prints a pairing
    code. Approve it from any client: solax machine approve <code>.`),
		RunE: func(cmd *cobra.Command, args []string) error { return startDaemonCmd(cmd, g) },
	}
}

func startDaemonCmd(cmd *cobra.Command, g *globals) error {
	p, err := paths()
	if err != nil {
		return err
	}
	pid, err := startDaemon(cmd, g, p)
	if err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), T("daemon started (pid %d), log: %s\n"), pid, p.Log())
	return nil
}

func startDaemon(cmd *cobra.Command, g *globals, p localconfig.Paths) (pid int, err error) {
	cfg, err := p.LoadEffective()
	if err != nil {
		return 0, err
	}
	if s := cmp.Or(g.server, os.Getenv(EnvServer)); s != "" {
		cfg.Backend.URL = strings.TrimRight(s, "/")
		if _, err := saveBackend(p, cfg.Backend.URL, "", false); err != nil {
			return 0, err
		}
	}
	if err := cfg.Validate(); err != nil {
		if errors.Is(err, localconfig.ErrNoBackend) {
			return 0, errors.New(T(`no backend: run "solax set backend --url URL"`))
		}
		return 0, err
	}
	creds, err := p.LoadCredentials()
	if err != nil {
		return 0, err
	}
	if creds.MachineID == "" {
		if err := setupMachine(cmd, g, p, cfg, &creds); err != nil {
			return 0, fmt.Errorf(T("set up machine: %w"), err)
		}
	}
	return daemonService(p).Start(cmd.Context())
}

func daemonService(p localconfig.Paths) svc.Service {
	ctl := daemon.NewClient(p.Socket())
	return svc.Service{
		Name:    "daemon",
		PIDFile: p.PID(),
		LogFile: p.Log(),
		Args:    []string{"daemon", "run"},
		Ready: func(ctx context.Context) error {
			_, err := ctl.Status(ctx)
			return err
		},
	}
}

func daemonStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: T("Stop the daemon and wait until it ends"),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := paths()
			if err != nil {
				return err
			}
			if err := daemonService(p).Stop(cmd.Context()); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), T("daemon stopped"))
			return nil
		},
	}
}

func daemonRestartCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "restart",
		Short: T("Stop the daemon if it runs, then start it"),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := paths()
			if err != nil {
				return err
			}
			if err := daemonService(p).Stop(cmd.Context()); err != nil && !errors.Is(err, svc.ErrNotRunning) {
				return err
			}
			return startDaemonCmd(cmd, g)
		},
	}
}

func setupMachine(cmd *cobra.Command, g *globals, p localconfig.Paths, cfg localconfig.Config, creds *localconfig.Credentials) error {
	if creds.MachineToken == "" {
		t, err := auth.NewToken(auth.PrefixMachine)
		if err != nil {
			return err
		}
		creds.MachineToken = t
		if err := p.SaveCredentials(*creds); err != nil {
			return err
		}
	}
	req := protocol.MachineEnrollment{Name: cfg.Machine.Name, TokenHash: auth.Hash(creds.MachineToken)}

	var (
		res protocol.MachineEnrolled
		err error
	)
	if c, cerr := g.client(); cerr == nil {
		res, err = c.RegisterMachine(cmd.Context(), req)
	} else {
		res, err = client.New(cfg.Backend.URL, "").EnrollMachine(cmd.Context(), req)
	}
	if err != nil {
		return err
	}
	creds.MachineID = res.MachineID
	if err := p.SaveCredentials(*creds); err != nil {
		return err
	}
	if res.State == protocol.MachinePending {
		fmt.Fprintf(cmd.OutOrStdout(), T("machine %s waits for approval. From any client run:\n  solax machine approve %s\n(valid until %s)\n"),
			res.MachineID, res.PairCode, res.PairUntil.Format("2006-01-02 15:04"))
	}
	return nil
}

func daemonStatusCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: T("Show the daemon status"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireDaemon(); err != nil {
				return err
			}
			c, err := ctlClient()
			if err != nil {
				return err
			}
			st, err := c.Status(cmd.Context())
			if err != nil {
				return err
			}
			return g.print(cmd.OutOrStdout(), st, func(w io.Writer) {
				fmt.Fprintf(w, T("pid %d, version %s\n"), st.PID, st.Version)
				fmt.Fprintf(w, T("machine %s, backend %s, connected: %s\n"), st.Machine, st.Backend, locale.Bool(st.Connected))
				fmt.Fprintf(w, T("sessions %d\n"), len(st.Sessions))
				for id, state := range st.Sessions {
					fmt.Fprintf(w, "  %s  %s\n", id, T(string(state)))
				}
			})
		},
	}
}

func daemonLogsCmd() *cobra.Command {
	var follow bool
	cmd := &cobra.Command{
		Use:   "logs",
		Short: T("Show the daemon log"),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := paths()
			if err != nil {
				return err
			}
			return svc.Tail(cmd.Context(), p.Log(), cmd.OutOrStdout(), follow)
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, T("follow the log"))
	return cmd
}

func daemonCtlCmd(use, short string, fn func(context.Context, *daemon.Client, io.Writer) error) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireDaemon(); err != nil {
				return err
			}
			c, err := ctlClient()
			if err != nil {
				return err
			}
			return fn(cmd.Context(), c, cmd.OutOrStdout())
		},
	}
}

func requireDaemon() error {
	p, err := paths()
	if err != nil {
		return err
	}
	if _, ok, err := svc.Running(p.PID()); err != nil {
		return err
	} else if !ok {
		return errors.New(T(`daemon is not running: run "solax daemon start"`))
	}
	return nil
}

func ctlClient() (*daemon.Client, error) {
	p, err := paths()
	if err != nil {
		return nil, err
	}
	return daemon.NewClient(p.Socket()), nil
}
