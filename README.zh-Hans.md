# Solax

[English](README.md) | 简体中文 | [繁體中文](README.zh-Hant.md)

Solax 可以在你的机器上运行编码运行时和 Bot。

打开项目，直接使用同一台机器上的编码运行时（`claude`、`codex`、`pi`、`agy` 或兼容分支）启动会话，或选择带有自定义指令和默认配置的可选命名 Bot。会话可以直接在项目中工作、向其他运行时或 Bot 委派任务，也可以提出工作流。结果会返回发起委派的会话。

Solax 借鉴了 [Multica](https://multica.ai)、[Alma](https://alma.now)、[Kero](https://kero.sh) 等优秀应用的设计。

感谢 EGOIST 和 [MyGo](https://github.com/egoist/mygo) 的贡献者。借助 MyGo，我们可以完全用 Go 编写 Solax 的原生 macOS 界面。

> **状态**：早期开发中。**后续版本会有不兼容的变更。**

## 工作原理

Solax 有四个部分。一个可执行文件 `solax` 运行服务器、守护进程和 CLI。桌面应用是单独的可执行文件。

| 部分 | 命令 | 作用 |
| --- | --- | --- |
| 服务器 | `solax server run` | 保存所有状态并路由消息。不含 LLM 逻辑。 |
| 守护进程 | `solax daemon run` | 在每台机器上运行。启动编码运行时，并把它们的输出转换成统一的事件格式。你的代码和凭据留在机器上。 |
| CLI | `solax` | 给人和会话用的客户端命令。 |
| 桌面应用 | [`apps/desktop`](apps/desktop/README.md) | 原生 macOS 应用，用 Go 编写。 |

```text
 Desktop / CLI ──► Server ◄── Daemon (machine A) ──► Claude Code, Codex, pi
                          ◄── Daemon (machine B) ──► Claude Code, Codex, pi
```

守护进程主动连接服务器，所以机器不需要开放端口。

## 快速开始

你需要 Go 1.27 或更高版本，并且 `PATH` 或常见的安装目录（`~/.local/bin`、Homebrew、nvm、bun）中至少有一个 Agent CLI（`claude`、`codex` 或 `pi`）。

安装 CLI：

```sh
go install ./cmd/solax
```

在本机运行服务器和守护进程：

```sh
solax setup local
```

你可以随时再次运行这个命令，它只会补上缺少的部分。

守护进程会在它所在的机器上自行查找编码运行时（`claude`、`codex`、`pi`、`agy`），并每 30 秒重新查找一次已安装、更新或移除的 CLI。`solax machine list` 会显示它们。

将机器上的目录添加为项目：

```sh
solax project add app ~/src/app --desc "The web app: Go API and React UI"
```

无需先创建 Bot，你可以直接使用项目所在机器上已就绪的编码运行时启动会话。

在桌面应用中，点击主页的**新建会话**（或按 ⌘N），选择 **app** 和编码运行时（或可选 Bot），输入消息后点击**启动会话**。每个会话都有独立的历史记录。同一项目的会话共享文件，请让并行任务分别编辑不同的文件。

使用 CLI 启动会话时，传入 `--project` 即可自动使用项目所在机器上的第一个就绪运行时，也可以用 `--runtime` 或 `--bot` 显式指定。CLI 将会话 ID 写入标准错误输出。每行输入一条消息，按 Ctrl+C 断开连接。要继续工作，请将 `T-1` 换成公开会话 ID，或 `solax task list` 显示的任务 ID 或编号。

```sh
solax chat --project app "Fix the login bug"
solax chat --project app --runtime claude "Add a regression test"
solax chat --session T-1 "Check edge cases"
```

如果需要可复用的自定义指令、模型、推理强度或并发上限，可以创建可选的命名 **Bot**：

```sh
solax bot add coder --runtime pi
solax bot add reviewer --runtime claude \
    --desc "Reviews Go code and finds bugs"
```

Bot 名称可以包含中文、空格和表情符号，区分大小写。同一台机器上的 Bot 不能重名。命令行中请用引号括起含空格的名称，例如 `solax bot add 'Go Reviewer' --runtime codex`。如果多台机器上有同名 Bot，请用 `solax bot list` 查找目标机器上的 Bot ID，再用该 ID 启动会话、派发任务、编辑或删除 Bot。

用 `--desc` 说明 Bot 的专长，方便人和会话选择协作者。指令（`--instructions` 或 `--instructions-file`）是 Bot 的系统提示词，位于 Solax 角色提示词之后，属于可选项。用 `solax bot edit reviewer --instructions-file review.md` 修改；修改后启动的会话会使用新的文本。其他选项：`--machine`（默认：本机）、`--model`、`--effort`、`--option KEY=VALUE`（运行时的选项，例如 `sandbox=danger-full-access`）和 `--max-concurrent`（见[并行运行任务](#并行运行任务)）。

也可以在后台派发任务，既可以直接指定 `--runtime`，也可以指定命名 Bot：

```sh
solax task send --runtime claude --project app "Find bugs in internal/auth"
solax task send reviewer --project app "Review the auth patch"
solax task list
solax task show <task-id>
solax task reply <task-id> "Fix the first bug"
solax task cancel <task-id>
```

运行 `task send` 时，若省略 `--project`，Solax 会在目标机器的 `~/.solax/projects` 中为任务新建一个项目。委派的任务默认沿用父会话的项目。要委派给另一台机器上的运行时或 Bot，请指定该机器上的项目。`task reply --steer` 会把文本加入正在运行的这一轮。`solax task events <task-id>` 会打印任务已保存的会话事件。

要实时跟踪所有动态，运行 `solax watch`。要查看 Bot 及其所在机器的 ID，运行 `solax recall --bot <id>`。请从 `--bot`、`--machine`、`--project` 和 `--message` 中选择一项，并传入完整 ID。

### 任务委派

守护进程会自动为 Claude Code、兼容分支、Codex、pi 和 Antigravity 加载内置的 Solax 插件或技能。服务器按会话授权。

- 你启动的会话可以委派任务、提出工作流，并管理自己创建的子任务和工作流。子任务看不到父会话的对话，请提供完整的任务说明。
- 子任务和工作流步骤可以在项目中工作，不能继续委派。只有工作流能回复它自己的步骤任务。
- 机器、Bot、项目和已保存的工作流由你管理。会话提出的工作流需经你批准后才能运行。

### 升级到数据库第 36 版

先完成正在运行的任务和工作流，停止服务器并备份 SQLite 数据库。请一起升级服务器、所有守护进程、CLI 和桌面应用。要退回旧版，请恢复备份。

第 36 版迁移将 `agents` 表重命名为 `bots`，为会话、任务和草稿增加 `target_kind`（`direct` 或 `bot`）以及显式的 `machine_id` 和 `runtime` 字段，并移除已退役的全局路由角色。已有 Bot 仍可在项目中使用，也支持无需创建 Bot 直接按编码运行时启动会话。旧对话保留在**设置 › 已归档对话**的只读历史中。

### 并行运行任务

每个 Bot 以及每台机器上的每个直连运行时，默认最多同时运行 4 个任务。同一并发槽的更多任务会保持 `queued`，有空闲会话时按顺序开始。其他 Bot 或运行时的任务不用等待。要修改一个 Bot 的并发上限：

```sh
solax bot edit reviewer --max-concurrent 2
```

`solax bot list` 在 `MAX` 列显示这个上限。上限按 Bot（或每台机器的每个直连运行时）独立计算；一台机器没有总上限。任务结束后，运行时进程会保留。达到上限又有新任务开始时，守护进程会关闭该并发槽中空闲时间最长的会话，之后再回复该任务时会自动恢复。

### 斜杠命令

以 `/` 开头的文本，如果 Agent 的运行时上报了这条命令，它就会被当作一条命令：

```sh
solax task reply T-1 /compact
```

如需独立的对话历史，请新建项目会话。需要交互式终端的命令会报错。

## 工作流

工作流是一个 TypeScript 脚本。服务器用同一个 `solax` 可执行文件为每个活跃的工作流启动独立进程。进程使用内置的纯 Go 引擎执行脚本，通过 [ACP 标准输入输出](api/workflow.md) 与服务器通信。无需安装 Node.js、npm 或额外的运行器。

脚本用 `wf.task` 启动任务，用 `wf.parallel` 让多个任务同时运行，用 `wf.ask` 向你提问。

运行器意外退出时，服务器最多自动重启运行器 3 次。恢复沿用原来的运行 ID 和截止时间，并按原来的顺序返回并行步骤的结果。脚本报错会直接结束运行。

从数据库 v25 升级到 v26 前，请先结束活跃的工作流。旧版本没有记录返回顺序。若仍在运行的工作流已有两个或更多完成或失败的步骤，恢复时会将该工作流标记为失败并保留历史。

```sh
solax workflow run review.ts --args '{"pkg":"internal/auth"}'
solax workflow list
solax workflow list <wfl-id>
solax workflow answer <wfl-id> --step <key> "<choice>" [--text "<note>"]
solax workflow answer <wfl-id> --step <key> --text "<answer>"
solax workflow cancel <wfl-id>
```

`solax workflow save review.ts` 以脚本的 `meta.name` 保存它。`solax workflow run --name <name>` 会再次运行它。`--resume <wfl-id>` 会启动一次新的运行，只复用匹配且成功的任务和回复结果。问题会重新提出，计时器会重新开始。只有本次运行创建的任务可以接收新回复。

项目中的 Agent 会通过 `solax-workflow` 技能提出工作流。请在桌面应用中检查脚本和参数，再从桌面批准或执行 `solax workflow approve <wfl-id>`。如需预览你自己发起的工作流，在 `solax workflow run` 后加上 `--preview`。

`meta.phases` 是脚本的计划，`wf.phase(title)` 开始其中的每个阶段。每次运行都会保存自己的计划：`solax workflow list <wfl-id>` 会打印它，桌面应用会把每个阶段显示为已完成、运行中、计划中、已跳过或未到达。

### Claude Code 的分支

一个 CLI 如果使用 Claude Code 的 stream-json，它就运行在 Claude Code 运行时上。在 `~/.solax/config.toml` 中添加一个这样的 CLI，或者让内置的 `claude` 指向另一个可执行文件；可执行文件的基本名称就是运行时名称。修改后重启守护进程。

```toml
[runtimes]
claude_compatible = [
  "mycc",                  # on the PATH
  "/opt/tools/other-cc",   # a path: the runtime is other-cc
  "~/bin/claude",          # the claude runtime uses this binary
]
```

### 运行时启动环境变量与二进制覆盖

可以为每台机器的守护进程持有的任意运行时单独配置启动环境变量和自定义二进制路径，而不影响守护进程自身或其他运行时。可以直接在桌面端的 **设置 › 机器 › 对应机器 › 编码运行时** 中点击运行时展开编辑并自动保存重载，或在该机器上通过 `~/.solax/config.toml`（权限 `0600`）与 `solax set runtime` 配置：

```bash
solax set runtime agy --env HTTPS_PROXY=http://127.0.0.1:7890 --env HTTP_PROXY=http://127.0.0.1:7890
solax set runtime claude --env HTTPS_PROXY=
solax daemon reload
```

```toml
[runtimes.config.agy]
binary = "~/bin/agy-wrap"         # 可选：覆盖二进制路径

[runtimes.config.agy.env]
HTTP_PROXY = "http://127.0.0.1:7890"
HTTPS_PROXY = "http://127.0.0.1:7890"
NO_PROXY = "10.0.0.0/8"
```

配置的环境变量会在运行时探测（版本与模型列表）和新启动会话中生效。当设置了 `HTTP_PROXY`、`HTTPS_PROXY` 或 `ALL_PROXY` 时，Solax 会自动将回环地址与 Solax 服务器地址加入 `NO_PROXY`。将某个变量设为空字符串可覆盖从宿主机继承的值。`solax config` 会自动脱敏代理账密和敏感环境变量。

## 语言

CLI 和桌面应用支持英文或简体中文。

- CLI：`solax set lang zh-Hans`（或 `en`，或 `auto`）。`auto` 依次跟随 `$SOLAX_LANG`、`$LC_ALL`、`$LC_MESSAGES` 和 `$LANG`。`$SOLAX_LANG` 优先于这个设置。Agent 会话始终使用英文。
- 桌面应用：设置 › 外观 › 语言。默认跟随系统。

## 添加另一台机器

服务器必须监听一个新机器能访问的地址。`solax setup local` 和 `solax server start` 只监听 `127.0.0.1:8740`；给它们加上 `--addr :8740` 以接受其他机器。

在新机器上，让 CLI 指向你的服务器，然后启动守护进程：

```sh
solax daemon start --server https://your-server:8740
```

守护进程会打印一个配对码。在一台有客户端令牌的机器上审批它：

```sh
solax machine approve <code>
```

## 桌面应用

桌面应用提供简洁的工作台界面，聚焦项目与会话。机器、Bot、项目、工作流与已归档对话等管理功能收纳在 VS Code 风格的**设置**编辑器标签页（⌘,）中。见 [`apps/desktop/README.md`](apps/desktop/README.md)。

```sh
cd apps/desktop
go run .
```

## 仓库结构

| 路径 | 内容 |
| --- | --- |
| `cmd/solax` | `solax` 可执行文件 |
| `internal/` | 服务器、守护进程、CLI、认证、Agent 运行时 |
| `pkg/` | 公共包：API 客户端、事件格式（IR）、线路协议 |
| `api/openapi.yaml` | REST API |
| `apps/desktop` | macOS 桌面应用 |
| `tools/` | 开发工具 |

## 开发

每次修改都必须通过以下检查：

```sh
go build ./...
go vet ./...
go test -race ./...
go run tools/stripcomments/main.go cmd internal pkg
```

Go、SQL、JS 和 TOML 源码中没有注释。最后一条命令会报告注释；`-write` 会删除它们。桌面应用的相关检查见 [`apps/desktop/README.md`](apps/desktop/README.md)。

提交信息使用 [Conventional Commits](https://www.conventionalcommits.org/)。

### SQLite 查询

在 [queries](internal/server/model/queries) 中修改 SQL。变更表结构时，新增[迁移文件](internal/server/model/migrations)。从仓库根目录运行以下命令，将 `schema.sql` 和生成的 `*.sql.go` 一起提交。

```sh
go generate ./internal/server/model
go test ./internal/server/model/... ./internal/server/service
```

业务时间列使用 `DATETIME NOT NULL`，sqlc 直接生成 `time.Time`。第 24 版迁移将毫秒时间戳转换为 UTC 文本，并将旧值 `0` 转换为 Go 零时间。升级前请备份数据库。旧版服务器无法打开升级后的数据库。

## 致谢

- [Multica](https://multica.ai)：服务器、本地守护进程和 CLI；Agent 使用和人相同的 CLI。
- 桌面应用使用 EGOIST 的 [MyGo 模块](https://github.com/egoist/mygo/blob/main/go.mod) 中的 `ui` 包构建界面，用 `i18n` 包管理翻译。
- [Kero](https://kero.sh)（EGOIST）：桌面布局、命令面板和主题。
- [Alma](https://alma.now)，以及其他优秀的应用。
