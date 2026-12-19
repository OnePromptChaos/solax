# Local configuration, environment variables, and CLI

## Local files (`~/.solax` or `$SOLAX_HOME`)

| Path | Purpose |
| --- | --- |
| `~/.solax/config.yaml` | Backend URL, machine name, state dir, `runtimes.claude_compatible`, CLI language |
| `~/.solax/credentials.yaml` | Client token, machine ID, machine token (mode `0600`) |
| `~/.solax/state/` | Daemon state, per-session logs/dirs, released prompts and plugins (`state/assets/`) |
| `~/.solax/projects/` | Managed project folders created for ad-hoc tasks |
| `~/.solax/super/` | Super Agent working directory |
| `~/.solax/server/` | Default SQLite database (`solax.db`), server PID and log |

### Example `~/.solax/config.yaml`

```yaml
backend:
  url: http://127.0.0.1:8740
machine:
  name: macbook
  state_dir: ~/.solax/state
runtimes:
  claude_compatible:
    - mycc
lang: en
```

## Environment variables

| Variable | Purpose |
| --- | --- |
| `SOLAX_HOME` | Override `~/.solax` directory |
| `SOLAX_SERVER` | Server URL (overrides `backend.url`; set automatically inside agent sessions) |
| `SOLAX_TOKEN` | Auth token (overrides `credentials.yaml`; set automatically inside agent sessions) |
| `SOLAX_AGENT` | Agent name inside a running session |
| `SOLAX_SESSION` | Session ID inside a running session |
| `SOLAX_TASK` | Task ID inside a worker task session |
| `SOLAX_LANG` | Override CLI language (`en`, `zh-Hans`, `auto`). Agent sessions always run with `en`. |

## Common local configuration commands

```bash
solax config                                         # show effective config (tokens masked)
solax set backend --url https://solax.example.com    # set server URL
echo "$TOKEN" | solax set backend --url URL --token-stdin
solax set machine --name dev-box                     # set machine name (reload daemon after)
solax set lang en                                    # en | zh-Hans | auto
```

## Server tokens (run on server host)

```bash
solax server token create --name desktop
solax server token list
solax server token revoke <token-id>
```

## Slash commands in sessions

- `/new` (aliases `/clear`, `/reset`): Super Agent only; starts a fresh session.
- `/compact [instructions]`: works on Super Agent and worker agents; compacts session context.
- Runtime-reported skills and non-interactive commands also work; interactive terminal-only commands (for example `/resume`, `/login`, `/vim`, `/tree`) return an unsupported error.

## Desktop app settings

- **Settings > Server**: manage multiple server profiles (URL + client token stored in macOS Keychain under `dev.austiecodes.solax`).
- **Settings > Look** lets you select the theme, appearance, font size and language.
  Select GitHub (default) or VS Code Default. Both themes support light and dark modes.
  Select System to use the macOS appearance. Set the font size from 11 to 18 pt.
  Select Reset to restore 12 pt. For the language, select System, English or Simplified Chinese.
- **Agents**: create agents and edit Model, Effort, Max concurrent (default 4), Description, Instructions, or promote an agent to Solax (Super Agent).
