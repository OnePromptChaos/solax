# Solax desktop client

Native macOS app, written entirely in Go with `github.com/egoist/mygo/ui`.
No webview, no JavaScript.

## Workbench layout

Solax uses a minimal VS Code-style agentic workbench:

- **Topbar**: window title, back and forward history buttons, Command
  Center (`⌘K`), left sidebar toggle (`⌘B`), right panel toggle (`⌥⌘B`),
  and Settings gear (`⌘,`, with a quiet amber dot when a machine waits
  for pairing approval).
- **Left Sidebar**: one clean Explorer showing an optional **Needs you**
  strip (hidden when empty) above machine-grouped **Projects** and their
  recent **Sessions**.
- **Center Pane**: minimal **Home** welcome view when no tabs are open
  (tab bar hides automatically). Opening any session, project, or
  Settings opens an editor tab; closing the last tab returns to Home.
- **Right Panel**: collapsible detail pane for inspecting delegated
  tasks, task info, or workflow runs without leaving your active tab.
  Drag the left edge of the panel to resize it, or select **Open in
  Editor Tab** to promote it to the center pane.
- **Bottom Statusbar**: slim bar showing connection state, working count,
  attention count, and Reload.

## Starting a session

Press `⌘N` or select **New session** from Home, the sidebar, or a
project page. Choose a project and pick any ready coding runtime
(`claude`, `codex`, `pi`, `agy`, or a Claude-compatible fork) on that
machine directly—or select an optional named **Bot** configured on that
machine. Enter a prompt and press `⌘↩` to start.

If the composer footer is too narrow, Solax hides the machine name first
and then the project name. Select **⋯** to inspect hidden metadata.

## Settings editor tab

Press `⌘,` or select the top-right gear icon to open **Settings** as a
single deduplicated editor tab in the center pane while keeping the left
sidebar visible. A top **Search settings** bar filters the borderless
left table of contents across three groups:

- **General**: **Look** (theme, light/dark/system appearance, 11–18 pt
  font size, English or Simplified Chinese language) and **Server &
  profiles** (local server detection, URL, keychain token in
  `dev.austiecodes.solax`, and saved profiles in
  `~/Library/Application Support/solax/desktop/profiles.json`).
- **Workspace**: **Machines** (pairing approval, coding runtime probes,
  revoke), **Bots** (optional named personas with custom instructions,
  model, effort, and concurrency limits), **Projects** (machine folders
  and managed workspaces), and **Workflows** (saved scripts and runs).
- **History**: **Archived chats** (read-only history from earlier
  versions).

## Shortcuts & notifications

- `⌘N`: New session overlay
- `⌘K`: Command Center (sessions, projects, bots, settings, actions)
- `⌘,`: Open Settings editor tab
- `⌘B`: Toggle left sidebar
- `⌥⌘B`: Toggle right panel
- `⌘[` / `⌘]`: Back and forward in the center pane
- `⌘W`: Close active editor tab
- `⇧⌘L`: Toggle dark mode
- `⌘R`: Reload server state

The app saves window preferences, tabs, panel state, and unread items in
`app.json` next to `profiles.json`. Finished or failed tasks and runs
mark unread when you are not viewing them, send macOS notifications when
the window is inactive, and update the Dock badge from **Needs you**.

## Code map

Each layer can import only the layers below it. `layers_test.go` checks
these rules for all packages, tests included.

| Package | Contents | Can import |
| --- | --- | --- |
| `main` | `main.go`: the composition root. It opens the data, creates the shell and features, wires Settings panels, and registers overlays. `connector.go`: startup, connection, profile switch, and quit | everything |
| `internal/data/*` | I/O and state that stays after a frame. `remote`: the copy of the server. `remote/remotetest`: sample server data for tests. `profile`: profiles and keychain tokens. `local`: `app.json`. `inbox`: unread tasks and runs. `work`: sorts tasks and runs into Needs you, Working, and the rest | `pkg/*`, other `data/*`. No UI |
| `internal/kit/*` | shared presentation. `theme`, `icon`, `text`, `widget` (controls, page and embedded layouts, `Confirm`), `transcript` (session events to blocks) | MyGo, `locales`, `pkg/protocol`, `pkg/command`, `actions`, `route`, other `kit/*` |
| `internal/shell` | the window, `Main` and `Detail` panes, tabs, sidebar, topbar, statusbar, menus, notifications, and badge | MyGo, `locales`, `pkg/protocol`, `data`, `kit`, `actions`, `route` |
| `internal/feature/*` | one package per feature: `home`, `projects`, `tasks`, `workflows`, `bots`, `machines`, `chat`, `settings`, `launcher`, and `activity` | MyGo, `locales`, `pkg/*`, `data`, `kit`, `actions`, `route` |
| `internal/actions` | the list of actions (menu bar, shortcuts, tooltips) | standard library only |
| `internal/route` | route paths and query builders, for example `route.Home`, `route.Task(id)`, `route.Bot(id)`, `route.SettingsSection(s)` | standard library only |

Rules:

- The shell does not know the features, and a feature does not import
  the shell or another feature. Features plug in through `Shell` (`Add`,
  `AddSidebarView`, `AddOverlay`, `Handle`, `OnRoute`) and through
  `settings.Page.AddPanel` from `main.go`.
- Features keep their screen state and clear it in `Reset()`. `main`
  calls each `Reset()` when the profile changes.
- `locales/`: `en.json` and `zh-Hans.json`. Add new messages in both
  files, then run `mygo generate` to write `locales/catalog_gen.go`.

Run from this directory:

```sh
go run .                                                      # run it
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.15 dev     # run with hot reload
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.15 build   # build/darwin-arm64/Solax.app
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.15 generate # locales/catalog_gen.go
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.15 vet     # Go vet + MyGo 1.0 UI checks
go vet ./... && CGO_ENABLED=0 go test ./...
SOLAX_SHOTS=../../tmp/shots go test -run TestShots .          # draw each page to a PNG
```

Use the `mygo` version that `go.mod` pins. `go.mod` omits a `tool`
directive so all Go version switchers can parse it.

## Credits

The look follows flat native workbench styling with neutral grays, a
clean composer, and a VS Code-style Settings editor tab.

The code started from [Kero](https://github.com/egoist/kero) by EGOIST,
the author of MyGo (MIT), using its theme system, status icons, command
palette, confirm dialog, and notification patterns.
