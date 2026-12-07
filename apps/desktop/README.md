# Solax desktop client

Native macOS app, written entirely in Go with `github.com/egoist/mygo/ui`.
No webview, no JavaScript.

Pages:

- **Solax**: chat with Solax, the agent you talk to (the "Super Agent"
  role on the server). It gives tasks to your other agents. Between its
  replies, what it did (reasoning and tool calls) folds into a group:
  "4 tools used". A task that ends, or a workflow that ends or asks a
  question, shows as a card; a click opens it. Return sends, Shift+Return
  breaks the line, `/` opens the slash commands of the agent, and Stop
  ends the running turn.
- **Tasks**: the list of all tasks, or one task as a transcript: its
  prompt, the steps of the agent, its replies and live text. It looks the
  same for Claude Code, Codex and pi. Send a follow-up or a slash
  command, stop the running turn, or cancel the task.
- **Workflows**: the runs and the saved workflows. A run shows its
  progress first: the phases of its plan (done, running, planned,
  skipped or not reached) and a graph or a rail (loops with their
  rounds, and steps that run at the same time). The plan shows as soon
  as the run starts. Below it are the question, the summary, and the
  result, log and script. Start a saved workflow, answer a question, cancel or resume a
  run.
- **Agents**, **Projects** and **Machines**: set up agents and projects,
  and pair machines. An agent has a "Max concurrent" limit: the number
  of its tasks that can run at the same time. More tasks wait in the
  queue.
- **Settings**: server URL and client token, theme, appearance and
  language (English or Simplified Chinese). The token is in the macOS
  keychain (service `dev.austiecodes.solax`). The profiles are in
  `~/Library/Application Support/solax/desktop/profiles.json`.

Shortcuts: ⌘K finds a task, an agent or an action. ⌘1–⌘6 open the pages,
⌘[ and ⌘] go back and forward, ⌘, opens Settings, ⌘B hides the sidebar,
⇧⌘L toggles dark mode, ⌘R reloads. The app keeps its preferences, the
page of each profile and the unread tasks in `app.json`, next to
`profiles.json`.

A task that ends while you do not look at it is unread (bold in the
sidebar). While the window is in the back, a finished or failed task
also shows a notification; a click opens it. The Dock badge counts the
unread failed tasks.

## Code map

Each layer can import only the layers below it. `layers_test.go` checks
these rules for all packages, tests included.

| Package | Contents | Can import |
| --- | --- | --- |
| `main` | `main.go`: the composition root. It opens the data, makes the shell and the features, and registers each feature in one block. `connector.go`: startup, connection, profile switch and quit | everything |
| `internal/data/*` | I/O and state that stays after a frame. `remote`: the copy of the server. `remote/remotetest`: sample server data for tests. `profile`: profiles and keychain tokens. `local`: `app.json`. `inbox`: unread tasks | `pkg/*`, other `data/*`. No UI |
| `internal/kit/*` | shared presentation. `theme`, `icon`, `text` (words and formats), `widget` (controls, page layout, `Confirm`), `transcript` (session events to blocks) | MyGo, `locales`, `pkg/protocol`, `pkg/ir`, `actions`, `route`, other `kit/*` |
| `internal/shell` | the window, the router of each profile, sidebar, menu, status banner, notifications and badge | MyGo, `locales`, `pkg/protocol`, `data`, `kit`, `actions`, `route` |
| `internal/feature/*` | one package for each page: `chat`, `tasks`, `workflows`, `agents`, `projects`, `machines`, `settings`, and `launcher` (⌘K) | MyGo, `locales`, `pkg/*`, `data`, `kit`, `actions`, `route` |
| `internal/actions` | the list of actions (menu bar, shortcuts, tooltips) | standard library only |
| `internal/route` | the paths of the pages, for example `route.Task(id)` | standard library only |

Rules:

- The shell does not know the features, and a feature does not import
  the shell or another feature. A feature plugs in through the shell:
  `Add` (a page and its sidebar row), `AddSection`, `AddOverlay`,
  `Handle` (an action) and `OnRoute` (a route change). A feature goes to
  another page with a path from `route`.
- A feature keeps its screen state and clears it in `Reset()`. `main`
  calls each `Reset()` when the profile changes.
- A page reads the router with `c.Router()` in its view. It does not
  keep a `*ui.Router`.
- To add a page: make a package in `internal/feature`, add a path in
  `route` and an action in `actions`, then register the page in
  `main.go`.
- `locales/`: the messages, `en.json` (with descriptions) and
  `zh-Hans.json`. Put a new message in both files. `mygo generate`
  writes its function in `locales/catalog_gen.go`. Commit that file.
- `internal/kit/icon/icons/`: the SVG icons (licenses in its
  `README.md`).

Run from this directory:

```sh
go run .                                                # run it
go run github.com/egoist/mygo/cmd/mygo@v0.11.1 dev      # run with hot reload
go run github.com/egoist/mygo/cmd/mygo@v0.11.1 build    # build/darwin-arm64/Solax.app
go run github.com/egoist/mygo/cmd/mygo@v0.11.1 generate # locales/catalog_gen.go
go vet ./... && CGO_ENABLED=0 go test ./...
SOLAX_SHOTS=../../tmp/shots go test -run TestShots .  # draw each page to a PNG in the repo tmp/
go run ../../tools/stripcomments/main.go internal *.go  # report comments
```

Use the `mygo` version that `go.mod` pins. When you upgrade `mygo` in
`go.mod`, change the version in these commands, too. With `@version`,
`go run` does not change `go.mod` or `go.sum`. Without it, the command
fails: `go.sum` has no entries for the dependencies of the `mygo` CLI.
Another `mygo` version can also write a different `catalog_gen.go`.

`go.mod` has no `tool` directive on purpose: some Go version switchers
cannot parse it.

## Credits

The look follows the Codex app: flat panes, neutral grays, the
composer, the tasks grouped by project, and the settings pages.

The code started from [Kero](https://github.com/egoist/kero) by EGOIST,
the author of MyGo (MIT). Solax takes from Kero:

- the color palettes and the themes (paper, mist, meadow, dusk, tide,
  apricot, aurora, dune, petal, plain), with their elevation
  (`internal/kit/theme`);
- the task status icons;
- the action list, the ⌘K palette and the confirm dialog;
- the rules for unread tasks and notifications;
- the icon sets (`internal/kit/icon/icons/README.md`).

Thanks to Kero for a clear example of a native MyGo app.
