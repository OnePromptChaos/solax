package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/austiecodes/solax/internal/agent/runtime"
	"github.com/austiecodes/solax/internal/localconfig"
	"github.com/austiecodes/solax/internal/locale"
	"github.com/austiecodes/solax/pkg/protocol"
)

func setCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "set", Short: T("Change the local configuration")}
	cmd.AddCommand(setBackendCmd(), setMachineCmd(), setRuntimeCmd(), setLangCmd())
	return cmd
}

func setLangCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "lang <en|zh-Hans|auto>",
		Short: T("Set the language of the CLI"),
		Long: T(`Set the language of the CLI: en (English), zh-Hans (Simplified
Chinese), or auto to follow $SOLAX_LANG, then the locale ($LC_ALL,
$LC_MESSAGES, $LANG). $SOLAX_LANG wins over this setting.`),
		Example: `  solax set lang zh-Hans
  solax set lang auto`,
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{locale.English, locale.Chinese, "auto"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if !locale.Valid(args[0]) {
				return fmt.Errorf(T("%q: want en, zh-Hans or auto"), args[0])
			}
			p, err := paths()
			if err != nil {
				return err
			}
			cfg, err := p.Load()
			if err != nil {
				return err
			}
			cfg.Lang = locale.Match(args[0])
			if err := p.Save(cfg); err != nil {
				return err
			}
			locale.Set(locale.Detect(cfg.Lang))
			if cfg.Lang == "" {
				fmt.Fprintf(cmd.OutOrStdout(), T("language: auto (now %s)\n"), locale.Lang())
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), T("language: %s\n"), cfg.Lang)
			}
			return nil
		},
	}
}

func setBackendCmd() *cobra.Command {
	var (
		rawURL     string
		tokenStdin bool
	)
	cmd := &cobra.Command{
		Use:   "backend",
		Short: T("Set the server that this machine uses"),
		Example: `  solax set backend --url https://solax.example.com
  echo "$TOKEN" | solax set backend --url https://solax.example.com --token-stdin`,
		RunE: func(cmd *cobra.Command, args []string) error {
			u, err := url.Parse(rawURL)
			if err != nil || u.Scheme == "" || u.Host == "" {
				return errors.New(T("--url: want an absolute URL, for example https://solax.example.com"))
			}
			p, err := paths()
			if err != nil {
				return err
			}
			token := ""
			if tokenStdin {
				if token, err = readToken(cmd.InOrStdin()); err != nil {
					return err
				}
			}
			_, err = saveBackend(p, u.String(), token, false)
			return err
		},
	}
	cmd.Flags().StringVar(&rawURL, "url", "", T("server URL"))
	cmd.Flags().BoolVar(&tokenStdin, "token-stdin", false, T("read the client token from stdin"))
	_ = cmd.MarkFlagRequired("url")
	return cmd
}

func setMachineCmd() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "machine",
		Short: T("Set the daemon settings of this machine"),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := paths()
			if err != nil {
				return err
			}
			cfg, err := p.Load()
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("name") {
				cfg.Machine.Name = name
			}
			return p.Save(cfg)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", T("machine name"))
	return cmd
}

