# Machines and multi-machine setup

The user runs the setup commands on this page. A project session can use `solax machine list` to find ready coding runtimes. It cannot register, approve, or revoke a machine.

## How machines connect

Each machine runs one daemon (`solax daemon start`). The daemon opens an outbound WebSocket to the Solax server, so worker machines do not need an inbound open port.

When the daemon connects, it checks the installed agent CLIs (`claude`, `codex`, `pi`, `agy`, and any `claude_compatible` entries). It reports their versions to the server and updates the list when the tools change.

## Single-machine local setup

```bash
solax setup local
```

- Creates `~/.solax/server/solax.db` if missing.
- Starts the server on `127.0.0.1:8740`.
- Saves the server URL and client token in `~/.solax/`.
- Starts and immediately approves the local daemon.

Use `solax machine list` to check the available runtimes. If none is ready, install a coding CLI on the project machine and run `solax daemon reload` there.

```sh
solax machine list
solax project add demo ~/src/demo
solax chat --project demo
solax chat --project demo --runtime codex
```

The CLI selects the first ready runtime on the project machine unless you choose one. To reuse settings, add a bot in **Settings → Bots** or run `solax bot add reviewer --runtime codex`. Then use `solax chat --project demo --bot reviewer`.

## Exposing the server for other machines

By default `solax setup local` and `solax server start` listen only on `127.0.0.1:8740`. To accept connections from other machines, run these commands.

```bash
solax server stop
solax server start --addr :8740
```

Put a reverse proxy / Tailscale / private network in front of the server URL if machines connect over untrusted networks.

## Pairing another machine

Install `solax` on the new machine and start its daemon.

```bash
solax daemon start --server https://your-server:8740
```

- `--server` is persisted to `~/.solax/config.toml`.
- Without a client token on the new machine, the daemon enrolls as `pending` and prints a pairing code (for example `K7QM-2XRP`, valid for a limited time).
- Approve it from any machine that has a client token. Use the CLI or the **Machines** page in Desktop.

```bash
solax machine approve K7QM-2XRP
```

Once approved, the daemon connects automatically and appears in `solax machine list` as `approved` and `online`.

## Inspecting and managing machines

```bash
solax machine list
solax machine approve <code>    # client only
solax machine revoke <id>       # client only: disconnects and invalidates machine token
```

To rename a machine, run these commands on that machine.

```bash
solax set machine --name linux-dev
solax daemon reload
```

## Forks of Claude Code (`claude_compatible`)

Any CLI that speaks Claude Code's `stream-json` protocol can run as a custom runtime. Add it to `~/.solax/config.toml` on that machine and restart the daemon.

```toml
[runtimes]
claude_compatible = [
  "mycc",                  # found on PATH; runtime name is "mycc"
  "/opt/tools/other-cc",   # runtime name is "other-cc"
  "~/bin/claude",          # overrides the built-in "claude" binary
]
```

```bash
solax daemon restart
```

The base name of the binary becomes the runtime name (must match `^[a-z][a-z0-9-]{0,31}$`). After the restart, check `solax machine list`. Run the fork directly with `solax chat --project demo --runtime mycc` or select `--runtime mycc` when you add a bot on that machine. The binary must accept the Claude Code `--plugin-dir` option to load Solax skills.

## Per-runtime startup environment and binary overrides

Edit a machine's runtimes in Desktop under **Settings → Machines → `<Machine>` → Coding runtimes** (saves to the daemon's `config.toml` and reloads automatically), or use `solax set runtime` / `[runtimes.config.<kind>]` in `~/.solax/config.toml` and run `solax daemon reload`.

```bash
solax set runtime agy --env HTTPS_PROXY=http://127.0.0.1:7890 --env HTTP_PROXY=http://127.0.0.1:7890
solax set runtime claude --env HTTPS_PROXY=
solax daemon reload
```

## Daemon lifecycle commands

```bash
solax daemon start [--server URL]
solax daemon stop
solax daemon restart
solax daemon reload     # reload config.toml and re-probe agent CLIs
solax daemon status
solax daemon logs [-f]
```
