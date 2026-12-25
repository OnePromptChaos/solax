# Local configuration, environment variables, and CLI

The setup commands on this page are for the user. In a project or child session, keep the settings and credentials that the daemon provided.

## Local files (`~/.solax` or `$SOLAX_HOME`)

| Path | Purpose |
| --- | --- |
| `~/.solax/config.toml` | Backend URL, machine name, state dir, `runtimes` settings (`claude_compatible`, `config`), CLI language (mode `0600`) |
| `~/.solax/credentials.toml` | Client token, machine ID, machine token (mode `0600`) |
| `~/.solax/state/` | Daemon state, per-session logs/dirs, released prompts and plugins (`state/assets/`) |
| `~/.solax/projects/` | Managed project folders created for ad-hoc tasks |
| `~/.solax/server/` | Default SQLite database (`solax.db`), server PID and log |

### Example `~/.solax/config.toml`

```toml
lang = "en"

[backend]
url = "http://127.0.0.1:8740"

[machine]
name = "macbook"
state_dir = "~/.solax/state"

[runtimes]
claude_compatible = ["mycc"]

[runtimes.config.agy]
binary = "~/bin/agy-wrap"

[runtimes.config.agy.env]
HTTP_PROXY = "http://127.0.0.1:7890"
HTTPS_PROXY = "http://127.0.0.1:7890"
NO_PROXY = "10.0.0.0/8"
```

## Environment variables

| Variable | Purpose |
| --- | --- |
| `SOLAX_HOME` | Override `~/.solax` directory |
| `SOLAX_SERVER` | Server URL that overrides `backend.url`. The daemon sets it in each session. |
| `SOLAX_TOKEN` | Session token that overrides `credentials.toml`. The daemon sets it in each session. |
| `SOLAX_RUNTIME` | Coding runtime for this session |
| `SOLAX_BOT` | Bot name when the session uses a bot |
| `SOLAX_SESSION` | Session ID inside a running session |
| `SOLAX_TASK` | Task ID in a project session or child task |
| `SOLAX_LANG` | Override CLI language (`en`, `zh-Hans`, `auto`). Project and child sessions use `en`. |

## Common local configuration commands

```bash
solax config                                         # show effective config (tokens and proxy credentials masked)
solax set backend --url https://solax.example.com    # set server URL
echo "$TOKEN" | solax set backend --url URL --token-stdin
solax set machine --name dev-box                     # set machine name (reload daemon after)
solax set runtime agy --env HTTPS_PROXY=http://127.0.0.1:7890 --binary ~/bin/agy-wrap  # set per-runtime env or binary (reload daemon after)
solax set lang en                                    # en | zh-Hans | auto
```

## Server tokens (run on server host)

```bash
solax server token create --name desktop
solax server token list
solax server token revoke <token-id>
```

## Slash commands in sessions

- Use `/compact [instructions]` to compact session context when the runtime supports it.
- Use the skills and non-interactive commands that the runtime reports. Commands that require a terminal, such as `/resume` and `/login`, are unavailable.

## Desktop app settings

- **Settings → Server** lets you manage server profiles. Desktop stores the URL and client token in macOS Keychain under `dev.austiecodes.solax`.
- **Settings → Look** lets you select the theme, appearance, font size and language.
  Select GitHub (default) or VS Code Default. Both themes support light and dark modes.
  Select System to use the macOS appearance. Set the font size from 11 to 18 pt.
  Select Reset to restore 12 pt. For the language, select System, English or Simplified Chinese.
- **Projects** lets you start a session with any ready coding runtime on the project machine. In the CLI, use `solax chat --project demo` for the first ready runtime or add `--runtime claude` to select one.
- **Settings → Machines** lets you inspect each machine and expand any coding runtime to edit its startup environment variables and binary path directly on that machine's daemon (saved to `config.toml` and reloaded automatically).
- **Settings → Bots** lets you save a runtime, model, effort, session limit (default 4), description, and instructions. Bots are optional. Use `solax bot add`, `solax bot list`, `solax bot edit`, and `solax bot rm` in the CLI. Start a bot session with `solax chat --project demo --bot reviewer`.