func setRuntimeCmd() *cobra.Command {
	var (
		binary      string
		clearBinary bool
		envs        []string
		unsetEnvs   []string
	)
	cmd := &cobra.Command{
		Use:   "runtime <kind>",
		Short: T("Set binary or environment overrides for a local runtime"),
		Long: T(`Configure machine-local startup overrides for a coding runtime (pi, codex,
claude, agy, or a claude_compatible entry).

Run "solax daemon reload" after changing runtime settings.`),
		Example: `  solax set runtime agy --env HTTPS_PROXY=http://127.0.0.1:7890 --env HTTP_PROXY=http://127.0.0.1:7890
  solax set runtime agy --env NO_PROXY=10.0.0.0/8 --binary ~/bin/agy-wrap
  solax set runtime claude --unset-env HTTPS_PROXY`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			binarySet := f.Changed("binary")
			if !binarySet && !clearBinary && len(envs) == 0 && len(unsetEnvs) == 0 {
				return errors.New(T("specify at least one setting to change"))
			}
			if binarySet && clearBinary {
				return errors.New(T("cannot use --binary and --clear-binary together"))
			}

			p, err := paths()
			if err != nil {
				return err
			}
			cfg, err := p.Load()
			if err != nil {
				return err
			}

			rawTarget := strings.TrimSpace(args[0])
			kind := rawTarget
			if !localconfig.ValidRuntimeName(kind) {
				return fmt.Errorf(T("invalid runtime name %q"), rawTarget)
			}
			rc := cfg.Runtimes.Config[kind]
			if clearBinary {
				rc.Binary = ""
			} else if binarySet {
				rc.Binary = strings.TrimSpace(binary)
			}
			for _, item := range envs {
				k, v, ok := strings.Cut(item, "=")
				if !ok || !localconfig.ValidEnvKey(k) {
					return fmt.Errorf(T("--env %q: want KEY=VALUE"), item)
				}
				if !localconfig.ValidEnvValue(v) {
					return fmt.Errorf(T("--env %q: invalid value"), k)
				}
				if rc.Env == nil {
					rc.Env = map[string]string{}
				}
				rc.Env[k] = v
			}
			for _, k := range unsetEnvs {
				if rc.Env != nil {
					delete(rc.Env, k)
				}
			}
			if len(rc.Env) == 0 {
				rc.Env = nil
			}
			if rc.IsZero() {
				delete(cfg.Runtimes.Config, kind)
				if len(cfg.Runtimes.Config) == 0 {
					cfg.Runtimes.Config = nil
				}
			} else {
				if cfg.Runtimes.Config == nil {
					cfg.Runtimes.Config = map[string]protocol.RuntimeConfig{}
				}
				cfg.Runtimes.Config[kind] = rc
			}

			if _, err := runtime.Build(runtime.Options{Runtimes: cfg.Runtimes}); err != nil {
				return err
			}
			if err := p.Save(cfg); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), T("runtime %s updated; run \"solax daemon reload\" to apply\n"), kind)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&binary, "binary", "", T("override the runtime binary path"))
	f.BoolVar(&clearBinary, "clear-binary", false, T("remove the binary path override"))
	f.StringArrayVar(&envs, "env", nil, T("set an environment variable as KEY=VALUE (repeatable)"))
	f.StringArrayVar(&unsetEnvs, "unset-env", nil, T("remove an environment variable by key (repeatable)"))
	return cmd
}

func saveBackend(p localconfig.Paths, rawURL, token string, resetMachine bool) (machineReset bool, err error) {
	cfg, err := p.Load()
	if err != nil {
		return false, err
	}
	creds, err := p.LoadCredentials()
	if err != nil {
		return false, err
	}
	u := strings.TrimRight(rawURL, "/")
	if resetMachine || (cfg.Backend.URL != "" && cfg.Backend.URL != u) {
		machineReset = creds.MachineID != "" || creds.MachineToken != ""
		creds.MachineID, creds.MachineToken = "", ""
	}
	cfg.Backend.URL = u
	if token != "" {
		creds.ClientToken = token
	}
	if err := p.Save(cfg); err != nil {
		return false, err
	}
	return machineReset, p.SaveCredentials(creds)
}

type configView struct {
	Home        string                  `json:"home"`
	Config      localconfig.Config      `json:"config"`
	Credentials localconfig.Credentials `json:"credentials"`
}

func configCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "config",
		Short: T("Show the effective local configuration (tokens masked)"),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := paths()
			if err != nil {
				return err
			}
			cfg, err := p.LoadEffective()
			if err != nil {
				return err
			}
			creds, err := p.LoadCredentials()
			if err != nil {
				return err
			}
			view := configView{p.Dir, redactConfig(cfg), localconfig.Credentials{
				ClientToken:  mask(creds.ClientToken),
				MachineID:    creds.MachineID,
				MachineToken: mask(creds.MachineToken),
			}}
			return g.print(cmd.OutOrStdout(), view, func(w io.Writer) {
				fmt.Fprintf(w, T("home:          %s\n"), p.Dir)
				fmt.Fprintf(w, T("backend.url:   %s\n"), view.Config.Backend.URL)
				fmt.Fprintf(w, T("client token:  %s\n"), view.Credentials.ClientToken)
				fmt.Fprintf(w, T("machine:       %s\n"), view.Config.Machine.Name)
				fmt.Fprintf(w, T("machine id:    %s\n"), creds.MachineID)
				lang := view.Config.Lang
				if lang == "" {
					lang = Tf("auto (now %s)", locale.Lang())
				}
				fmt.Fprintf(w, T("language:      %s\n"), lang)
				fmt.Fprintf(w, T("machine token: %s\n"), view.Credentials.MachineToken)
				for _, name := range slices.Sorted(maps.Keys(view.Config.Runtimes.Config)) {
					rc := view.Config.Runtimes.Config[name]
					var parts []string
					if rc.Binary != "" {
						parts = append(parts, "binary="+rc.Binary)
					}
					for _, k := range slices.Sorted(maps.Keys(rc.Env)) {
						parts = append(parts, "env."+k+"="+rc.Env[k])
					}
					if len(parts) > 0 {
						fmt.Fprintf(w, "runtime.%s: %s\n", name, strings.Join(parts, " "))
					}
				}
			})
		},
	}
}

func redactConfig(cfg localconfig.Config) localconfig.Config {
	if len(cfg.Runtimes.Config) == 0 {
		return cfg
	}
	redacted := make(map[string]protocol.RuntimeConfig, len(cfg.Runtimes.Config))
	for name, rc := range cfg.Runtimes.Config {
		if len(rc.Env) > 0 {
			env := make(map[string]string, len(rc.Env))
			for k, v := range rc.Env {
				switch {
				case isProxyEndpointEnvKey(k):
					env[k] = redactProxyURL(v)
				case isSensitiveEnvKey(k):
					env[k] = mask(v)
				default:
					env[k] = v
				}
			}
			rc.Env = env
		}
		redacted[name] = rc
	}
	cfg.Runtimes.Config = redacted
	return cfg
}

func isProxyEndpointEnvKey(key string) bool {
	switch strings.ToUpper(key) {
	case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY":
		return true
	default:
		return false
	}
}

func redactProxyURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	hasScheme := strings.Contains(s, "://")
	parseTarget := s
	if !hasScheme {
		parseTarget = "http://" + s
	}
	u, err := url.Parse(parseTarget)
	if err != nil || u.Host == "" {
		return "****"
	}
	if u.User == nil {
		return s
	}
	u.User = nil
	out := u.String()
	scheme, rest, ok := strings.Cut(out, "://")
	if !ok {
		return "****"
	}
	if !hasScheme {
		return "****@" + rest
	}
	return fmt.Sprintf("%s://****@%s", scheme, rest)
}

func isSensitiveEnvKey(key string) bool {
	u := strings.ToUpper(key)
	for _, needle := range []string{"TOKEN", "SECRET", "KEY", "PASS", "AUTH", "CREDENTIAL"} {
		if strings.Contains(u, needle) {
			return true
		}
	}
	return false
}

func readToken(r io.Reader) (string, error) {
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	t := strings.TrimSpace(line)
	if t == "" {
		return "", errors.New(T("--token-stdin: empty token"))
	}
	return t, nil
}

func mask(s string) string {
	switch {
	case s == "":
		return ""
	case len(s) <= 8:
		return "****"
	default:
		return s[:4] + "…" + s[len(s)-4:]
	}
}
