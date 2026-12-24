# Solax

[English](README.md) | [简体中文](README.zh-Hans.md) | 繁體中文

Solax 可以在你的機器上執行程式設計執行環境與 Bot。

開啟專案，直接使用同一台機器上的程式設計執行環境（`claude`、`codex`、`pi`、`agy` 或相容分支）啟動工作階段，或選擇附帶自訂指示與預設值的選用命名 Bot。工作階段可以直接在專案中工作、向其他執行環境或 Bot 委派任務，也可以提出工作流程。結果會傳回發起委派的工作階段。

Solax 借鏡了 [Multica](https://multica.ai)、[Alma](https://alma.now)、[Kero](https://kero.sh) 等優秀應用程式的設計。

感謝 EGOIST 和 [MyGo](https://github.com/egoist/mygo) 的貢獻者。有了 MyGo，我們可以完全用 Go 撰寫 Solax 的原生 macOS 介面。

> **狀態**：早期開發中。**後續版本會有不相容的變更。**

## 運作方式

Solax 有四個部分。一個執行檔 `solax` 執行伺服器、守護程式和 CLI。桌面應用程式是單獨的執行檔。

| 部分 | 命令 | 作用 |
| --- | --- | --- |
| 伺服器 | `solax server run` | 保留所有狀態並路由訊息。不含 LLM 邏輯。 |
| 守護程式 | `solax daemon run` | 在每台機器上執行。啟動程式設計執行環境，並將它們的輸出轉換成統一的事件格式。你的程式碼和憑證留在機器上。 |
| CLI | `solax` | 給人和工作階段用的用戶端命令。 |
| 桌面應用程式 | [`apps/desktop`](apps/desktop/README.md) | 原生 macOS 應用程式，以 Go 撰寫。 |

```text
 Desktop / CLI ──► Server ◄── Daemon (machine A) ──► Claude Code, Codex, pi
                          ◄── Daemon (machine B) ──► Claude Code, Codex, pi
```

守護程式主動連線到伺服器，所以機器不需要開放連接埠。

## 快速入門

你需要 Go 1.27 或更新版本，並且 `PATH` 或常見的安裝資料夾（`~/.local/bin`、Homebrew、nvm、bun）中至少有一個 Agent CLI（`claude`、`codex` 或 `pi`）。

安裝 CLI：

```sh
go install ./cmd/solax
```

在本機執行伺服器和守護程式：

```sh
solax setup local
```

你可以隨時再次執行這個命令，它只會補上缺少的部分。

守護程式會在它所在的機器上自行尋找程式設計執行環境（`claude`、`codex`、`pi`、`agy`），並每 30 秒重新尋找一次已安裝、更新或移除的 CLI。`solax machine list` 會顯示它們。

將機器上的資料夾新增為專案：

```sh
solax project add app ~/src/app --desc "The web app: Go API and React UI"
```

無須先建立 Bot，即可直接使用專案所在機器上就緒的執行環境啟動工作階段。

在桌面應用程式中點擊首頁的**新建工作階段**（或按 ⌘N），選取 **app** 與執行環境（或選用 Bot），輸入訊息後啟動工作階段。每個工作階段都有獨立的歷程記錄。同一專案的工作階段共用檔案，請讓並行任務分別編輯不同的檔案。

使用 CLI 啟動工作階段時，傳入 `--project` 即可自動選取專案所在機器上的第一個就緒執行環境，也可以用 `--runtime` 或 `--bot` 明確指定。CLI 將工作階段 ID 寫入標準錯誤輸出。每行輸入一則訊息，按 Ctrl+C 中斷連線。若要繼續工作，請將 `T-1` 換成公開工作階段 ID，或 `solax task list` 顯示的任務 ID 或編號。

```sh
solax chat --project app "Fix the login bug"
solax chat --project app --runtime claude "Add a regression test"
solax chat --session T-1 "Check edge cases"
```

若需要可重複使用的自訂指示、模型、推理強度或並行上限，可以建立選用的命名 **Bot**：

```sh
solax bot add coder --runtime pi
solax bot add reviewer --runtime claude \
    --desc "Reviews Go code and finds bugs"
```

Bot 名稱可以包含中文、空格和表情符號，區分大小寫。同一台機器上的 Bot 不能重名。在命令列中，請用引號括住含空格的名稱，例如 `solax bot add 'Go Reviewer' --runtime codex`。如果多台機器上有同名 Bot，請用 `solax bot list` 找出目標機器上的 Bot ID，再用該 ID 啟動工作階段、指派任務、編輯或刪除 Bot。

用 `--desc` 說明 Bot 的專長，方便人與工作階段選擇協作者。指示（`--instructions` 或 `--instructions-file`）是 Bot 的系統提示詞，位於 Solax 角色提示詞之後，屬於選用項目。用 `solax bot edit reviewer --instructions-file review.md` 修改；修改後啟動的工作階段會使用新的文字。其他參數：`--machine`（預設：本機）、`--model`、`--effort`、`--option KEY=VALUE`（執行環境的選項，例如 `sandbox=danger-full-access`）和 `--max-concurrent`（見[並行執行任務](#並行執行任務)）。

也可以在背景派發任務，既可以直接指定 `--runtime`，也可以指定命名 Bot：

```sh
solax task send --runtime claude --project app "Find bugs in internal/auth"
solax task send reviewer --project app "Review the auth patch"
solax task list
solax task show <task-id>
solax task reply <task-id> "Fix the first bug"
solax task cancel <task-id>
```

執行 `task send` 時，若省略 `--project`，Solax 會在目標機器的 `~/.solax/projects` 中為任務新建一個專案。委派的任務預設沿用父工作階段的專案。若要委派給另一台機器上的執行環境或 Bot，請指定該機器上的專案。`task reply --steer` 會把文字加入正在執行的這一回合。`solax task events <task-id>` 會列印任務已儲存的工作階段事件。

要即時追蹤所有動態，執行 `solax watch`。要查看 Bot 及其所在機器的 ID，執行 `solax recall --bot <id>`。請從 `--bot`、`--machine`、`--project` 和 `--message` 中選擇一項，並傳入完整 ID。

### 任務委派

守護程式會自動為 Claude Code、相容分支、Codex、pi 和 Antigravity 載入內建的 Solax 外掛程式或技能。伺服器依工作階段授權。

- 你啟動的工作階段可以委派任務、提出工作流程，並管理自己建立的子任務和工作流程。子任務看不到父工作階段的對話，請提供完整的任務說明。
- 子任務和工作流程步驟可以在專案中工作，無法繼續委派。只有工作流程能回覆它自己的步驟任務。
- 機器、Bot、專案和已儲存的工作流程由你管理。工作階段提出的工作流程需經你核准後才能執行。

### 升級至資料庫第 36 版

先完成執行中的任務和工作流程，停止伺服器並備份 SQLite 資料庫。請一併升級伺服器、所有守護程式、CLI 和桌面應用程式。若要退回舊版，請還原備份。

第 36 版移轉將 `agents` 資料表重新命名為 `bots`，為工作階段、任務與草稿新增 `target_kind`（`direct` 或 `bot`）以及明確的 `machine_id` 與 `runtime` 欄位，並移除已退役的全域路由角色。既有的 Bot 仍可在專案中使用，亦支援不建立 Bot 直接依執行環境啟動工作階段。舊對話保留在**設定 › 已封存的對話**中供唯讀查閱。

### 並行執行任務

每個 Bot 以及每台機器上的每個直連執行環境，預設最多同時執行 4 個任務。同一並行槽的更多任務會保持 `queued`，在有閒置工作階段時依序開始。其他 Bot 或執行環境的任務不用等待。要修改一個 Bot 的並行上限：

```sh
solax bot edit reviewer --max-concurrent 2
```

`solax bot list` 在 `MAX` 欄顯示這個上限。上限依 Bot（或每台機器的每個直連執行環境）獨立計算；一台機器沒有總上限。任務結束後，執行環境處理程序會保留。達到上限又有新任務開始時，守護程式會關閉該並行槽中閒置時間最長的工作階段，之後再回覆該任務時會自動恢復。

### 斜線指令

以 `/` 開頭的文字，如果 Agent 的執行環境回報了這條指令，它就會被視為指令：

```sh
solax task reply T-1 /compact
```

若要使用獨立的對話歷程，請建立新的專案工作階段。需要互動式終端機的指令會回報錯誤。

## 工作流程

工作流程是一個 TypeScript 腳本。伺服器使用同一個 `solax` 執行檔為每個執行中的工作流程啟動獨立行程。行程使用內建的純 Go 引擎執行腳本，透過 [ACP 標準輸入輸出](api/workflow.md) 與伺服器通訊。無須安裝 Node.js、npm 或額外的執行器。

腳本用 `wf.task` 啟動任務，用 `wf.parallel` 讓多個任務同時執行，用 `wf.ask` 向你提問。

執行器意外結束時，伺服器最多自動重啟執行器 3 次。復原時沿用原來的執行 ID 和截止時間，並依原來的順序傳回並行步驟的結果。腳本發生錯誤時會直接結束執行。

從資料庫 v25 升級到 v26 前，請先結束執行中的工作流程。舊版未記錄傳回結果的順序。若執行中的工作流程已有兩個以上完成或失敗的步驟，復原時會將該工作流程標記為失敗並保留歷程。

```sh
solax workflow run review.ts --args '{"pkg":"internal/auth"}'
solax workflow list
solax workflow list <wfl-id>
solax workflow answer <wfl-id> --step <key> "<choice>" [--text "<note>"]
solax workflow answer <wfl-id> --step <key> --text "<answer>"
solax workflow cancel <wfl-id>
```

`solax workflow save review.ts` 以腳本的 `meta.name` 儲存它。`solax workflow run --name <name>` 會再次執行它。`--resume <wfl-id>` 會啟動一次新的執行，只重用符合條件且成功的任務和回覆結果。系統會重新提問並重新計時。只有本次執行建立的任務可以接收新回覆。

專案中的 Agent 會透過 `solax-workflow` 技能提出工作流程。請在桌面應用程式中檢查腳本和參數，再從桌面核准或執行 `solax workflow approve <wfl-id>`。若要預覽你自己提出的工作流程，在 `solax workflow run` 後加上 `--preview`。

`meta.phases` 是腳本的計畫，`wf.phase(title)` 開始其中的每個階段。每次執行都會儲存自己的計畫：`solax workflow list <wfl-id>` 會印出它，桌面應用程式會把每個階段顯示為已完成、執行中、計畫中、已跳過或未到達。

### Claude Code 的分支

一個 CLI 如果使用 Claude Code 的 stream-json，它就執行在 Claude Code 執行環境上。在 `~/.solax/config.toml` 中新增一個這樣的 CLI，或讓內建的 `claude` 指向另一個執行檔；執行檔的主檔名就是執行環境名稱。變更後請重新啟動守護程式。

```toml
[runtimes]
claude_compatible = [
  "mycc",                  # on the PATH
  "/opt/tools/other-cc",   # a path: the runtime is other-cc
  "~/bin/claude",          # the claude runtime uses this binary
]
```

### 執行環境啟動環境變數與執行檔覆寫

可以為每台機器的守護程式持有的任意執行環境單獨設定啟動環境變數與自訂執行檔路徑，而不影響守護程式本身或其他執行環境。可以直接在桌面應用程式的 **設定 › 機器 › 對應機器 › 編碼執行環境** 中點擊執行環境展開編輯並自動儲存重載，或在該機器上透過 `~/.solax/config.toml`（權限 `0600`）與 `solax set runtime` 設定：

```bash
solax set runtime agy --env HTTPS_PROXY=http://127.0.0.1:7890 --env HTTP_PROXY=http://127.0.0.1:7890
solax set runtime claude --env HTTPS_PROXY=
solax daemon reload
```

```toml
[runtimes.config.agy]
binary = "~/bin/agy-wrap"         # 選用：覆寫執行檔路徑

[runtimes.config.agy.env]
HTTP_PROXY = "http://127.0.0.1:7890"
HTTPS_PROXY = "http://127.0.0.1:7890"
NO_PROXY = "10.0.0.0/8"
```

設定的環境變數會在執行環境偵測（版本與模型清單）及新啟動工作階段中生效。當設定了 `HTTP_PROXY`、`HTTPS_PROXY` 或 `ALL_PROXY` 時，Solax 會自動將迴路位址與 Solax 伺服器主機加入 `NO_PROXY`。將某個變數設為空字串可覆寫自宿主機繼承的值。`solax config` 會自動遮蔽代理憑證與敏感環境變數。

## 語言

CLI 和桌面應用程式支援英文或簡體中文。

- CLI：`solax set lang zh-Hans`（或 `en`，或 `auto`）。`auto` 依序跟隨 `$SOLAX_LANG`、`$LC_ALL`、`$LC_MESSAGES` 和 `$LANG`。`$SOLAX_LANG` 優先於這個設定。Agent 工作階段一律使用英文。
- 桌面應用程式：設定 › 外觀 › 語言。預設跟隨系統。

## 新增另一台機器

伺服器必須監聽一個新機器可以連線的位址。`solax setup local` 和 `solax server start` 只監聽 `127.0.0.1:8740`；給它們加上 `--addr :8740` 以接受其他機器。

在新機器上，讓 CLI 指向你的伺服器，然後啟動守護程式：

```sh
solax daemon start --server https://your-server:8740
```

守護程式會列印一個配對碼。在一台有用戶端權杖的機器上核准它：

```sh
solax machine approve <code>
```

## 桌面應用程式

桌面應用程式提供簡潔的工作台介面，聚焦專案與工作階段。機器、Bot、專案、工作流程與已封存的對話等管理功能收納在 VS Code 風格的**設定**編輯器分頁（⌘,）中。見 [`apps/desktop/README.md`](apps/desktop/README.md)。

```sh
cd apps/desktop
go run .
```

## 儲存庫結構

| 路徑 | 內容 |
| --- | --- |
| `cmd/solax` | `solax` 執行檔 |
| `internal/` | 伺服器、守護程式、CLI、驗證、Agent 執行環境 |
| `pkg/` | 公開套件：API 用戶端、事件格式（IR）、線路協定 |
| `api/openapi.yaml` | REST API |
| `apps/desktop` | macOS 桌面應用程式 |
| `tools/` | 開發工具 |

## 開發

每次變更都必須通過下列檢查：

```sh
go build ./...
go vet ./...
go test -race ./...
go run tools/stripcomments/main.go cmd internal pkg
```

Go、SQL、JS 和 TOML 原始碼中沒有註解。最後一個命令會回報註解；`-write` 會移除它們。桌面應用程式的相關檢查見 [`apps/desktop/README.md`](apps/desktop/README.md)。

提交訊息使用 [Conventional Commits](https://www.conventionalcommits.org/)。

### SQLite 查詢

在 [queries](internal/server/model/queries) 中修改 SQL。變更資料表結構時，新增[遷移檔案](internal/server/model/migrations)。從儲存庫根目錄執行下列命令，將 `schema.sql` 和產生的 `*.sql.go` 一起提交。

```sh
go generate ./internal/server/model
go test ./internal/server/model/... ./internal/server/service
```

業務時間欄位使用 `DATETIME NOT NULL`，sqlc 直接產生 `time.Time`。第 24 版遷移將毫秒時間戳記轉換為 UTC 文字，並將舊值 `0` 轉換為 Go 零時間。升級前請備份資料庫。舊版伺服器無法開啟升級後的資料庫。

## 致謝

- [Multica](https://multica.ai)：伺服器、本機守護程式和 CLI；Agent 使用和人相同的 CLI。
- 桌面應用程式使用 EGOIST 的 [MyGo 模組](https://github.com/egoist/mygo/blob/main/go.mod) 中的 `ui` 套件建立介面，用 `i18n` 套件管理翻譯。
- [Kero](https://kero.sh)（EGOIST）：桌面版面配置、命令面板和主題。
- [Alma](https://alma.now)，以及其他優秀的應用程式。
