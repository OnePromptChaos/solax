# Solax desktop client

Native macOS app, written entirely in Go with `github.com/egoist/mygo/ui`.
No webview, no JavaScript.

Use the icons at the top of the sidebar to select Chats, Workflows,
Agents, Projects or Machines. The center pane has tabs for open pages.
You can inspect a task or a workflow run in the right panel and keep
your current tab open.

In Chats, select a workspace or an agent to filter the list of tasks
and workflow runs.

- **Workspaces**: a tile for all projects and a tile for each project,
  with its number of tasks, the tasks that run now, and a dot when one
  needs you. A click on a tile shows only the tasks and runs of that
  project. Each profile keeps its choice.
- **Needs you**: workflow runs that ask a question, and failed tasks or
  runs that you did not open yet. This list shows all projects, whatever
  the workspace tile; the Dock badge counts the same rows.
- **Working**: tasks and runs that run now, with the time since they
  started. The tasks of a run show under it.
- **Today**, **Yesterday** and **Earlier**: the other tasks and runs.
  The tasks of a run do not show here; open the run to see them.

Drag the left edge of the panel to change its width. Select **Info**
to see the task details. Select **Open in Editor Tab** to move the task
or run to the center pane. Press ⌘W to close the active tab.

If the input box is too narrow, Solax hides the machine name first.
Then it hides the project name if necessary. Select **⋯** to see the
hidden names. Press Esc to close the list and keep your draft.

Pages:

- **Solax**: chat with Solax, the agent you talk to (the "Super Agent"
  role on the server). It gives tasks to your other agents. Between its
  replies, what it did (reasoning and tool calls) folds into a group:
  "4 tools used". A task that ends, or a workflow that ends or asks a
  question, shows as a card; a click opens it in the panel. Return sends, Shift+Return
  breaks the line, `/` opens the slash commands of the agent, and Stop
  ends the running turn. Next to Send, the composer shows the runtime of
  Solax (with its icon), its model and its reasoning effort. The model is
  the one that the runtime reports for the session; before the session
  starts, it is the model of the agent. Hover over it to see all three.
- **Task** (in the panel): one task as a transcript: its prompt, the
  steps of the agent, its replies and live text. It looks the same for
  Claude Code, Codex and pi. Send a follow-up or a slash command, stop
  the running turn, or cancel the task. Move the pointer over the model
  icon to see the runtime, model and effort.
- **Workflows**: the runs and the saved workflows. A run or a saved
  workflow opens in the panel. A run shows its
  progress first: the phases of its plan (done, running, planned,
  skipped or not reached) and a graph or a rail (loops with their
  rounds, and steps that run at the same time). The plan shows as soon
  as the run starts. Below it are the question, the summary, and the
  result, log and script. Start a saved workflow, answer a question, cancel or resume a
  run.
- **Agents**: the list of agents, Solax first, then the workers. A row
  shows the runtime icon with a dot when the agent is online, the
  description, the model and effort, the machine, and the slots. An
  agent has a "Max concurrent" limit: the number of its tasks that can
  run at the same time. The slots show one cell for each, filled for
  each task that runs now. More tasks wait in the queue. When the panel
  is open, the list does not show the machine. A click on a row opens
  the page of the agent: the tasks that it runs and the tasks in its
  queue, its description, model, effort and instructions, its recent
  tasks, and Remove. A click on a task opens it in the panel. A change
  to the model, the description or the instructions shows a bar with
  Save and Cancel; the effort and Max concurrent save at once. New agent
  opens a page too. "‹ Agents" goes back to the list.
- **Projects**: the projects, in a group for each machine. A row shows
  the folder, and the tasks that run in the project or the number of
  its tasks. A click opens the page of the project: the tasks that run
  in it, its name, folder and description, which you can change, its
  recent tasks, and Remove. Solax made the folder of a project that
  shows "Made by Solax"; that folder does not move. New project opens
  a page too.
- **Machines**: the approved machines, with their agent CLIs and when
  they were last seen. A machine that asks to join shows at the top:
  type the pairing code that "solax daemon start" shows on it, then
  Approve. "Add a machine" shows the commands to run. A click on a
  machine opens its page: its agent CLIs and their versions, its agents
  and projects, New agent here, and Revoke. Each runtime (Claude Code,
  Codex, pi) shows with its icon.
