# Machines and multi-machine setup

## How machines connect

Each machine runs one daemon (`solax daemon start`). The daemon opens an outbound WebSocket to the Solax server, so worker machines do not need an inbound open port.

On connect (and every 30 seconds if binaries change), the daemon probes installed agent CLIs (`claude`, `codex`, `pi`, and any `claude_compatible` entries) and reports their versions to the server.

## Single-machine local setup

```bash
solax setup local
```

- Creates `~/.solax/server/solax.db` if missing.
- Starts the server on `127.0.0.1:8740`.
- Saves the server URL and client token in `~/.solax/`.
- Starts and immediately approves the local daemon.

## Exposing the server for other machines

By default `solax setup local` and `solax server start` listen only on `127.0.0.1:8740`. To accept other machines:

```bash
solax server stop
solax server start --addr :8740
```

Put a reverse proxy / Tailscale / private network in front of the server URL if machines connect over untrusted networks.

## Pairing another machine

On the new machine (where `solax` is installed):

```bash
solax daemon start --server https://your-server:8740
```

- `--server` is persisted to `~/.solax/config.yaml`.
- Without a client token on the new machine, the daemon enrolls as `pending` and prints a pairing code (for example `K7QM-2XRP`, valid for a limited time).
- Approve it from any machine that has a client token (CLI or Desktop **Machines** page):

```bash
solax machine approve K7QM-2XRP
```

Once approved, the daemon connects automatically and appears in `solax machine list` as `approved` and `online`.

## Inspecting and managing machines

```bash
solax machine list              # Super Agent or client: ID, NAME, STATE, ONLINE, AGENT CLIS
solax machine approve <code>    # client only
solax machine revoke <id>       # client only: disconnects and invalidates machine token
```

To rename a machine, run on that machine:

```bash
solax set machine --name linux-dev
solax daemon reload
```

## Forks of Claude Code (`claude_compatible`)

Any CLI that speaks Claude Code's `stream-json` protocol can run as a custom runtime. Add it to `~/.solax/config.yaml` on that machine and restart the daemon:

```yaml
runtimes:
  claude_compatible:
    - mycc                  # found on PATH; runtime name is "mycc"
    - /opt/tools/other-cc   # runtime name is "other-cc"
    - ~/bin/claude          # overrides the built-in "claude" binary
```

```bash
solax daemon restart
```

The base name of the binary becomes the runtime name (must match `^[a-z][a-z0-9-]{0,31}$`). After restart, `solax machine list` reports the custom runtime, and agents can be created with `--runtime <name>` on that machine.

## Daemon lifecycle commands

```bash
solax daemon start [--server URL]
solax daemon stop
solax daemon restart
solax daemon reload     # reload config.yaml and re-probe agent CLIs
solax daemon status
solax daemon logs [-f]
```
