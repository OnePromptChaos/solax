package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/localconfig"
	"github.com/austiecodes/solax/internal/locale"
	"github.com/austiecodes/solax/internal/server"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/svc"
	"github.com/austiecodes/solax/pkg/client"
)

const localClientName = "local-cli"

func setupCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "setup", Short: T("Set up Solax on this machine")}
	cmd.AddCommand(setupLocalCmd(g))
	return cmd
}

func setupLocalCmd(g *globals) *cobra.Command {
	var addr string
	cmd := &cobra.Command{
		Use:   "local",
		Short: T("Run the server and the daemon on this machine"),
		Long: T(`Set up Solax with no other host: the server and the daemon both run on
this machine, as two background processes.

  1. Create the server database, if there is none (~/.solax/server/).
  2. Start the server, if it does not run.
  3. Use it from this CLI: save its URL and a client token.
  4. Start the daemon, if it does not run. The machine is approved at once.

You can run it again at any time. It changes only what is missing.`),
		RunE: func(cmd *cobra.Command, args []string) error {
			return setupLocal(cmd, g, addr)
		},
	}
	cmd.Flags().StringVar(&addr, "addr", addrStart, T("listen address of the server"))
	return cmd
}

func setupLocal(cmd *cobra.Command, g *globals, addr string) error {
	ctx, out := cmd.Context(), cmd.OutOrStdout()
	url, err := localURL(addr)
	if err != nil {
		return err
	}
	p, err := paths()
	if err != nil {
		return err
	}
	f := &serverFlags{}
	f.cfg.DBPath = p.ServerDB()
	if err := f.open(); err != nil {
		return err
	}

	token, err := server.Init(ctx, f.cfg, localClientName)
	fresh := err == nil
	switch {
	case fresh:
		step(out, T("server"), Tf("created %s", f.cfg.DBPath))
	case !errors.Is(err, errs.ErrConflict):
		return err
	}

	pid, err := f.service(addr).Start(ctx)
	var running *svc.RunningError
	switch {
	case err == nil:
		step(out, T("server"), Tf("started on %s (pid %d)", url, pid))
	case errors.As(err, &running):
		if client.New(url, "").Ping(ctx) != nil {
			return fmt.Errorf(T(`the server runs (pid %d), but not on %s: run "solax server stop", or set --addr`), running.PID, url)
		}
		step(out, T("server"), Tf("runs on %s (pid %d)", url, running.PID))
	default:
		return err
	}

	if token == "" {
		if token, err = localToken(ctx, p, f, url); err != nil {
			return err
		}
	}
	old, err := p.Load()
	if err != nil {
		return err
	}
	machineReset, err := saveBackend(p, url, token, fresh)
	if err != nil {
		return err
	}
	if old.Backend.URL != "" && old.Backend.URL != url {
		step(out, T("client"), Tf("uses %s (before: %s)", url, old.Backend.URL))
	} else {
		step(out, T("client"), Tf("uses %s", url))
	}

	d := daemonService(p)
	dpid, ok, err := svc.Running(p.PID())
	if err != nil {
		return err
	}
	if ok && machineReset {
		if err := d.Stop(ctx); err != nil && !errors.Is(err, svc.ErrNotRunning) {
			return err
		}
		ok = false
	}
	if ok {
		step(out, T("daemon"), Tf("runs (pid %d)", dpid))
	} else {
		if dpid, err = startDaemon(cmd, g, p); err != nil {
			return err
		}
		step(out, T("daemon"), Tf("started (pid %d)", dpid))
	}

	fmt.Fprint(out, T(`
Solax runs on this machine. Check the coding runtimes that the daemon
found. Add a project and start a session with the first ready runtime.

  solax machine list
  solax project add demo ~/src/demo
  solax chat --project demo

To reuse settings, you can also add a bot.

  solax bot add reviewer --runtime claude --desc "Reviews code"
  solax chat --project demo --bot reviewer

Stop Solax with "solax daemon stop" and "solax server stop".
`))
	return nil
}

func localToken(ctx context.Context, p localconfig.Paths, f *serverFlags, url string) (string, error) {
	cfg, err := p.Load()
	if err != nil {
		return "", err
	}
	creds, err := p.LoadCredentials()
	if err != nil {
		return "", err
	}
	if cfg.Backend.URL == url && creds.ClientToken != "" {
		err := client.New(url, creds.ClientToken).Ping(ctx)
		var ce *client.Error
		switch {
		case err == nil:
			return creds.ClientToken, nil
		case !errors.As(err, &ce) || (ce.Status != http.StatusUnauthorized && ce.Status != http.StatusForbidden):
			return "", fmt.Errorf(T("check the saved client token: %w"), err)
		}
	}
	if err := f.openDB(ctx); err != nil {
		return "", err
	}
	defer model.Close()
	token, _, err := auth.CreateClient(ctx, "", localClientName)
	return token, err
}

func step(w io.Writer, what, text string) {
	col := 7
	for _, s := range []string{T("server"), T("client"), T("daemon")} {
		col = max(col, locale.Width(s))
	}
	fmt.Fprintf(w, "  %s %s\n", locale.Pad(what, col), text)
}
