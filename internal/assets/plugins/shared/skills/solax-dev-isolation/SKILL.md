---
name: solax-dev-isolation
description: Develop Solax with Solax inside a disposable isolated stack. Use when changing Solax itself, running end-to-end checks, or reviewing a self-hosted change.
---

# Solax development isolation

Use this skill when the repository being changed is Solax itself. The goal is
to let Solax agents inspect and test a staged checkout without reaching the
user's production Solax instance.

## Boundary

- Treat the production Solax app, server, daemon, database, credentials, and
  `8740` listener as read-only.
- Use `./tools/solax-dev` as the only stack entry point. Use `verify` for an
  automated check, `run` for an interactive stack, `status` for a readiness
  check, and `down` for cleanup.
- Use a new run root under `~/.solax-dev/r/` for each stack. The run root must
  contain its own home, database, credentials, daemon state, projects, logs,
  sockets, and build output.
- Build the binary from the current checkout into the run root. Do not run
  `go install`, replace a production binary, or replace the installed
  `Solax.app`.
- Do not copy production credentials, provider credentials, proxy settings,
  `SOLAX_*` variables, or runtime data into the run. The launcher must create
  an allowlisted environment.
- Keep the staged project under the run root. Never give a dev agent the
  production checkout as its writable workspace.

If `./tools/solax-dev` is missing or it reports an incomplete isolation
boundary, stop and report the missing implementation. Do not replace it with
manual production commands.

## Development loop

1. Inspect `git status` and preserve existing user changes.
2. Run `./tools/solax-dev verify` before a large change when a baseline is
   useful.
3. Start `./tools/solax-dev run` for an interactive Solax session. Use the
   absolute binary and project paths printed by the launcher.
4. Make one roadmap part at a time. Keep changes in the staged project and
   run targeted tests before moving to the next part.
5. Stop at the roadmap checkpoint and report the changed files, decisions,
   test output, and any limits. Continue only after review.

## Verification gate

The gate must prove both behavior and isolation.

- Run `gofmt -l .` and fail when it prints a file.
- Run `go vet ./...` and `CGO_ENABLED=0 go test ./...` in the root module.
- Run the same checks in `apps/desktop` when Desktop code changed.
- Confirm the dev server answers only through its private endpoint. Confirm
  the production listener and production processes remain unchanged.
- Confirm the run has a different home, database, client token, machine ID,
  PID files, logs, and sockets from production.
- Exercise the real server, daemon, Super, and worker path with the fixture
  runtime. Use a VM with separate credentials for live provider CLIs or
  untrusted code.
- On success, failure, timeout, or interruption, run `down` and verify that
  owned children, sockets, locks, and the run directory are gone. Leave an
  uncertain run in place and report its run ID instead of deleting it.

Read `docs/solax-dev-isolation.md` in the source checkout for the resource
map, threat model, and acceptance tests. That document is the design record.
