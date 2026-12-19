# Solax

[English](README.md) | 简体中文 | [繁體中文](README.zh-Hant.md)

Solax 是一个用于超级 Agent 工作流的应用。

你与一个 Agent 对话，即**超级 Agent**。它把任务派给运行在你机器上的编码 Agent（Claude Code、Codex 和 pi）。任务完成后，结果会回到超级 Agent，再由它回复你。

Solax 借鉴了 [Multica](https://multica.ai)、[Alma](https://alma.now)、[Kero](https://kero.sh) 等优秀应用的设计。

感谢 EGOIST 和 [MyGo](https://github.com/egoist/mygo) 的贡献者。借助 MyGo，我们可以完全用 Go 编写 Solax 的原生 macOS 界面。

> **状态**：早期开发中。**后续版本会有不兼容的变更。**

## 工作原理

Solax 有四个部分。一个可执行文件 `solax` 运行服务器、守护进程和 CLI。桌面应用是单独的可执行文件。

| 部分 | 命令 | 作用 |
| --- | --- | --- |
| 服务器 | `solax server run` | 保存所有状态并路由消息。不含 LLM 逻辑。 |
| 守护进程 | `solax daemon run` | 在每台机器上运行。启动 Agent CLI，并把它们的输出转换成统一的事件格式。你的代码和凭据留在机器上。 |
| CLI | `solax` | 给人和 Agent 用的客户端命令。 |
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

守护进程会在它所在的机器上自行查找 Agent CLI（claude、codex、pi），并每 30 秒重新查找一次已安装、更新或移除的 CLI。`solax machine list` 会显示它们。

设置一个超级 Agent 和一个工作 Agent：

```sh
solax agent add router --runtime pi --super
solax agent add reviewer --runtime claude \
    --desc "Reviews Go code and finds bugs" \
    --instructions-file review.md
```

Agent 名称可以包含中文、空格和表情符号，区分大小写。同一台机器上的 Agent 不能重名。命令行中请用引号括起含空格的名称，例如 `solax agent add 'Go Reviewer' --runtime codex`。如果多台机器上有同名 Agent，请用 `solax agent list` 查找目标机器上的 Agent ID，再用该 ID 派发任务、编辑或删除 Agent。

超级 Agent 根据 `--desc` 为任务选择 Agent，所以要写清楚。指令（`--instructions` 或 `--instructions-file`）是 Agent 的系统提示词：Agent 的会话会在 Solax 角色提示词之后收到它。指令是可选的。用 `solax agent edit reviewer --instructions-file review.md` 修改；修改后启动的会话会使用新的文本。其他选项：`--machine`（默认：本机）、`--model`、`--effort`、`--option KEY=VALUE`（运行时的选项，例如 `sandbox=danger-full-access`）和 `--max-concurrent`（见[并行运行任务](#并行运行任务)）。

设置一个项目，即 Agent 工作的目录：

```sh
solax project add app ~/src/app --desc "The web app: Go API and React UI"
```

超级 Agent 也根据 `--desc` 选择项目。超级 Agent 本身在 `~/.solax/super` 中工作。

与超级 Agent 对话：

```sh
solax chat "Review the auth package of the app project"
```

或者自己给 Agent 派一个任务：

```sh
solax task send reviewer --project app "Find bugs in internal/auth"
solax task list
solax task show <task-id>
solax task reply <task-id> "Fix the first bug"
solax task cancel <task-id>
```

不带 `--project` 时，Solax 会在 Agent 所在机器的 `~/.solax/projects` 中为任务新建一个项目。`task reply --steer` 会把文本加入正在运行的这一轮。`solax task events <task-id>` 会打印任务已保存的 Agent 事件。

要实时跟踪所有动态，运行 `solax watch`。要查看 Agent 及其所在机器的 ID，运行 `solax recall --agent <id>`。请从 `--agent`、`--machine`、`--project` 和 `--message` 中选择一项，并传入完整 ID。

### 并行运行任务

每个 Agent 默认最多同时运行 4 个任务。该 Agent 的更多任务会保持 `queued`，并在它有空闲会话时按顺序开始。其他 Agent 的任务不用等待。要修改一个 Agent 同时运行的任务上限：

```sh
solax agent edit reviewer --max-concurrent 2
```

`solax agent list` 在 `MAX` 列显示这个上限。上限是按 Agent 设置的；一台机器没有总上限。任务结束后，该任务的 Agent 进程会保留。当 Agent 已达到上限又有新任务开始时，守护进程会关闭该 Agent 空闲时间最长的会话。之后再回复该任务时，会恢复它的会话。

### 斜杠命令

以 `/` 开头的文本，如果 Agent 的运行时上报了这条命令，它就会被当作一条命令：

```sh
solax chat /new                       # 超级 Agent 开始一个新会话
solax task reply <task-id> /compact   # 压缩任务的上下文
```

`/new`（以及 `/clear` 和 `/reset`）只用于超级 Agent。`/compact` 对所有 Agent 都有效。运行时上报的技能和命令也可以用。需要交互式终端的命令会报错。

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

`solax workflow save review.ts` 以脚本的 `meta.name` 保存它。`solax workflow run --name <name>` 会再次运行它。`--resume <wfl-id>` 会启动一次新的运行，只复用匹配且成功的任务和回复结果。问题会重新提出，计时器会重新开始。只有本次运行创建的任务可以接收新回复。超级 Agent 会自己用 `solax-workflow` 技能编写并运行工作流。

`meta.phases` 是脚本的计划，`wf.phase(title)` 开始其中的每个阶段。每次运行都会保存自己的计划：`solax workflow list <wfl-id>` 会打印它，桌面应用会把每个阶段显示为已完成、运行中、计划中、已跳过或未到达。

### Claude Code 的分支

一个 CLI 如果使用 Claude Code 的 stream-json，它就运行在 Claude Code 运行时上。在 `~/.solax/config.yaml` 中添加一个这样的 CLI，或者让内置的 `claude` 指向另一个可执行文件；可执行文件的基本名称就是运行时名称。修改后重启守护进程。

```yaml
runtimes:
  claude_compatible:
    - mycc                  # 在 PATH 中
    - /opt/tools/other-cc   # 一个路径：运行时为 other-cc
    - ~/bin/claude          # claude 运行时使用这个可执行文件
```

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

桌面应用显示与超级 Agent 的聊天、所有任务的实时对话记录、你的 Agent 和你的机器。见 [`apps/desktop/README.md`](apps/desktop/README.md)。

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