- **Settings**: server URL and client token, theme, appearance and
  language (English or Simplified Chinese). Choose GitHub (default) or
  VS Code Default. Both themes support light mode, dark mode and the
  system appearance. Set the base font size from 11 to 18 pt. Select
  Reset to restore 12 pt. The token is in the macOS
  keychain (service `dev.austiecodes.solax`). The profiles are in
  `~/Library/Application Support/solax/desktop/profiles.json`.

Shortcuts: ⌘K finds a task, an agent or an action. ⌘1–⌘5 open Chats,
Workflows, Agents, Projects and Machines, ⌘[ and ⌘] go back and forward
in the middle, ⌘, opens Settings, ⌘B hides the sidebar, ⌥⌘B hides or
shows the panel, ⇧⌘L toggles dark mode, ⌘R reloads. The app keeps its
preferences, the tabs, the panel and the workspace of each profile, and
the unread tasks and runs in `app.json`, next to `profiles.json`.

A task or a run that ends while you do not look at it is unread (bold
in the sidebar). While the window is in the back, a finished or failed
task also shows a notification, and so does a run that finishes, fails
or asks a question; a click opens it in the panel. The tasks of a run
send no notifications of their own: the run does. The Dock badge
counts the rows in Needs you.

## Code map

Each layer can import only the layers below it. `layers_test.go` checks
these rules for all packages, tests included.

| Package | Contents | Can import |
| --- | --- | --- |
| `main` | `main.go`: the composition root. It opens the data, makes the shell and the features, and registers each feature in one block. `connector.go`: startup, connection, profile switch and quit | everything |
| `internal/data/*` | I/O and state that stays after a frame. `remote`: the copy of the server. `remote/remotetest`: sample server data for tests. `profile`: profiles and keychain tokens. `local`: `app.json`. `inbox`: unread tasks and runs. `work`: sorts the tasks and runs into Needs you, Working and the rest | `pkg/*`, other `data/*`. No UI |
| `internal/kit/*` | shared presentation. `theme`, `icon`, `text` (words and formats), `widget` (controls, page layout, `Confirm`), `transcript` (session events to blocks) | MyGo, `locales`, `pkg/protocol`, `pkg/command`, `actions`, `route`, other `kit/*` |
| `internal/shell` | the window, the two panes of each profile (`Main` in the middle and `Detail` in the panel, each with its router), sidebar, menu, status banner, notifications and badge | MyGo, `locales`, `pkg/protocol`, `data`, `kit`, `actions`, `route` |
| `internal/feature/*` | one package for each page: `chat`, `tasks`, `workflows`, `agents`, `projects`, `machines`, `settings`, and `launcher` (⌘K). `activity`: the task and run lists of the sidebar | MyGo, `locales`, `pkg/*`, `data`, `kit`, `actions`, `route` |
| `internal/actions` | the list of actions (menu bar, shortcuts, tooltips) | standard library only |
| `internal/route` | the paths of the pages, for example `route.Task(id)` | standard library only |

Rules:

- The shell does not know the features, and a feature does not import
  the shell or another feature. A feature plugs in through the shell:
  `Add` (a page in the `Main` or the `Detail` pane), `AddSidebarView`
  (a sidebar view and its action), `AddOverlay`, `Handle` (an action)
  and `OnRoute` (a route change in the middle). A feature goes to
  another page with a path from `route`.
- To open a page, a feature calls the `open` func that `main` gives it
  (`Shell.Open`). The shell finds the pane from the path. A task or a run
  opens in a new panel, with an empty history.
- A page reads the router of its pane with `widget.Router()` in its view. It
  uses it only to stay in the same pane: to change the query of the page,
  or to go from a run to a step in the panel, with Back to the run. It
  does not keep a `*ui.Router`, not even for the end of a request: the
  panel gets a new router when another item opens. To show the result
  of a request, call `open`.
- A feature keeps its screen state and clears it in `Reset()`. `main`
  calls each `Reset()` when the profile changes.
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
go run .                                                   # run it
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.13 dev      # run with hot reload
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.13 build    # build/darwin-arm64/Solax.app
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.13 generate # locales/catalog_gen.go
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.13 vet      # Go vet + MyGo 1.0 UI checks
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
composer, and the settings pages.

The code started from [Kero](https://github.com/egoist/kero) by EGOIST,
the author of MyGo (MIT). Solax takes from Kero:

- the original theme and shadow system (`internal/kit/theme`);
- the task status icons;
- the action list, the ⌘K palette and the confirm dialog;
- the rules for unread tasks and notifications;
- the icon sets (`internal/kit/icon/icons/README.md`).

Thanks to Kero for a clear example of a native MyGo app.
