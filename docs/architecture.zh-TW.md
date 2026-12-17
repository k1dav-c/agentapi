# 架構

[English](architecture.md) | 繁體中文

Tendyard 用單一 Go 執行檔 `agentapi` 分別執行 agent、協調主機與啟動 issue job。
實作上把程序控制、狀態與用戶端分開處理。

- **執行：**Native adapter 驅動 Claude Code、Codex、Pi 與 Antigravity CLI，每個 `agentapi server` 執行一個 agent。
- **狀態：**對話 emitter 保存用戶端讀取的狀態，搭配佇列與持久保存。
- **存取：**HTTP API、事件串流與內建聊天介面透過共用控制提供狀態。
- **協調：**hub 監看實例並派發 issue，主機上的 launcher 負責執行 job。

本指南說明實作架構；功能與用法見 [README](../README.zh-TW.md)。

## 目錄

- [Adapter 透過同一個對話 emitter 回報變動](#總覽)
- [套件分開處理傳輸、狀態與 HTTP](#儲存庫結構)
- [啟動時連接 agent 與 server，關閉時釋放資源](#啟動與關閉)
- [HTTP handler 呼叫對話並讀取 emitter](#http-伺服器)
- [Native adapter 把各 agent 協定轉成共用事件](#native-transport)
  - [本機代理讓供應商金鑰不必進入 agent 環境](#模型供應商)
- [Emitter 保存對話狀態並通知訂閱者](#事件與對話狀態)
- [佇列依 agent 是否就緒依序送出訊息](#訊息佇列)
- [持久保存的狀態在重新啟動後還原對話與 hub 紀錄](#持久保存)
- [重新啟動前先驗證替換程式，再交接工作](#重新啟動與更新)
- [Server 在 agent 之外管理一個共用 shell](#shell-終端機)
- [檔案端點在範圍與大小限制內讀取工作目錄](#檔案)
- [存取控制保護 agent 已具備的操作能力](#安全模型)
  - [子程序保留登入設定，但移除父工作階段的秘密資訊](#子行程環境)
- [內建聊天介面與其他用戶端使用相同 HTTP API](#聊天介面)
- [套件、介面與端對端測試分別驗證不同邊界](#測試)
- [共用介面約定讓 agent 與用戶端彼此獨立](#設計原則)

<a id="總覽"></a>

## Adapter 透過同一個對話 emitter 回報變動

```mermaid
flowchart TB
  chat["聊天介面 (/chat)"]
  tools["腳本、機器人、其他 agent"]
  subgraph server["agentapi server"]
    http["HTTP 伺服器<br/>lib/httpapi"]
    queue["訊息佇列"]
    emitter["EventEmitter<br/>lib/convstate"]
    db[("狀態資料庫<br/>lib/statedb")]
    shell["Shell 終端機<br/>lib/shellterm"]
    native["Native<br/>lib/native"]
    sessions["先前的工作階段、sub agent、花費<br/>lib/sessions"]
  end
  proto["claude -p, codex app-server,<br/>pi --mode rpc, agy acp"]
  chat -- "HTTP、SSE" --> http
  tools -- "HTTP、SSE" --> http
  http --> queue --> native
  http --> native
  http --> shell
  http <-- "狀態、事件" --> emitter
  emitter --> db
  native --> proto
  native -. "更新" .-> emitter
  http --> sessions
  proto -. "工作階段紀錄" .-> sessions
```

伺服器透過 `native.Conversation` 驅動 agent，對話把變更回報給事件發送器（emitter）。處理常式
呼叫對話，從 emitter 讀取狀態。

<a id="儲存庫結構"></a>

## 套件分開處理傳輸、狀態與 HTTP

| 路徑 | 內容 |
| --- | --- |
| `main.go`、`cmd/` | Cobra CLI：`server`（旗標、agent 類型、啟動 agent、訊號、原地重新啟動）、`list`（已登記的 Tendyard 和它們的摘要）、`hub`（`serve`：hub；`join`、`leave`、`status`：設定檔和執行中 Tendyard 的 hub webhook）、`restart`（讓已登記的 Tendyard 原地重新啟動）、`update`（會驗證 checksum 的自我更新）、`account`（[帳號](#帳號)的 `add`、`list`、`remove`），以及 `host`（`cmd/host`：issue 派工的 launcher，`serve`、`status`，以及安裝與移除 systemd user service 的 `install`、`uninstall`，另有 job 執行的隱藏指令 `git-credential`、`gh-token`） |
| `lib/httpapi/` | HTTP 伺服器：路由與處理常式、佇列、token 驗證、CORS、事件串流、檔案／終端機／webhook 端點；由它把下面三個套件接起來 |
| `lib/httpmw/` | 伺服器和 hub 共用的 HTTP 元件：`Host` 檢查與 `--allowed-hosts`、`--allowed-origins`、`--bind` 的解析、跨來源防護、壓縮，以及嵌入的聊天介面的檔案伺服器（`lib/httpmw/chat/`） |
| `lib/convstate/` | 用戶端讀取的對話狀態，不碰 HTTP：`EventEmitter`（變更以 epoch 和 seq 編號、訂閱與重播）、它推導出的任務和摘要、伺服器最後回報的佇列，以及它把每個變更交給的 `Persister` |
| `lib/webhook/` | Webhook 傳送（`Dispatcher`：佇列、重試、簽章、心跳、public URL 中的 `{ip}`），以及把 emitter 的事件轉成 webhook 事件的 observer（`Observe`，透過 `Source`） |
| `lib/workspacefs/` | 檔案檢視器從工作目錄讀取的內容（`Dir`），以及以絕對路徑讀取的暫存目錄（`TempDirs`）：檔案文字、透過 git 取得的 diff、HTML 預覽、要提供的檔案（圖片、PDF）、路徑搜尋；拒絕的請求是 `Error`，由 `lib/httpapi` 依它的種類轉成狀態碼 |
| `lib/gitdraft/` | Explorer 的 Changes 分頁：工作目錄所在儲存庫尚未 commit 的變更（讀取時不執行儲存庫設定的任何東西），以及 agent 的 CLI 以 headless 方式據此擬出的 commit 訊息或 pull request 說明（`Drafter`、`Agent`：`Claude`、`Codex`、`Demo`） |
| `lib/conversation/` | 共用型別（以 `conv` 匯入）：訊息、角色、狀態與錯誤等級，以及 agent 的對話（`lib/native`）回報變更的 `Emitter` |
| `lib/transcript/` | 結構化對話的型別：結構化訊息與其內容區塊、時間軸事件 |
| `lib/agentlog/` | 各 agent 工作階段紀錄的格式，一種 agent 一個套件（`claudelog`、`codexlog`、`pilog`）：紀錄型別、解析成結構化訊息與時間軸事件的 parser（adapter 也使用）、prompt 與注入內容的辨識、模型呼叫與檔案配置；另有 `MessageEvents`（由結構化訊息產生時間軸事件，`pi` 和 `agy` adapter 使用）、逐行讀取、增量檔案索引和格式變動警告 |
| `lib/sessions/` | 伺服器持有的 `Store` 讀取目錄中先前的工作階段與對話（`history.go`）、sub agent（`subagents.go`）及花費（`cost.go`；加總在 `cost_sum.go`，呼叫的計價在 `cost_price.go`） |
| `lib/pricing/` | 每百萬 tokens 的模型價格（內建 `prices.json` 與 `--prices` 檔案），以及單次呼叫的花費計算 |
| `lib/native/` | Native transport：`Conversation`、`Adapter` 與 `Sink` 的約定、請求、設定、用量、登入、暫停佇列的狀態（`hold.go`：用量限制停下的回合或等待重試的失敗回合）、它的 `Policy`（`policy.go`：繼續、重試與重新啟動的間隔）、`ClassifyFailure`（失敗回合的停止原因），以及切換模型供應商（`provider.go`）和帳號（`account.go`） |
| `lib/agentstate/` | Native agent 回報、API 提供的值：功能、登入、設定、用量、請求、用量限制停止與重試等待，以及 `ConversationState`（observer 整份收到的對話狀態），連同重新啟動後保留的 `StoredState`。它是末端套件（只用 huma 和 `lib/util`），提供這些值的套件因此不必依賴 `lib/native` |
| `lib/native/claude`、`codex`、`pi`、`agy` | 每種 agent 協定各一個 adapter |
| `lib/provider/` | agent 可以用來取代自己供應商的[模型供應商](#模型供應商)：`Provider` 和它的檢查、模型價格（`prices.go`：`ModelPrice`、`PriceTable`、`Source.Prices`）、`Source`（設定檔的 `providers` 區段，有變動就重新讀取，接著是 hub 的；供應商列出的模型保留 10 分鐘），以及 `HubSync`：每分鐘向 hub 取得供應商，以 hub 的 secret 加密（`Seal`、`Open`） |
| `lib/providerproxy/` | agent 呼叫模型供應商時經過的[供應商代理](#模型供應商)，讓 agent 永遠拿不到金鑰：從第一次 `Endpoint` 起在 `127.0.0.1` 上監聽，每個行程一個 token，把 `/<id>/anthropic/…` 和 `/<id>/openai/…` 帶上金鑰轉送給供應商，並記錄每個供應商過去一小時的狀況 |
| `lib/accounts/` | Claude Code 和 Codex 可以使用的[帳號](#帳號)：每個帳號是 `~/.agentapi/accounts/<agent>/` 下的一個目錄，agent 自己的目錄是 `default`；建立帳號並連結共用的部分（`Store.Add`、`Link`；`POST /accounts` 用的 `Store.Create` 只建立新帳號）、列出帳號與是否已登入、移除帳號、以某個帳號啟動 agent 的變數（`Env`），以及用量限制後的下一個帳號（`Next`） |
| `lib/providerlog/` | 供應商帳本，設定檔旁的 `provider-ledger.jsonl`：記錄每個 Claude Code 或 Codex 工作階段從什麼時候起用哪個[模型供應商](#模型供應商)，Claude Code 的呼叫靠它歸到供應商 |
| `lib/native/agentio` | 這些 adapter 執行 agent 時共用的部分：行程與它的迴圈（`Host`）、寫入 stdin、把回應對應到等待中的請求、agent 請求的回答進度（`Answer`）、寬鬆解碼與協定變動警告、快照節流、記錄回合的 `TurnGate`（是否有回合在跑、回合編號、是否被中斷），以及 `pi` 和 `agy` adapter 共用的骨架 `Session`：行程與它的迴圈、agent 是否已啟動或已結束、回合、輸出結束時的處理、先中斷進行中回合再關閉，以及快照與中斷逾時的喚醒；各 adapter 用 `SessionHooks` 接上自己的協定 |
| `lib/native/jsonrpc` | `codex` 和 `agy` adapter 使用的 JSON-RPC 2.0：訊息格式，以及送出請求、通知與回應，並把回應對應到等待中請求的 `Client` |
| `lib/native/demo` | `native-demo`，開發聊天介面用的模擬 agent |
| `lib/native/nativetest` | 測試用、可以寫腳本控制的假 adapter |
| `lib/native/procutil` | 子行程：行程群組（process group）與正常關閉流程 |
| `lib/statedb/` | `--state-db` 的 SQLite 持久保存 |
| `lib/instanceapi/` | Tendyard 和同時監看多個實例的用戶端之間的約定：它是誰（`WebhookInstance`，出現在 webhook 事件、摘要和登記檔中，含它的 `AgentType`）、它的摘要、webhook 的外層格式和簽章（`Sign`、`Verify`、`SignRequest`、`SignRequestAt`），hub 對每個實例顯示的狀態（`StateOf`）、hub 支援的最舊 Tendyard 版本（`MinSupportedVersion`，頁面上的 `hubLimits.min_instance_version`，更舊的標為 unsupported），以及 Tendyard 執行的 agent 和它們的名稱與顯示名稱（`Agents`），由 `cmd/server`、`lib/host` 和 `lib/dispatch` 共用。它只匯入 `lib/agentstate` 和 `lib/util` |
| `lib/hub/` | `agentapi hub serve`，建立在 `lib/instanceapi` 和 `lib/httpmw` 上，不經過伺服器：實例、頁面上設定的群組和釘選、每個實例這一列顯示的內容最近一次變動的時間，以及 hub 看到它工作的區段（`store.go`、`work.go`，由 `store_db.go` 保存在 hub 的資料庫；store 是狀態機，解鎖後送出有型別的變動，`changes.go`，活動、派工的 sighting（`sightings.go`）、推播和瀏覽器都訂閱它）、由 `activity_follow.go` 把 store 的變動交給活動（`lib/hub/activity`）、我的最愛提示（`favorites.go`，`GET`／`PUT /api/favorites`，屬於 hub 的設定，保存在資料庫）、把模型供應商（`lib/hub/providers`）加密交給 Tendyard 的 `POST /api/providers/sync`（`providers_sync.go`）、傳輸型別的 schema（`schema.go`、`hub-schema.json`，給頁面的型別用）、有簽章的 webhook 接收端（`webhook.go`）、每個實例的摘要串流（`watch.go`）、登入、路由與維護用的 ticker（`hub.go`）、資料庫，以及拒絕資料庫之前的 JSON 檔案（`storage.go`）、實例的 API（`instances_api.go`）、瀏覽器的事件串流（`events.go`），以及到實例的代理（`proxy.go`），主機怎麼加入（`join.go`：`GET /api/join` 和啟動 log 列出的位址），以及對已訂閱裝置的 Web Push（`push.go`，負責送出的 pusher；`push_store.go`，金鑰和裝置；`push_api.go`，`/api/push` 和 `/api/push/devices`；每台裝置的設定在 `push_prefs.go`；notifier 在 `push_notify.go`：依 store 的變動推播需要你處理的事和完成的任務，依派工的變動推播 issue 的工作）；使用說明見 [hub.zh-TW.md](hub.zh-TW.md) |
| `lib/dispatch/` | hub 的 issue 派工，由 `lib/hub` 掛上：有 launcher 回報的主機（`host.*` 事件；主機名稱綁定第一次帶來的 launcher token）、job 與各次 run 的花費（任務數來自 `task.*` 事件；金額與工作時間來自 hub 讀到的 run 的 Tendyard，`Saw`）和最近 50 則送給 agent 的訊息（`send`，來自 hub 的頁面、review 或 `/agent` 留言）、`POST /api/dispatch`（`start` 在 job 進入 `starting` 時就回應，hub 在背景呼叫 launcher，並記下這次啟動直到有結果；沒收到回應時從主機下一次回報接回）、GitHub App，經由 `Store` 保存（hub 的資料庫；沒有時用 `dispatch.json` 和 `github-app.json`）。`Subscribe` 與 `Board` 讓 hub 的串流在每次變動後送出主機和 job（`dispatch` 事件，每次變動只序列化一次，`BoardJSON`）；run 的 Tendyard 是否在它的主機上，最多每分鐘查一次（`machines.go`）；規格見 [issue-dispatch.zh-TW.md](specs/issue-dispatch.zh-TW.md) |
| `lib/host/` | `agentapi host`，每台主機上的 launcher：設定（設定檔的 `host` 區段）、它有或會 clone 的 repo、hub 每啟動一個 job 就建一個 git worktree 和一個實例（結束後重新啟動，記在 `jobs.json`）、給 hub 呼叫且需要 token 的 API（`server.go`）、送給 hub 的 `host.*` 事件與 heartbeat（`hub.go`），以及經由 unix socket 交給 job 的 `git`、`gh` 的 GitHub token（`credentials.go`） |
| `lib/hostapi/` | launcher 與呼叫它的 hub 之間的約定：job 的 key、launcher API 的 body、launcher 回報的 job、它的 `host.*` 事件與 token 請求；只有型別和小型純函式，只匯入 `lib/util` |
| `lib/github/` | hub 的 GitHub App，只依賴標準函式庫：以 manifest 註冊、App 的 JWT、限單一 repo（快取到到期前 5 分鐘）或整個安裝的 installation token，以及派工以 App 身分呼叫的 REST API |
| `lib/webpush/` | 只用標準函式庫實作的 Web Push：檢查訂閱、為瀏覽器加密 payload（RFC 8291，`aes128gcm`）、VAPID 金鑰和它的 ES256 token（RFC 8292），以及 `Sender.Send`：送到推播服務，並區分訂閱已結束（404、410：`ErrGone`）和其他拒絕；`Decrypt` 是瀏覽器那一端，供測試用 |
| `lib/jsonapi/` | hub、派工和 launcher 共用的 JSON 工具：讀取 body（最多 1 MiB，或各端點自己的上限）、寫出回應，以及 `Error`：帶 HTTP 狀態和代碼的拒絕，回應為 `{"code", "message", "error"}`（`WriteStatus`：以 HTTP 狀態本身為代碼，hub 多數的錯誤都是這種） |
| `lib/hub/activity` | hub 最近一年逐小時的活動（`activity.go`、`activity_db.go`、`GET /api/activity`：工作時間，以及摘要 `spend.hours` 裡每個 scope 的花費），連同依 agent 種類、專案和派工數字的細目（`activity_by.go`）與年度回顧（`wrapped.go`、`GET /api/wrapped`）。它拿到的是 hub 的資料庫、store 的工作區段和花費小時（`AddWork`、`SetSpend`）、進行中的工作（`Ongoing`）和時鐘，而不是 `Hub` |
| `lib/hub/providers` | hub 的模型供應商（`providers.go`、`GET`／`PUT /api/providers`、給編輯器 Check connection 用的 `POST /api/providers/check`）和來自 OpenRouter 的模型價格（`prices.go`、`openrouter.go`、`POST /api/providers/prices`、`GET /api/providers/openrouter`）；`Service.Mount` 掛上路由，`Synced` 是 `POST /api/providers/sync` 加密送出的內容。它拿到的是 hub 的資料庫、HTTP client、logger 和時鐘 |
| `lib/hub/schemagen` | `go generate` 執行的指令，依 `hub.Schema` 寫出 `lib/hub/hub-schema.json` |
| `lib/sse/` | 依 HTML 標準讀寫 server-sent events：讀取端（合併多行 data:、略過註解、行尾可為 CR、LF 或 CRLF）和寫入端，hub 用它讀實例的摘要串流、寫給瀏覽器的串流。`lib/httpapi` 則用 huma 的 `sse` 寫它的串流 |
| `lib/netaddr/` | 這台主機的 IPv4 位址：其他主機連得到的位址（hub 的加入網址），以及連到某台主機時使用的位址（`Resolver`，供 `--public-url` 的 `{ip}` 使用） |
| `lib/netguard/` | hub 連到別人指定的網址（launcher 的、實例的）時可以連的位址：`Policy` 拒絕 loopback（除非允許）、link-local、未指定和 multicast 位址，網址裡檢查（`CheckHost`），每次連線也檢查（dialer 的 `Control`），它的 `Client` 不跟隨重新導向 |
| `lib/userconfig/` | 使用者的設定檔 `~/.agentapi/config.yaml`：以旗標名稱設定，`agentapi server` 讀取、`agentapi hub` 寫入 |
| `lib/registry/` | 一台主機上執行中 Tendyard 的登記檔（`~/.agentapi/instances`）：以原子方式寫入、列出，並刪除行程已不在或 PID 已換成別的行程（啟動時間不同，限 Linux 和 macOS）的登記檔 |
| `lib/atomicfile/` | 一次取代整個檔案，當機後只會留下舊資料或新資料：先寫暫存檔並同步到磁碟，再改名就位，最後同步目錄（設定檔、登記檔、launcher 的 `jobs.json` 和實例 token、實例保存的 hub 模型供應商、provider ledger 的重寫） |
| `lib/hubdb/` | hub 的 SQLite 資料庫 `hub.db`（modernc、WAL、synchronous FULL、獨占鎖、0600、以 `user_version` 做 migration）：hub 的各部分標記變動，由一個背景 flusher 把所有標記的部分寫進同一個 transaction；`Update` 立刻寫入；整份保存的狀態放在帶版本的 document 裡（`LoadDocument`、`SaveDocument`），資料列以 `Each` 和 `CloseRows` 讀取，`lib/statedb` 也用後者 |
| `lib/writeretry/` | 一直失敗的寫入的狀態，`lib/statedb` 和 `lib/hubdb` 共用：連續失敗幾次、下次何時重試（`Backoff`：基本延遲每次加倍到上限，或固定延遲）、是否已回報，以及寫入恢復時結束的這段失敗；時鐘可在測試中替換。`lib/webhook` 也用它的 `Backoff` 決定每次投遞重試之間的等待 |
| `lib/selfupdate/` | 把 k1dav-c/agentapi 的最新 release 安裝到程式的位置（`agentapi update`、`POST /update`）：到 GitHub 查詢、挑出這個平台的執行檔、比對 release 的 `checksums.txt` 並確認執行起來是那個版本，再在程式旁的鎖定檔保護下改名取代，檔案與目錄都會寫入磁碟（`Install`）；判斷使用者能否取代程式，並提供一次性的修正方式（`Program.Blocked`）；`selfupdatetest` 為測試提供假的 release |
| `lib/shellterm/` | 共用的 shell 終端機 |
| `lib/htmlpreview/` | 為 `GET /files/preview` 將相對路徑引用的資源嵌入為 data: URL，產生可獨立顯示的 HTML 預覽 |
| `lib/filelock/` | 同一台主機上的 Tendyard 輪流取得的 flock：取代程式（`selfupdate`），以及重新啟動前 agent CLI 的自我更新 |
| `lib/procenv/` | Tendyard 啟動的行程的環境變數：agent，以及終端機的 shell |
| `lib/agenthome/` | 各 agent 保存狀態的目錄（`CLAUDE_CONFIG_DIR`、`CODEX_HOME`、`PI_CODING_AGENT_DIR`） |
| `lib/handoff/` | 人工回覆 API 的型別 |
| `lib/logctx/`、`lib/util/` | 透過 context 傳遞的 logger 與共用輔助函式 |
| `internal/version/` | 版本號，建置時寫入 |
| `internal/protorecord/` | 原生 adapter 錄製的通訊協定 fixture：錄製器（包在 adapter 的 `StartProcess` 外的 tee）、去識別化工具、`protoreplay`（把 fixture 重播給 adapter）和 `record`（`make record-fixtures`） |
| `chat/` | 聊天介面（Next.js） |
| `e2e/` | 對腳本化 Claude Code（`e2e/fakeclaude`）的端對端測試 |

內部的匯入只有一個方向，從指令往末端套件：

- `cmd/server` → `lib/httpapi` → `lib/convstate`、`lib/webhook`、`lib/native`、`lib/statedb`、
  `lib/httpmw`、`lib/workspacefs`、`lib/gitdraft`
- `lib/convstate`、`lib/webhook` → `lib/instanceapi` → `lib/agentstate` → `lib/util`
- `lib/native` 與各 adapter、`lib/statedb` → `lib/agentstate`：只有伺服器會用到 `lib/native`
- `lib/hub` 與它的子套件、`lib/statedb` → `lib/hubdb`：document 和資料列的工具；
  `lib/statedb`、`lib/hubdb` 和 `lib/webhook` →
  `lib/writeretry`（它不匯入本儲存庫的任何套件）
- `lib/native`、`lib/hub` → `lib/provider` → `lib/userconfig`、`lib/instanceapi`、`lib/agentstate`、
  `lib/pricing`、`lib/atomicfile`
- `lib/native` → `lib/providerproxy` → `lib/provider`、`lib/agentstate`
- `cmd/account`、`cmd/server`、`lib/native` → `lib/accounts` → `lib/agenthome`、`lib/atomicfile`
- `cmd/hub`、`lib/hub` → `lib/instanceapi`、`lib/httpmw`（它只匯入 `internal/version`）：hub
  不會連同伺服器一起編譯
- `lib/hub` → `lib/dispatch` → `lib/hostapi`、`lib/github`、`lib/jsonapi`：派工使用 `lib/hostapi` 裡
  launcher 的型別，所以 hub 不會連同 launcher 一起編譯；`lib/github` 和 `lib/jsonapi` 不匯入本儲存庫的任何套件
- `lib/hub`、`lib/dispatch` → `lib/netguard`（它不匯入本儲存庫的任何套件）：實例和 launcher 的
  client 的位址檢查
- `cmd/host` → `lib/host` → `lib/hostapi`、`lib/instanceapi`、`lib/jsonapi`、`lib/userconfig`、
  `lib/procenv`、`lib/netaddr`、`lib/atomicfile`：launcher 不會連同伺服器或 hub 一起編譯

<a id="啟動與關閉"></a>

## 啟動時連接 agent 與 server，關閉時釋放資源

`agentapi server [旗標] -- <agent 指令>`（`cmd/server/server.go`）：

1. 旗標依序來自命令列、`AGENTAPI_*` 環境變數或 `~/.agentapi/config.yaml`（`--config`；viper）。
   `cmd/server/userconfig.go` 會警告不是旗標的名稱，讀不了的檔案則略過；檔案中沒有 `{port}` 的
   `state-db` 或 `pid-file` 也會略過，因為每個伺服器都會讀這個檔案，而資料庫只能由一個伺服器鎖住，
   PID 檔也只能由一個伺服器寫入。路徑設定開頭的 `~` 代表家目錄，`--state-db`、`--pid-file` 和
   `--public-url` 中的 `{port}` 和 `{hostname}` 會填入實際的值（`instanceapi.ExpandPlaceholders`）。
   `--public-url` 中的 `{ip}` 保留不填：它在伺服器執行期間會變（DHCP）。webhook dispatcher 每次為
   事件、摘要或登記檔組出實例資料時才填入（`lib/webhook/dispatcher.go` 的 `publicURL`），填的是通往
   webhook 網址那條路由的來源位址。`refreshIP` 在 emitter 的鎖之外透過 `netaddr.Resolver` 查詢這個
   位址（結果保留 30 秒，每次查詢最多等 `netaddr.DialTimeout`）：`instance.started` 之前、設定變更後、
   每次 heartbeat 之前，以及每 30 秒一次。事件只讀取最後查到的位址。agent 類型取自 `--type`；沒有指定時，
   取自 agent 指令的名稱（`claude`、`codex`、`pi`、`agy` 或 `native-demo`）。其他 agent 一律拒絕。
   知道類型後，沒有 `--state-db` 的伺服器會取得預設的狀態資料庫（`cmd/server/options.go` 的
   `defaultStateDB`）：設定檔旁的 `state/<port>-<agent>-<directory>.db`，`<directory>` 是工作目錄
   SHA-256 的開頭，因為步驟 4 會拒絕其他 agent 或目錄寫過的檔案。連接埠 0 沒有預設；`off`、`none`
   或空值會關閉狀態資料庫。
2. `nativeFactory` 依 agent 類型的 `agentSpec`（`cmd/server/agents.go`）建立 `native.Factory`
   （Claude Code、Codex、Pi、Antigravity CLI 或 `native-demo`）；agent 的名稱與顯示名稱在
   `instanceapi.Agents`。每個 adapter 會先檢查 agent 的參數，拒絕和它的協定衝突的參數。
3. 有狀態資料庫時（預設），`statedb.Open` 會開啟檔案、取得它的獨占鎖，並執行資料表結構的 migration。
4. `httpapi.NewServer` 建立 emitter、還原保存的狀態（檔案若屬於其他 agent 類型或
   工作目錄，或是 AgentAPI 2 為 PTY agent 保存的，就拒絕使用）、建立對話、註冊路由，並啟動對話、佇列迴圈與 webhook 傳送器。`Start` 開始監聽後寫入登記檔（除非 `--registry=false`），
   再開始服務。
5. 收到 SIGINT、SIGTERM 或 SIGHUP 時，Tendyard 以 webhook 送出
   `instance.stopped`（最多等 2 秒，且不超過 `Stop` 5 秒預算的一半）、刪除登記檔、取消進行中的
   重新啟動、關閉 HTTP 伺服器、停止佇列迴圈、關閉 agent 與 shell 終端機，並寫入、關閉狀態資料庫。
   收到 SIGUSR1 時只寫入狀態資料庫，不會停止。agent 結束不會讓伺服器停止：對話會重新
   啟動 agent（見 [Native adapter 把各 agent 協定轉成共用事件](#native-transport)）。
6. 收到 SIGUSR2，或透過 API 更新時，伺服器會原地重新啟動（`cmd/server/reexec.go`、
   `selfExec.restart`）。伺服器啟動時最先建立 `selfExec`。它接管 SIGUSR2（這個訊號的預設動作會
   結束行程），所以伺服器啟動或停止期間收到的 SIGUSR2 不會結束行程（開始服務前收到的，會在開始
   服務後重新啟動）。它也在這時記下參數、環境變數和程式，因為更新取代檔案之後，`/proc/self/exe`
   指向的是已刪除的檔案。argv[0] 若就是正在執行的檔案，程式就採用 shell 找到它的方式（路徑，或
   `PATH` 上的名稱），這樣更新改指向新版本的 symlink 也會跟著走；否則採用 `os.Executable`。停止前，
   伺服器先以 `--version` 執行程式，再以之後要用的參數、環境變數加上隱藏的 `--validate`
   （`cmd/server/validate.go`）執行一次，各限 10 秒。
   `--validate` 像正式啟動那樣解析旗標、環境變數和設定檔，不啟動任何東西，只檢查能檢查的
   部分：各項值、佔位符、連接埠、agent 類型與傳輸方式、agent 的參數、
   價格檔、允許的主機與來源、綁定位址、webhook（`httpapi.CheckConfig`），以及狀態資料庫（不加鎖
   讀取、不做遷移，`statedb.Check`）。它不會監聽連接埠、不啟動 agent、不寫任何檔案，成功時印出
   `ok state-db-schema=N`，失敗時以非零狀態結束並說明原因。伺服器開著的狀態資料庫其他行程讀不到，
   所以新程式會略過它，改由伺服器拿 N 檢查（`statedb.DB.CheckWriter`）。任一檢查失敗時，伺服器
   記下原因（程式寫出的最後一行）並繼續提供服務。成功時，伺服器依第 5 步停止，但保留 PID 檔（PID 不變），再以
   `syscall.Exec` 重新執行程式，沿用 stdin、stdout 和 stderr；Go 開啟的其他檔案都會在 exec 時關閉。
   不帶值的 `--api-token` 產生的 token 會透過 `AGENTAPI_GENERATED_API_TOKEN` 傳下去，新程式直接
   採用它而不另外產生，並從自己的環境變數移除，用戶端因此不必重新登入。沒有狀態資料庫時，送出過的
   初始提示會以 `AGENTAPI_INITIAL_PROMPT_SENT` 標記，agent 不會再收到；有狀態資料庫時，
   還原的對話已經有它了。沒有狀態資料庫時，對話所在的工作階段（`native.Conversation.SessionRef`，
   在程式重新執行時讀取）會以 `<agent 類型>:<工作階段>` 的形式透過 `AGENTAPI_RESUME_SESSION`
   傳下去。新程式在啟動 agent 之前就把它從環境變數移除；有狀態資料庫或 agent 類型不同時則忽略它
   （`carriedSession`）。`httpapi.NewServer` 從 `ServerConfig.ResumeSession` 取得它，像
   `POST /sessions/{id}/resume` 那樣讀取工作階段的紀錄（`resumeCarriedSession`），回報其中的訊息、
   結構化訊息和名稱，再讓 agent 接續這個工作階段啟動。讀不到紀錄的工作階段（已經刪除，或 agent
   沒有工作階段紀錄）不會接續：agent 開始新的工作階段，聊天介面會收到警告。佇列、請求、選擇的
   設定和暫停狀態都不會傳下去。
   停止期間收到關閉訊號時，以關閉為準。每個登記檔都會註明伺服器能原地重新啟動
   （`restarts_in_place`），供 `agentapi restart` 判斷。

<a id="http-伺服器"></a>

## HTTP handler 呼叫對話並讀取 emitter

`lib/httpapi` 使用 chi 處理路由，透過 huma 宣告型別化的 API 操作並產生 OpenAPI schema。
`make gen` 會將結果寫入 `openapi.json`。請求依序經過下列中介層（middleware）：

1. 主機授權：`Host` 標頭必須是允許的主機（忽略連接埠）。
2. 請求紀錄，會略過靜態檔案、事件串流和終端機。成功的讀取（狀態碼低於 400 的 `GET`、`HEAD`、
   `OPTIONS`）記為 Debug，只有 `--log-level debug` 才會輸出：不然每幾秒輪詢一次 `GET /status` 的
   用戶端會塞滿紀錄。變更和被拒絕的請求記為 Info，伺服器錯誤記為 Warn。
3. 壓縮（`lib/httpmw` 的 `Compress`）：對接受 gzip 的用戶端，文字、JSON、事件串流（每個事件都會 flush）和聊天介面
   的檔案都會壓縮；圖片則照原樣傳送。hub 使用同一個中介層，它的代理會把實例已壓縮的回應原樣轉送。
4. 允許來源的 CORS，並允許憑證，讓聊天介面的 cookie 在其他來源也能使用。
5. 跨來源保護（`lib/httpmw.CrossOriginProtection`）：拒絕來自未受信任來源、會改動狀態的瀏覽器請求。
   WebSocket 的升級請求雖然是 GET，也算在內：開啟 socket 的網頁不管 CORS 怎麼說，都能寫入和讀取它。
6. 使用 `--api-token` 時的 token 驗證：Bearer token 或聊天介面的 session cookie。它在 CORS
   之後執行，所以 preflight 可以通過，401 回應也會帶有聊天介面讀取它所需的 CORS 標頭。

處理常式依檔案分組：

| 檔案 | 處理 |
| --- | --- |
| `server.go`、`routes.go`、`middleware.go` | 伺服器的設定、啟動與停止，以及 `lib/httpmw` 的主機、跨來源與壓縮中介層；各功能自行註冊的路由；請求記錄 |
| `conversation_api.go`、`queue.go`、`turngate.go`、`sse.go` | 訊息、狀態與時間軸；佇列、派送（先送出到期的繼續，`beforeQueue`）與 `queue_update`；現在能不能開始回合（`turnGateLocked`，它去問 agent 的 supervisor）；`GET /events` |
| `tasks_api.go` | `GET /tasks`：emitter 推導出的任務（`lib/convstate`） |
| `history.go` | 清單的分頁（`before`、`limit`、`has_more`），從記憶體或狀態資料庫讀取；`GET /timeline/export` |
| `summary_api.go`、`spend.go`、`registry.go` | `GET /summary` 與 `POST /tasks/seen`，也就是 emitter 為監看多個實例的用戶端保存的摘要（`summaryAPI`）；每分鐘計算的花費（`spendReporter`）；伺服器的登記檔（`instanceRegistry`） |
| `native.go` | 送出訊息、請求、設定、中斷、壓縮、重試登入；observer（`nativeObserver`） |
| `limit.go`、`retry.go`、`sessions.go`、`subagents.go` | 因用量限制停下的回合（`/limit`）；等待重試的失敗回合（`/retry`）；agent 先前的工作階段和它們的花費（`/sessions`、`/cost`：`sessionAPI`）；它的 sub agent（`/subagents`） |
| `terminal.go`、`terminal_ws.go`、`files_api.go` | Shell 終端機（`terminalAPI`），也可走 WebSocket；檔案檢視器與搜尋 agent 用 repo 相對路徑提到的檔案（`fileAPI`，底層是 `lib/workspacefs`） |
| `git_api.go` | 尚未 commit 的變更與擬稿（`GET /git/changes`、`POST /git/draft`；`gitAPI`，底層是 `lib/gitdraft`） |
| `webhook_api.go`、`handoff.go` | Webhook 設定（`GET`／`PUT /webhook`、`POST /webhook/test`）、它描述的實例與啟動（由 `lib/webhook` 傳送）；人工回覆 API |
| `auth.go` | Token 驗證與聊天介面登入（`authAPI`） |
| `restart.go`、`statedb.go` | 重新啟動（`beginRestart`）；還原與保存狀態 |
| `update.go` | 透過 API 更新 Tendyard（`POST /update`、`DELETE /update`、`updater` 模組與它的暫停）與摘要的 `update`；見[重新啟動前先驗證替換程式，再交接工作](#重新啟動與更新) |
| `agent_update.go` | agent CLI 的版本與透過 API 更新它（`POST /agent/update`、`DELETE /agent/update`、`agentCLI`），以及狀態與摘要的 `agent_cli` |
| `idle_restart.go` | 兩種更新共用的執行流程：等 agent 閒置後再重新啟動（`idleRun`、`idleWaiter`） |
| `provider_health.go`、`provider_ledger.go`、`provider_hub.go` | 模型供應商（`modelProviders`）：和 hub 同步的供應商、供應商紀錄、各供應商的健康狀況；hub 拿掉某個供應商時讓 agent 換下來 |
| `models.go` | API 的型別 |
| `uploads.go`、`upload_prune.go` | 上傳的檔案（`uploadAPI`：`POST /upload`，以及 `GET /uploads` 送出的圖片）；刪除對話不再參照的檔案（`uploadPruner`） |

huma 以外的 chi 路由提供聊天介面（`/chat/*`，`/` 會重新導向到這裡）、上傳圖片
（`/uploads/{checksum}/{name}`）與工作目錄圖片和 PDF（`/files/image`、`/files/pdf`）。

`Server` 持有對話：native 對話與它的 supervisor、emitter、佇列與鎖（`s.mu`）、狀態資料庫，以及它
接起來的模組。`s.mu` 只保護對話。鎖的順序只寫在一個地方，也就是 `Server.mu` 的註解：對話的設定鎖、
`s.mu`、對話的鎖（也保護 supervisor 的狀態）、某一個功能模組的鎖、emitter 的鎖，最後是傳送器和
狀態資料庫的鎖。

其他功能都是模組，有自己的欄位和鎖，只看得到伺服器的一小部分。註冊路由時建立的有：`fileAPI`
（工作目錄）、`gitAPI`（工作目錄與擬稿器）、`terminalAPI`（shell）、`uploadAPI`（上傳儲存）、
`authAPI`（token 檢查）、`webhookAPI`（傳送器與狀態資料庫）、`accountAPI`、`sessionAPI`（工作階段
紀錄與供應商名稱）和 `summaryAPI`（emitter）。和伺服器一起建立的有：`modelProviders`、
`spendReporter`、`uploadPruner`（拿到 `scanUploadRefs`，它在 `s.mu` 底下讀對話）、
`instanceRegistry`，以及兩種更新 `updater` 和 `agentCLI`。這兩種更新自己向 supervisor 登記暫停，
只透過 `Server` 實作的 `updateHost` 和 `relaunchHost` 碰到對話：各自需要 agent 閒置的那一步在
`s.mu` 底下執行。

`lib/httpapi` 接起三個不認識 HTTP 的套件：

- `lib/convstate` 保存對話狀態。emitter 持有自己的鎖時，只呼叫不會阻塞、也不會回頭拿這把鎖的
  東西：`Persister`（狀態資料庫把寫入排進佇列）、狀態變更處理器（`webhook.Dispatcher.StatusChanged`，
  只排入佇列、不等待），以及摘要中的實例（`Dispatcher.Instance`，讀取最後查到的 `{ip}`）。
  鎖的順序是先 emitter，再傳送器和狀態資料庫。
- `lib/webhook` 只透過訂閱（`Source`）讀取 emitter，就像 `/events` 用戶端，並在自己的
  goroutine 上執行。
- `lib/workspacefs` 讀取工作目錄；`fileAPI` 把它拒絕的請求轉成 400、403 和 404。

huma 依 Go 型別的名稱為 OpenAPI schema 命名，不管型別宣告在哪個套件，所以處理常式直接使用
`convstate.StatusChangeBody`、`instanceapi.SummaryBody`、`webhook.Config` 等型別，不需要別名。

<a id="native-transport"></a>

## Native adapter 把各 agent 協定轉成共用事件

```go
// lib/conversation（以 conv 匯入）
type Emitter interface {
	EmitMessages([]Message)
	EmitStatus(Status) // initializing, changing or stable
	EmitError(message string, level ErrorLevel)
}
```

`stable` 對應到 API 向下相容的 `stable` 狀態（agent 閒置中，或只是在等回覆）；
`initializing` 和 `changing` 對應到 `running`。

```mermaid
flowchart LR
  http["HTTP 處理常式"] -- "StartTurn、Steer、Interrupt、<br/>Respond、ApplySettings、Compact" --> conv["native.Conversation"]
  conv -- "呼叫" --> adapter["Adapter<br/>claude、codex、pi、agy、demo"]
  adapter -- "stdin" --> proc["Agent 行程"]
  proc -- "stdout" --> adapter
  adapter -- "Sink 事件" --> conv
  conv -- "Emitter：訊息、狀態" --> emitter["EventEmitter"]
  conv -- "Observer：狀態、結構化訊息、<br/>請求、工作階段" --> observer["nativeObserver"]
  observer --> emitter
  emitter -- "Persister" --> db[("狀態資料庫")]
```

`native.Conversation` 以 `Adapter` 為基礎執行對話，每種 agent 協定各一個：

```go
// lib/native
type Adapter interface {
	Start(ctx context.Context, sink Sink) error
	StartTurn(ctx context.Context, input Input) error
	Steer(ctx context.Context, input Input) error
	Interrupt(ctx context.Context) error
	Respond(ctx context.Context, requestID string, response Response) error
	Capabilities() Capabilities
	Wait() error
	Close() error
}

// Resume 說明 adapter 要開啟哪個工作階段：Ref、帶 Fork 時是它的副本，
// Ref 為空時則是新的工作階段。
type Factory func(resume Resume) (Adapter, error)
```

- **Sink。** Adapter 透過 `Sink` 回報 agent 的動作：回合開始與結束、結構化訊息、時間軸事件、
  請求的開啟與關閉、工作階段名稱與用來接續工作階段的參照、失去登入、錯誤。Sink 的呼叫來自
  adapter 的讀取迴圈，不會同時發生。結構化訊息每次增長時都會整則送出（快照，不是差異），
  而且同一個 factory 的各個 adapter 之間，訊息和請求的 ID 不會重複，因為對話會在替換
  adapter 後持續存在。
- **選用的部分。** 實作 `Configurable` 的 adapter 有設定（權限模式、模型、推理強度），並透過
  `SettingsSink` 回報 agent 自己變更的設定；`Compacter` 可以依要求壓縮 context；`UsageSink`
  接收 context 與用量限制的使用量。`Capabilities` 說明 agent 支援 steer、interrupt、resume、
  images、settings 和 compact 中的哪些。API 和聊天介面依這些能力決定可用操作，不以 agent 類型判斷。
- **嘗試（attempt）。** agent 的生命週期是只有一個負責者的狀態機（`lib/native/machine.go`；規格：
  [native-lifecycle.md](specs/native-lifecycle.md)）。啟動、替換或失去 agent 的每個事件，都在對話的
  鎖底下經過同一個轉移函式。它改變階段（`starting`、`running`、`waitingLogin`、`restartDelay`、
  `replacing`、`failed`、`closed`），並回傳效果（啟動、計時器、查詢帳號）；效果在鎖外執行，再把結果
  當成事件送回。每個 adapter 都屬於一次嘗試。重新啟動或替換 agent 會開始新的嘗試，較舊的 adapter、
  計時器或啟動送來的事件一律忽略。factory 只在目前嘗試的轉移裡執行，所以被替換掉的 agent 無法再
  改變對話，被取代的啟動也不會建立 adapter。
- **生命週期。** 啟動 adapter 時會啟動行程和它的工作階段（新的，或依工作階段參照接續）。找不到
  有效登入資訊的 adapter 會回傳 `LoginRequiredError`：對話會回報 `login_required`，每 5 秒重新啟動它
  一次，或在 `POST /login/retry` 要求時立刻啟動。agent 執行之後，對話會套用為這個工作階段
  選擇的設定、回報它的能力，並送出初始提示。`Restart` 會換成新的工作階段；`Switch` 會開啟
  另一個工作階段或它的副本，並帶入該工作階段的訊息，這些訊息由伺服器從 agent 的工作階段紀錄讀出
  （`sessions.Store.ReadHistory`；`GET /sessions` 會列出它們）。agent 在工作階段中執行過的
  sub agent 也以同樣方式從它們自己的紀錄讀出（`sessions.Store.Subagents`），提供給
  `GET /subagents` 和聊天介面的 Lineage 面板；它們的狀態取自啟動它們的 Agent 工具呼叫。sub agent
  的時間軸事件和訊息（`GET /timeline?subagents`、`GET /subagents/{id}`）會保留到它的紀錄改變為止。
- **結束。** agent 自行結束，或對話自己發起的啟動（第一次、結束後、等待登入後）失敗時，對話會在
  下一個 `RestartDelays`（2、10、30 秒）後接續原工作階段重新啟動，作為新的嘗試。observer 會
  得知每次嘗試（`AgentExited`；伺服器顯示生命週期 `restarting`），以及最後一次失敗後對話放棄
  （`failed`）；之後直到替換 agent 前都沒有 agent 在執行。agent 執行滿 5 分鐘後，嘗試次數會重新
  計算。結束前已回報登入失效的 agent 則改為等待登入。呼叫端等待的啟動
  （`Replacement.Start`）失敗時不會重試：呼叫端會拿到錯誤。
- **花費。** `sessions.Store.Costs` 從同樣的紀錄讀出目錄中每個工作階段（含 sub agent）的模型呼叫
  （`GET /sessions`、`GET /cost`）：Claude Code 的 assistant 訊息（每個 message id 一次）、Codex 的
  token 計數、Pi 回報的金額。`lib/pricing` 為每次呼叫計價，送往供應商、且供應商有該模型價格的呼叫用那個價格
  （見[價格](#模型供應商)）；Claude Code 的 `cost-state` 紀錄會把
  紀錄檔沒有列出的 token（壓縮）以同樣的價格補成未逐筆列出的呼叫；token 相同而金額不同時不補，
  只為每個模型記錄一次。每個呼叫都有它的模型供應商（見[各供應商的用量](#模型供應商)）：Codex 的來自
  紀錄檔，Claude Code 的來自供應商帳本；每次計算只讀帳本新增的部分，帳本有變動時也只重新歸屬紀錄有變的
  工作階段。分支複製的呼叫只算一次，算在最先建立的
  工作階段，依紀錄檔的建立時間判斷（Linux 用 statx，macOS 用 stat；其他系統用第一行的時間）。
  Store 索引每個紀錄檔的大小、讀取位置、讀取器狀態和已計價的呼叫：只讀取新增的完整行，也只替
  這些行新增或補完的呼叫計價；檔案縮小或被替換時重新讀取。如果沒有任何紀錄檔的呼叫改變，
  就直接回傳上一次的結果；否則只重算紀錄檔有變動的工作階段，再把各工作階段的花費加總。同時發出的
  請求共用一次讀取。索引的大小上限不適用於計算花費時讀到的紀錄檔（`agentlog.Pass`）：每次計算都
  以同樣的順序讀過全部紀錄檔，如果上限淘汰的是最久沒讀的檔案，被淘汰的每次都正好是下一個要讀的。
  索引會移除已不存在的紀錄檔。
- **紀錄格式。** 每種格式只在一個地方解碼（`lib/agentlog`）：什麼是 prompt、注入的內容或工具
  結果只判斷一次，adapter、歷史和花費都用同一套。parser 不認得的紀錄、無法
  解碼的行，以及沒有模型或用量、或讀出的用量是 0 的模型呼叫（欄位改了名，不然會默默算成 $0），
  每個紀錄檔的每一種只會以 Warn 記錄一次，並附上紀錄中的 CLI 版本，所以格式改變時會出現在
  伺服器的 log 裡。Claude Code 自己寫的訊息（`<synthetic>`）、Codex 只有用量上限的計數，以及 Pi
  失敗或中止的呼叫本來就不用 token，不算在內。
- **協定變動。** Adapter 以 `agentio.Decode` 解碼 agent 送來的內容：會略過型別變了的欄位，
  整筆紀錄不會因此遺失，因為遺失回合結束的紀錄會讓回合一直停在進行中。adapter 不認得的紀錄類型、
  型別變了的欄位和無法解碼的紀錄，會依行程分別計數（`agentio.Drift`），每一種只以 Warn 記錄一次，
  並附上握手時取得的 CLI 版本。adapter 自行繞過的異常行為（`Drift.Unexpected`）也一樣：Pi 在沒有
  回報任何 run 時以忙碌為由拒絕 prompt；或 Pi 的 run 以 `agent_end`（`willRetry` 為 false）結束卻
  沒有送出 `agent_settled`，這時 adapter 會在 Pi 安靜 10 秒後自行結束回合（壓縮或重試期間不算）。
- **用量限制。** 帳號的用量限制讓回合停下時，adapter 會以 `limited` 停止原因結束回合（Claude Code
  的限制訊息與 `rejected` 的 rate limit 事件、Codex 的 `usageLimitExceeded`、Pi 模型供應商的
  額度錯誤、agy 說額度已用完的錯誤）。對話會把它記成帶有重置時間的 `LimitStop`，直到下一個回合開始：期間伺服器的佇列
  會等待（`HoldsQueue`），而排定在重置時的繼續（`ScheduleContinue`、`--auto-continue`）會在佇列
  的派送迴圈中、排隊的訊息之前送出。用量限制停下的回合和等待重試的失敗回合（見下一項）在
  `hold.go` 裡是同一種暫停，一個對話最多只有一個：新回合開始時結束，訊息沒送到 agent 的回合會
  把它還回去。`ContinueIfDue` 在對話的鎖底下一次決定並開始要送的繼續或重試；回合會記下它接續的
  暫停，所以又被限制停下的繼續會再排一次。重新啟動、切換工作階段或 agent 結束時，這筆紀錄跟著
  那個 agent 一起清掉。
- **暫時性錯誤。** agent 自己重試後，回合仍因可能自行恢復的上游錯誤失敗時，會以 `transient`
  停止原因結束：HTTP 5xx 或 429（Claude Code 的 `api_error_status`、Codex `codexErrorInfo` 的
  `httpStatusCode`）、Codex 的 `serverOverloaded`、連線失敗、Pi 沒有成功的 `auto_retry_end`，或
  `IsTransientError` 比對到的文字。用量限制和登入問題會先判斷（四個 adapter 都呼叫
  `ClassifyFailure`）。對話會記下一個 `RetryWait`，含下次重試的時間（`Policy.RetryDelays`、`--retry-delays`），以警告而不是錯誤回報，並讓佇列等待
  （`HoldsQueue`）。時間到了，`ContinueIfDue` 會在佇列的派送迴圈中送出 `ContinuePrompt`；這個回合又
  以同樣方式失敗時，改等下一個間隔（從它接續的暫停計數），最後一次也失敗就當成錯誤。新回合開始時
  等待結束；`RetryNow` 和 `CancelRetry` 對應 `POST` 和 `DELETE /retry`。
- **回合。** 只有 agent 閒置時訊息才會開始新的回合；否則 `StartTurn` 會回傳
  `ErrMessageValidationChanging`，由伺服器把訊息排入佇列。agent 壓縮 context 期間，回合也會
  以同樣的方式等待。寫出後 agent 沒有確認的訊息（`ErrUnconfirmed`：逾時、取消或 agent 結束）
  仍可能送達，所以它會留在對話中，回合也維持進行中，直到 agent 的事件結束它。如果 agent
  始終沒有開始這個回合，`Interrupt` 會結束它。
- **請求。** 核准、提問和計畫會成為 `RequestState`，帶有狀態（`pending`、`resolved`、
  `withdrawn`、`expired`）和 `response_capability`（`live`、`message`、`not_resumable`）。
  一個回答最多只會送到 adapter 一次，回合結束時仍待處理的請求會過期。agent 沒有確認的回答仍可能
  送達，所以這個請求不再接受其他回答，會維持待處理，直到 agent 關閉它或回合結束。祕密問題的答案除了送給
  agent 的那份之外，一律遮蔽。
- **Observer。** 訊息與狀態以外的變更會送到 `Observer`，由伺服器實作，用來更新 emitter。
  對話的狀態（`agentstate.ConversationState`：功能、登入、agent 的設定、用量，以及它的
  `StoredState`：選擇的設定、用量限制停止、重試等待）透過 `StateChanged` 整份送出。
  只有部分內容改變時才送出，相關的變更合併回報。其餘都是事件：agent 開始接受回合
  （`Started`）、結構化訊息、時間軸、請求、工作階段的名稱與參照、agent 結束。呼叫時仍持有對話的鎖，
  因此 Observer 不能反向呼叫對話介面，以免死鎖。重新啟動後，保存的狀態透過 `native.Config.State`
  還原。
- **行程。** `procutil` 會在 agent 自己的 process group 中啟動它，使用 adapter 透過
  `lib/procenv` 建立的環境變數，其中不含上層 agent 工作階段的變數。`agentio.Host` 替 adapter
  執行這個行程：adapter 已關閉就不再啟動，並把輸出逐行交給同一個迴圈 goroutine。這個 goroutine
  也執行投遞給它的函式，以及唯一的計時器：送出節流暫緩的快照（`agentio.Throttle`，100 毫秒），
  以及等待被中斷的回合結束的 10 秒（`agentio.InterruptDeadline`）；agent 接受中斷時開始計時，
  `Interrupt` 已不再等這個回應時也一樣。Sink 由它呼叫。`pi` 和 `agy` adapter 建立在
  `agentio.Session` 上，由它負責這個迴圈、agent 結束時的處理（先在 adapter 的鎖內丟棄等待 agent
  回答的項目，再讓等待中的呼叫失敗、送出暫緩的快照）以及關閉，修正一處就同時套用到兩者。行程結束、
  迴圈也處理完它的輸出後，`Wait` 才視為 agent 已結束；行程結束 2 秒後則一律視為結束，因為 agent
  啟動的行程可能讓輸出一直開著。停止時會先關閉它的輸入，3 秒後對整個 group 送出 SIGTERM，
  再過 2 秒送出 SIGKILL。在那之前，adapter 會先中斷進行中的回合，最多等 3 秒讓它結束，agent
  的工作階段紀錄才不會停在沒有結果的工具呼叫。只要群組裡還有行程，群組就比 agent 活得久，所以
  不論 agent 怎麼結束（自行結束、被停止、重新啟動），`procutil` 都會接著對群組送出 SIGTERM，2 秒後
  送出 SIGKILL（`GroupGrace`），群組消失後就不再送訊號。

各個 adapter：

| Adapter | 行程 | 協定 |
| --- | --- | --- |
| `claude` | `claude -p --input-format stream-json --output-format stream-json ...` | stdin 與 stdout 上的 stream-json 訊息，加上 Claude Code 的 control protocol：`initialize`、`can_use_tool`（核准、提問、計畫）、`set_permission_mode`、`set_model`、`apply_flag_settings`、`get_settings`、`get_context_usage`、`interrupt` |
| `codex` | `codex app-server` | JSON-RPC：`thread/start`、`thread/resume` 或 `thread/fork`、`thread/inject_items`（新 thread 從另一個供應商帶過來的對話）、`turn/start`（帶著設定）、`turn/steer`、`turn/interrupt`、`thread/compact/start`、`model/list`；核准、提問和 MCP elicitation 以伺服器請求送來；plan 模式是一種 collaboration mode |
| `pi` | `pi --mode rpc --session-id <id>`（副本加上 `--fork <id>`） | JSON lines：`prompt`（steer 也用它）、`abort`、`get_state`、`get_available_models`、`set_model`、`set_thinking_level`、`compact`；擴充功能的對話框以 UI 請求送來，用 `extension_ui_response` 回答 |
| `agy` | `agy acp` | Agent Client Protocol 的 JSON-RPC：`initialize`、`session/new`、`session/resume` 或 `session/load`、`session/prompt`（它的回應結束回合；回合中再送一個即為 steer）、`session/cancel`、`session/set_mode`、`session/set_model`、`session/set_config_option`（思考等級）；`session/update` 通知串流回覆與工具呼叫，核准以 `session/request_permission` 送來，bypass 模式下由 adapter 自行核准，在 agy 的 `accept-edits` 模式下只核准工作目錄內的編輯 |
| `demo` | 無 | 模擬的 agent，會串流思考、一個工具呼叫和回覆，並能開啟每一種請求 |

<a id="模型供應商"></a>

### 本機代理讓供應商金鑰不必進入 agent 環境

Claude Code 和 Codex 可以改用自己以外的模型供應商（見[模型供應商](providers.zh-TW.md)）：
例如 LiteLLM gateway 這類端點，定義在設定檔的 `providers` 區段或 hub 上。

```mermaid
flowchart LR
  file["config.yaml<br/>providers"] --> source["provider.Source"]
  hub["hub: POST /api/providers/sync"] -- "HubSync, every minute" --> source
  source -- "Lookup, Models" --> conv["native.Conversation"]
  conv -- "SwitchProvider" --> adapter["ProviderRunner<br/>claude, codex"]
  adapter -. "RelaunchError" .-> http["PUT /settings<br/>prepareProviderRelaunch"]
  http -- "BeginProviderSwitch" --> conv
  adapter -- "Endpoint" --> proxy["providerproxy.Proxy<br/>127.0.0.1"]
  agent["Claude Code, Codex"] -- "the proxy's token" --> proxy
  proxy -- "Lookup, the key" --> provider["the provider"]
  source --> proxy
```

- **來源。** `cmd/server` 會給 Claude Code 或 Codex 的伺服器一個 `provider.Source`
  （`NativeConfig.Providers`）。設定檔的修改時間變了，`List` 就重新讀取，先回傳設定檔的供應商，再回傳
  設定檔沒有的 ID 的 hub 供應商。沒有定義模型的供應商，提供 `GET <base_url>/models` 列出的模型，依 ID、
  網址和金鑰保留 10 分鐘。`cmd/server/userconfig.go` 把 `providers` 區段交給 `lib/provider`，不當成
  未知的設定；有這個區段的設定檔若其他人讀得到，會發出警告。
- **hub 的供應商。** `HubSync` 向加入的 hub 送出 `/api/providers/sync`（`JoinedHub`：伺服器啟動時的
  webhook 網址和 secret，或之後 `agentapi hub join`、`leave` 寫進設定檔的，每次同步都會重讀；絕不是
  `PUT /webhook` 設定的 webhook，否則 API 的用戶端可以讓 agent 改用它自己 hub 的供應商，還會透過狀態
  資料庫在重新啟動後保留下來），和事件一樣以 secret 簽章，再用同一個 secret 解開回應。回應也會證明這份加密的供應商清單屬於這次請求的 nonce，
  避免網路觀察者透過一般 HTTP 重播舊清單；沒有這項證明的回應一律拒絕。伺服器在 agent 啟動前先同步一次
  （最多 5 秒），因為 agent 可能一開始就用 hub 的供應商，之後每分鐘一次。每次的回應都會加密存進設定檔旁的
  `hub-providers.json`（`HubCachePath`），`Restore` 在第一次同步前先放回去；hub 回應之前，
  `Source.HubSettled` 為 false。hub 換了（網址或 secret 和供應商來源的 hub 不同，或不再有 hub；
  `Restore` 時快取屬於另一個 hub）時，`HubSync` 會移除這些供應商和快取，再呼叫 `OnChange`：伺服器讓
  對話放棄已不在清單上的選定供應商（`native.Conversation.LeaveProviders`），並把執行中的 agent 切回
  它自己的供應商，回合進行中就每 10 秒重試（`leaveHubProviders`），讓從某個 hub 選的供應商不會悄悄
  變成另一個 hub 上同 ID 的供應商。
- **模型清單。** `Source.Models` 會把供應商列出的模型保留 10 分鐘，之後先回傳舊的清單，同時在背景重新查詢；
  查詢失敗則一分鐘內不再查。每次最多等 3 秒，`SettingOptions` 會同時詢問所有供應商。
- **設定。** `agentstate.Settings.Provider` 是 agent 目前用的供應商，`default` 表示它自己的；只有實作
  `ProviderRunner` 的 adapter 才會設定這個值。`SettingOptions` 列出供應商（`ProviderOption`：ID、名稱、
  來源 `config` 或 `hub`、模型）；選定的供應商屬於選定的設定，保存在 stored state 裡。每次啟動時，
  adapter 從 `Resume.Provider`（`ProviderRun`：供應商和啟動時用的模型）拿到它。選定的供應商若已不存在，
  對話會放棄這個選擇並發出警告，agent 改用自己的供應商啟動。hub 回應之前（`HubSettled`），選定的供應商若可能是
  hub 的，就仍保持選定，agent 這次先用自己的供應商啟動，也不套用選定的模型，因為那是該供應商的模型。
- **代理。** agent 透過 `lib/providerproxy` 呼叫供應商，從不帶著金鑰。`cmd/server` 以 `Source` 建立
  `Proxy`，交給 Claude Code 和 Codex 的 adapter（`Config.ProviderProxy`）以及伺服器
  （`NativeConfig.ProviderProxy`），伺服器結束時在 agent 之後關閉它。`native.ProviderEndpoint` 向它詢問
  agent 要在哪裡呼叫供應商：第一次詢問時，它以 32 個隨機 byte 的 token 在 `127.0.0.1:0` 上監聽；沒有代理、
  或代理無法監聽時，啟動或切換就失敗，而不會交出金鑰。呼叫必須帶著 token（`Authorization: Bearer` 或
  `x-api-key`，以固定時間比較），否則回 401，也不會連到供應商。`/<id>/anthropic/<rest>` 送往
  `ClaudeBaseURL()/<rest>`，`/<id>/openai/<rest>` 送往 `OpenAIBaseURL()/<rest>`，連同查詢字串，對象是
  `Source.Lookup` 當下的供應商（沒有就回 404；路徑有 `.` 或 `..` 區段時回 400，讓呼叫留在 base URL
  底下）：agent 的憑證和逐跳標頭留在代理，其他標頭照送，並照 agent 原本的方式加上
  `Authorization: Bearer <金鑰>`。`httputil.ReverseProxy` 雙向串流（`FlushInterval: -1`、全雙工，
  升級後的連線原樣轉送），agent 取消時上游的呼叫也跟著結束。它的 client 不跟隨
  任何重新導向（`http.ErrUseLastResponse`）：否則閘道可以把呼叫導向只有本機連得到的位址，再讓回應
  串流回來，301 或 302 也會把 POST 變成 GET。重新導向回 502 並記為失敗，不會交給 agent，否則 agent
  會把相對的 `Location` 解讀成代理的位址，或帶著 token 跟到絕對位址。模型清單仍以
  `provider.KeepKeyOnOrigin` 跟隨重新導向：金鑰只送往同一個 origin。上游有 30 秒
  建立連線、15 秒完成 TLS、10 分鐘回應標頭，和 Claude Code 等待的時間一樣；body 沒有時間限制。每個
  結束的呼叫都計入所屬供應商的狀況
  （`agentstate.ProviderHealth`）：過去 60 分鐘每分鐘的呼叫、失敗（沒有回應、5xx、429、body 中途斷掉）
  與用戶端錯誤（其他 4xx），最近 100 次非失敗回應收到標頭的時間（p50、p95），以及最近一次成功與失敗
  （種類、狀態碼，和從 body 前 4 KiB 讀到的供應商訊息）。agent 在回應前就取消的呼叫不計。`GET /settings`
  把這些狀況放進每個 `ProviderOption.Health`，`provider_health.go` 則每 30 秒及 `GET /summary` 時放進摘要的
  `provider_health`。
- **切換。** 帶供應商的 `ApplySettings` 先檢查供應商和模型（沒指定時用第一個；換回 agent 自己的供應商時，
  用換過去之前的模型），再呼叫 `SwitchProvider`。Claude Code 在執行中切換：`apply_flag_settings` 設定
  `ANTHROPIC_BASE_URL`（代理的 `/<id>/anthropic`）、`ANTHROPIC_AUTH_TOKEN`（代理的 token）、空的 `ANTHROPIC_API_KEY`，
  並把模型寫進 `ANTHROPIC_DEFAULT_{OPUS,SONNET,HAIKU}_MODEL`、`ANTHROPIC_SMALL_FAST_MODEL` 和
  `CLAUDE_CODE_SUBAGENT_MODEL`，接著送 `set_model`。同一個 adapter 的設定與供應商變更一次只做一個，
  舊操作的 rollback 不會蓋掉較新回應。確定失敗時會恢復先前的環境與模型；未確認的回應或 rollback 失敗代表狀態未知，
  不能當成什麼都沒改：目前的 adapter 不能再開始回合，替代的 adapter 會用先前已知的供應商與模型啟動。
  伺服器當下無法重啟時（回合或壓縮進行中、正在重啟），對話會在回合結束後自行啟動替代的
  adapter（`evRecover`）。
  一開始就用供應商啟動的 agent，啟動時就帶著這些變數（以及 `ANTHROPIC_MODEL`），並略過登入檢查。
- **重新啟動。** adapter 無法在執行中完成切換時，回傳 `RelaunchError`：Claude Code 換回自己的供應商
  （只有新的行程才有原本的環境），以及 Codex 的每一次切換。這時 `ApplySettingsAndRelaunch` 讓伺服器
  在對話的設定鎖裡準備替換（`prepareProviderRelaunch`，和開始重新啟動一樣在 `s.mu` 底下），呼叫
  `BeginProviderSwitch`。回合進行中或正在壓縮 context 時，它以 `ErrTurnActive` 拒絕（409）；否則
  選定設定，回傳伺服器在放開設定鎖之後才啟動的 `Replacement`：啟動可能要幾分鐘，這段期間的設定
  變更會直接得到 409（`ErrReplacing`），不會一直等，訊息則在佇列中等候。新的 agent 執行後，會再
  確認它跑在要求的供應商上。新的 agent
  接續同一個工作階段（`Resume.Ref`），或在有 `Carry` 時開一個新的工作階段，帶入對話的訊息
  （`Resume.Carry`）。Codex 把 thread 綁定在它的供應商上，而 OpenAI 的 thread 裡有其他供應商不接受的
  項目（additional tools、加密的推理內容）：app-server 以 `-c model_providers.agentapi-<id>={…}`
  （代理的 `/<id>/openai` 上的 Responses API，代理的 token 在 `AGENTAPI_PROVIDER_API_KEY`）和
  `-c model_provider="agentapi-<id>"` 啟動，
  新的 thread 透過 `thread/inject_items` 以文字拿到訊息，只取放得進 200,000 字元的最近訊息。
- **各供應商的用量。** 每個模型呼叫都算在它送往的供應商（`ModelCall.provider`、`SessionCost.providers`、
  摘要的 `spend.providers`）。Codex 的紀錄檔會寫出供應商：`session_meta` 有 thread 的 `model_provider`，
  每個 `thread_settings_applied` 事件有改用的供應商；`agentapi-<id>` 就是供應商 `<id>`
  （`codexlog.ProviderID`），其他的都算 agent 自己的。Claude Code 的端點來自環境變數，紀錄檔裡沒有，
  所以由 Tendyard 自己記在供應商帳本（`lib/providerlog`，見[持久保存的狀態在重新啟動後還原對話與 hub 紀錄](#持久保存)）。
  `native.Config.ProviderUsed` 回報 `ProviderUse`（工作階段、供應商、從什麼時候起）：能切換供應商的
  agent 啟動且已知工作階段時、啟動後才得知工作階段時（時間記為啟動時，新工作階段最早的呼叫也算得到），
  以及原地切換之後；分支複製來源的工作階段不回報。`lib/httpapi`（`provider_ledger.go`）在背景依序把
  每筆回報附加到帳本，因為對話是在持有鎖的情況下回報。`sessions.Store` 把 Claude Code 工作階段的每個
  呼叫（含 sub agent 的；分支複製的較早呼叫算在原本的工作階段）歸到該工作階段在呼叫當下或之前的最後
  一筆紀錄的供應商；在第一筆之前或沒有紀錄時，算 agent 自己的。
  Pi 不支援 Tendyard 的供應商切換，呼叫都歸到它自己的供應商。
- **價格。** 供應商帶有自己模型的價格（`Provider.Prices`，以模型 ID 為鍵，每百萬 token，附上 `source`）：
  設定檔的 `prices`，或 hub 的價格，跟供應商一起加密傳送（`wireProvider.prices`）。
  `sessions.Config.ProviderPrices`（`Source.Prices`）把 `provider.PriceTable` 交給花費的
  計算；呼叫歸屬完成後，`atProviderPrices` 用供應商對該模型的價格替送往該供應商的呼叫計價，價格拿掉後，先前這樣
  計價的呼叫改回 `lib/pricing` 的價格（和歸屬一樣做成副本）。計算會保留價格表的摘要（`pricesKey`）：摘要
  改變時，即使沒有紀錄檔改變，所有工作階段都會重新計價。在 hub 上，`lib/hub/providers/prices.go` 把 OpenRouter 的
  清單（`openrouter.go`：30 秒內取得，每 token 的 `pricing` 換算成每百萬 token，沒有價格的模型和價格小於零的 router 略過）
  存在 hub 的資料庫；清單滿一天時重新取得（有供應商時每 10 分鐘檢查一次；
  失敗後一小時再試），`POST /api/providers/prices` 也會重新取得；每次重新取得都會列出沒有定義模型的供應商的模型
  （`provider.ListModels`）。每個模型的價格是供應商的 document 替它選的 OpenRouter 模型（`openrouter`：
  ID 或 `none`），否則是正規化名稱（小寫，去掉廠商前綴和 `-nvfp4` 這類精度後綴）與該模型相同的那個，只在
  不含 `:`、不以 `~` 開頭的模型裡找，而且只有一個相同時才算。

<a id="帳號"></a>

### 帳號是 agent 指向的目錄

Claude Code 和 Codex 把登入和狀態放在一個目錄中，可以用變數移到別處（`CLAUDE_CONFIG_DIR`、
`CODEX_HOME`）。帳號（[帳號](agents.zh-TW.md#帳號)）就是這樣一個目錄，
`~/.agentapi/accounts/<agent>/<name>`（`lib/accounts`），切換帳號就是用另一個值啟動 agent。

- **共用。** `Store.Link` 把帳號中每個共用項目做成指向預設目錄對應項目的 symlink：歷史（Claude
  Code 的 `projects`、`todos`、`file-history`、`plans` 等；Codex 的 `sessions`、
  `archived_sessions`、`history.jsonl`、`session_index.jsonl`），預設目錄還沒有時會先建立，讓
  連結有目標；以及使用者自己的設定（`settings.json`、`CLAUDE.md`、`config.toml`、`AGENTS.md`、
  `skills` 等），預設目錄有時才連結。帳號自己已有的項目會保留：非空目錄、檔案，或指向別處的連結。
  以 rename 儲存共用檔案的 agent（Claude Code 的設定、Codex 的 config）會把帳號中的連結換成
  帳號自己的檔案，之後兩者各自變化，但絕不會寫穿到預設目錄。Codex 的 thread 資料庫透過 `CODEX_SQLITE_HOME`
  共用，伺服器自己沒有設定這個變數時，它設為預設目錄。憑證留在帳號中。Claude Code 的 `.claude.json` 記錄登入的
  帳號，不能共用；`Add` 會從預設目錄的檔案複製 MCP 伺服器、幾項選擇，以及每個專案的信任設定和
  允許的工具給新帳號，只複製一次。工作階段紀錄放在預設目錄中，所以不論由哪個帳號寫入，
  `lib/sessions` 和 `lib/agentlog` 都用伺服器自己的環境在那裡讀取。
- **設定。** `agentstate.Settings.Account` 是 agent 使用的帳號，在有帳號的對話中設定
  （`native.Config.Accounts`，Claude Code 和 Codex 由 `cmd/server` 的 `accountSource` 提供）；
  `SettingOptions.Accounts` 列出帳號、是否已登入，以及用量限制到何時為止。選擇的帳號是保存狀態中
  所選設定的一部分。每次啟動前，對話會解析它（`launchAccount`，不持有鎖，因為 `Env` 會先連結
  目錄），並以 `Resume.Account` 傳入；Claude Code 和 Codex 的 adapter 把它的 `Env` 加進行程的
  環境，登入提示也會在指令前加上這個變數。無法再使用的帳號會改用 `default`。
- **切換。** 換成另一個帳號時，`ApplySettings` 回傳 `ErrProviderRelaunch`，
  `ApplySettingsAndRelaunch` 就像重新啟動供應商一樣替換 agent：`beginAccountSwitch`
  （`ReasonAccount`）在同一個工作階段上啟動（`restartResumeLocked`），放下用量限制停止的暫停
  狀態，並忘掉舊帳號的用量限制。不接受同時改變帳號和供應商。
- **登入等待中切換。** 切換被接受後，狀態就會回報新帳號（`onAccountLocked`，啟動時也會呼叫，所以
  agent 等待登入的帳號就是設定值）。agent 等待登入時沒有 agent 能接受設定，因此 `applySettings` 只放行
  帳號變更（`accountChangeAwaitingLogin`），`SettingOptions` 只列出帳號；接著 `beginAccountSwitch`
  會像替換執行中的 agent 一樣替換它：退役會結束等待和它的重試計時器（嘗試往前推，已在進行的那次啟動
  會在建立 adapter 前被丟棄），並清除舊帳號的登入要求。登入若先完成，就會留下一個執行中的 agent，切換照常替換它。
- **新增。** `POST /accounts`（`lib/httpapi/accounts_api.go`，透過 `httpapi.Accounts`：對話的
  `native.Accounts` 加上 `Create`）以 `Store.Create` 建立帳號：名稱由 `CheckName` 檢查，目錄用
  `Mkdir` 建立，所以已存在的目錄（或放在那個位置的連結）會被拒絕，接著像 `Add` 一樣建立連結。它不碰
  對話；下一次 `SettingOptions` 就會列出它。切換到尚未登入的帳號後，agent 會等待登入，沒有 agent
  才知道的選項，所以 `PUT /settings` 回應的選項只有帳號。
- **用量限制。** 用量限制停止會記錄發生的帳號，直到限制重置（`StoredState.AccountLimits`；agent
  沒說時為一小時）。使用 `Policy.AccountAutoSwitch`（`--account-auto-switch`）時，
  一個效果會在不持有對話鎖的情況下列出帳號（`fxAccounts`），接著 `evAccounts` 若嘗試和停止仍是當初
  那一次、也沒有回合開始，
  就選出下一個帳號（`accounts.Next`：在目前帳號之後依序、已登入、未受限制），自行替換 agent
  （`ReasonAccountLimit`，伺服器的替換可以取代的自動替換），並讓停止的繼續立刻到期。新的 agent
  就緒後，佇列的 tick 會送出它（`ContinueIfDue`）。這次繼續帶有標記（`hold.switched`），所以它
  再停下時，只有 `--auto-continue` 才會再排定。

<a id="事件與對話狀態"></a>

## Emitter 保存對話狀態並通知訂閱者

`EventEmitter`（`lib/convstate`）保存用戶端讀取的內容：訊息、結構化訊息、時間軸、
請求、任務、佇列、狀態快照（狀態、生命週期、server ID、回合數、agent 的工作階段 ID、能力、設定、
含 prompt cache 的用量、用量限制造成的停止、等待重試的失敗回合、登入）。

- 訊息、結構化訊息、請求、任務或佇列的每次變更都會取得下一個序號（`seq`）；狀態和錯誤
  則整份重播，時間軸由 `GET /timeline` 讀取。對話以 `epoch` 識別，歷史被改寫時（收回訊息、
  重設、當機後還原）epoch 會改變。結構化訊息透過索引依 key 查找，所以有數萬則結構化訊息的接續
  工作階段也能一次載入。
- `GET /events` 以 server-sent events 串流變更：`message_update`、`status_change`、
  `rich_message_update`、`agent_error`、`request_update`，以及每 15 秒一次的 `heartbeat`。
  加上 `?sync=1` 時，串流會以 `session_sync` 事件開頭，並加上 `task_update` 和 `queue_update`
  （沒有選用 sync 的用戶端永遠收不到：有些用戶端遇到不認得的事件類型會出錯）；epoch 相符時只重播
  `since=<seq>` 之後的變更，事件也會帶有 SSE id，讓重新連線的 `EventSource` 從
  `Last-Event-ID` 接續。
- 收回訊息等無法用更新表達的變更，會產生新的 epoch 並結束對話訂閱。用戶端以舊 epoch
  重新連線後，會收到 SSE id 正確的完整重播。訂閱落後超過緩衝，或開啟工作階段需串流超過
  緩衝四分之一的結構化訊息時，也會結束訂閱。
- emitter 只保留對話的一個視窗（`window.go`）。有狀態資料庫時（`WithHotTasks`），只保留最近
  100 個任務（`DefaultHotTasks`）的結構化訊息和時間軸事件：每有任務開始，`trimLocked` 就放掉
  更早的部分（兩份清單中它們都排在前面），換成新的 slice 讓記憶體得以釋放，並重建索引。訊息和
  任務會留著，因為任務是從所有訊息推導出來的。`richBase` 是保留的第一則結構化訊息在資料庫中的
  位置，persister 的位置因此不會變。`Page` 把游標轉成一串任務（`PageRange`：帶編號的任務、第一個
  和下一個任務的 ID 與開始時間、是否到達最前面）；`MessagesIn`、`RichMessagesIn` 和
  `SessionEventsIn` 從記憶體讀出一頁，後兩者會在這頁涵蓋到已放掉的部分時回報，由 `lib/httpapi`
  改從狀態資料庫讀取。
- 完整重播只包含最近 20 個任務（`DefaultRecentTasks`，即 `recentLocked` 這一頁），並帶有目前的
  seq。從某個 seq 開始的重播，包含 emitter 保留的、該 seq 之後的所有變更，也包括較早的任務；早於
  `coldSeq`（已放掉的結構化訊息最後一次變更）的重播則改為完整重播。任務帶有 `number`，在 emitter
  交出任務時設定（`numbered`），不會存入資料庫。
- 給 `sync=1` 用戶端的完整重播會先送狀態和錯誤，接著從最新的任務往前送，每個任務先送它的訊息
  （依 ID 由小到大），再送它的結構化訊息，第一個任務之前的內容最後才送（`newestTaskFirstLocked`）：
  使用者正在看的任務會在較早的任務之前完整送達。沒有 `task_id` 的結構化訊息跟著它前一則走。其他
  重播維持原本的順序：訊息、狀態、結構化訊息。
- emitter 保留待處理的請求，以及最後關閉的 50 個（`native.MaxClosedRequests`）。更早關閉的請求
  被丟掉時不會送出事件，所以以 `since=` 接續的用戶端也要套用同樣的上限：手上已關閉的請求只留
  `closed_at` 最晚的 50 個，也就是完整重播會給的那些。聊天介面在 `mergeRequests` 裡這樣做。
- emitter 推導任務（`tasks.go`）。使用者訊息開始任務，執行中加入的訊息會
  steer 該任務；agent 閒置且沒有待處理請求時，任務結束。回答後若 agent
  暫時閒置，計時器會先留 3 秒讓它恢復工作；這段時間送出的訊息會開始新任務，因為 agent 沒有在工作。
  伺服器送出訊息前會先通知 emitter（`SendingMessage`）。結構化訊息抵達時，會取得目前任務的 `task_id`。
  還原或接續的訊息視為已完成的歷史紀錄。
- emitter 維護對話摘要（`summary.go`），包含 instance、狀態、`attention`（需要使用者處理的
  原因）、標題、最新任務、待處理請求、佇列和用量。有摘要訂閱者時，emitter 的每次呼叫只要變更了
  對話，就會在這次呼叫的所有變更完成後重新計算一次（回合結束時，agent 停止和任務結束
  在同一次呼叫裡），摘要不同才送出 `summary_update`；回覆文字增長不會送出摘要更新。
  只有 `/events?only=summary` 訂閱這些更新，串流另會送出心跳。`PUT /webhook` 可修改
  instance 的 ID 與網址，因此也會觸發摘要檢查，並重寫登記檔。
- agent 有 session log 可讀時，伺服器每分鐘計算一次摘要的 `spend`（`spend.go`）：
  `sessions.Store.Costs` 以增量方式讀取 log，再把總計中結束於最近 24 小時和 7 天內的各小時加總，
  金額和 token 都算（`SessionCost` 的每個小時兩者都記，所以一個呼叫的 token 只算一次，和金額算在
  同一處）。各供應商的小時（`ProviderCost.Hourly`）以同樣方式加總成 `providers`，只列出最近 7 天有呼叫的
  供應商。`EventEmitter.SetSpend` 只在金額、token 或各供應商的數字改變時才送出摘要，`updated_at` 記錄改變的時間。`scope` 是主機的
  主機名稱和 ID 加上 `sessions.Store.Scope`（agent、目錄的實際路徑、agent 存放 log 的位置）算出的
  雜湊值，讓 hub 對讀同一批 log 的兩個 Tendyard 只算一次。
- emitter 也記錄用戶端上次顯示對話的時間（`POST /tasks/seen`，聊天介面顯示對話時會呼叫）：
  最新任務在那之後才結束時就是 `unread`。狀態資料庫會保存這個時間；還原時若沒有，還原的任務
  視為已讀。
- 狀態在 `running` 與 `stable` 之間切換時，會觸發 `run.status_changed` webhook 事件。webhook
  要送對話的事件時（`task.*`、`request.*`、`message.*`、`tool.*`、`login.*`、`limit.*`、
  `agent.error`；只送 `instance.*` 的 webhook 用不到，hub 預設就是這樣），webhook observer 才會
  像 `/events` 用戶端一樣訂閱 emitter，把它的事件轉成這些 webhook 事件：emitter 的任務更新轉成 `task.*`，agent 的訊息在
  下一則開始或回合結束時才送出。`PUT /webhook` 會依設定啟動或停止它。observer 訂閱時 emitter 已有
  的內容，以及比 Tendyard 啟動時間更早的訊息（來自接續的工作階段）都不會送出。emitter 結束的訂閱，
  observer 會像用戶端以 `since` 接續那樣，從它處理到的 seq 重新訂閱。它只記得訊息和任務處理到哪裡、
  還在等結果的工具呼叫（最多 64 個）、最近 64 則帶有結果的訊息中已回傳的呼叫，以及尚未關閉的請求，
  對話重設時全部忘掉。傳送器從佇列依序一次送一個事件，失敗會重試，並以 `--webhook-secret` 簽章。
- `SetState` 接收整份對話狀態，和上一份比較：有變的部分合成一個 `status_change` 送出；每個部分
  在 agent 回報之前都不會出現（沒有設定的 agent 就不顯示設定），沒有 agent 執行時，功能和用量
  維持原樣。
- 有狀態資料庫時，emitter 會把每次變更交給它的 `Persister`，它在自己的寫入 goroutine 上從副本
  編碼訊息與結構化訊息，所以串流中的長訊息不會拖慢 emitter。這是通往狀態資料庫的唯一路徑：
  native → observer → emitter → `Persister`。保存的狀態在改變時交出（`SetStoredState`），
  工作階段參照則每次回報都交出（重設會刪掉它，參照不變時也一樣）。

<a id="新增一項對話狀態"></a>

### 新增狀態必須遵循 observer 與持久保存的介面約定

agent 回報或對話保存的值（訊息與請求以外）會當成狀態的一部分經過 observer：

1. 在 `agentstate.ConversationState`（`lib/agentstate/conversation.go`）加一個欄位；若它要在
   Tendyard 重新啟動後保留，就加在 `StoredState`，並給它 JSON 名稱。`Clone` 要複製它指向的內容。
2. 在 `lib/native` 裡改變它的地方設定它並呼叫 `stateChangedLocked`；`stateLocked` 把它放進狀態。
3. 在狀態更新中顯示：在 `convstate.StatusChangeBody`（`lib/convstate/events.go`）加欄位（可能
   不存在時加 `omitempty`），並在 `EventEmitter.SetState`（`events_status.go`）比較它。
4. 若同時監看多個實例的用戶端需要它，就加到 `instanceapi.SummaryBody`（`lib/convstate/summary.go`
   的 `summaryLocked`）和 `instanceapi.WebhookInstanceState`，也就是 `instance.*` webhook 事件的
   資料（`lib/httpapi/webhook_api.go` 的 `webhookInstanceState`）。
5. 執行 `make gen`，再到 `chat/` 執行 `bun run gen:api`，並補上文件。

`StoredState` 的欄位不必再改其他地方，就會在 `conversation_state` 的第 2 版裡保存、還原並交回
對話（見下文）。

<a id="訊息佇列"></a>

## 佇列依 agent 是否就緒依序送出訊息

agent 忙碌時，訊息會在 `s.queue` 等待；對 agent 最後一則訊息的人工回覆（`POST /handoff/reply`）
也以同樣的方式送出，同樣會在這裡等待。佇列有獨立的鎖，讀取不必等待伺服器的鎖；變更時也會
持有 `s.mu`。派送迴圈每 500 毫秒檢查第一則訊息能不能送出。到期的繼續或重試會先送出
（`beforeQueue`）。

能不能開始回合，所有呼叫端都問 `turnGateLocked`（`turngate.go`），它再去問 agent 的 supervisor
（`native.Supervisor.Gate`，見下文）。supervisor 看得到每一次替換 agent，不論是誰發起的，也看得到
更新模組向它登記的暫停（`registerHolds`：重新啟動 Tendyard 的更新、等 agent 閒置的更新）。Tendyard
停止、為了更新重新啟動，或正在替換 agent 時（包括結束後再啟動的 agent），什麼都不會開始：
`POST /message` 把訊息排入佇列，人工回覆協定不提供內容，重新啟動一律拒絕（不過它可以取代對話
自己對結束的 agent 所做的再啟動）。更新等 agent 閒置期間，繼續、重試和排隊的訊息也一起等；使用者自己送的
訊息照樣送給 agent。佇列的第一則訊息還要等到 agent 閒置，而且沒有用量限制或失敗回合暫停佇列。

被拒絕的訊息最多嘗試 5 次。可能重複送達的訊息會立即丟棄：已寫出但未確認的訊息
（`native.ErrUnconfirmed`，原因可能是逾時、取消或 agent 結束）。寫入 stdin 會隨呼叫的
context 結束，避免不再讀取的 agent 佔住 `s.mu`。

訊息也能 steer 或中斷目前回合。佇列變更會在佇列鎖之外以 `queue_update` 送到 emitter，
並帶版本號，供 emitter 捨棄晚到的舊變更。佇列會隨對話一起持久保存，每次變更都會寫入（佇列的 `onChange` 呼叫 `storeQueue`）：
當機後，已送出或已刪除的訊息不會再送一次。

<a id="持久保存"></a>

## 持久保存的狀態在重新啟動後還原對話與 hub 紀錄

`lib/statedb` 使用純 Go 的 `modernc.org/sqlite`，把對話保存在 SQLite，支援 `CGO_ENABLED=0`
建置。emitter 會交付每次變更。

- 資料表有 `messages`、`rich_messages`、`session_events`、`requests`、`queue`、`tasks`（每個
  任務以伺服器編碼後的形式、依開始它的訊息 ID 保存），以及
  `meta`：保存 agent 類型、transport 和工作目錄、epoch 與 seq、工作階段參照與名稱、對話保存的
  狀態（`conversation_state`，見下文）、透過 API 修改的 webhook 設定（附啟動參數的指紋，
  參數改變時以參數為準）、用戶端上次顯示對話的時間
  （`seen_at`），以及哪些 Tendyard 可以寫入這個檔案、最後由哪個寫入（見下文）。
- 寫入會先排隊，每 200 毫秒在一個交易中寫入，所以串流不必等待磁碟。正常關閉時會將檔案標示為
  已正常關閉；當機之後，對話會換成新的 epoch，用戶端會重新載入完整的對話。
- 提交失敗的一批寫入會放回之後排隊的寫入前面，依 key 和它們合併，50 毫秒後重試，之後每次加倍，最多
  30 秒（`write.go`）。`Flush`（SIGUSR1、歷史紀錄的讀取）會立刻嘗試並回傳錯誤。連續失敗四次後呼叫
  `OnWriteError` 一次，寫入再次成功時呼叫 `OnWriteRecovered`；`restoreState` 把它們轉成聊天室中的警告。
  保留的寫入會存著編碼好的資料列（訊息和結構化訊息在第一次嘗試時編碼，重試時沿用）。保留的寫入超過
  64 MiB（`maxKeptBytes`：資料列加上每筆 256 位元組；同一個 key 的寫入會互相取代，所以這是故障開始後
  變更過的資料列）時會丟棄：包著 `ErrChangesDropped` 的錯誤會回報，`Close` 也會回傳。`Close` 對失敗的最後一次寫入最多
  嘗試三次，最多等 10 秒；沒能寫入的變更會讓檔案不被標示為已正常關閉，下次啟動時對話會換成新的 epoch。
- `LoadRecent` 載入訊息和任務，但結構化訊息和時間軸事件只載入最近的任務（`Snapshot.Window`，
  加上 `RichBase`）。結構化訊息依任務順序以位置排列，事件依時間順序以 ID 排列，所以 `history.go`
  用二分搜尋找出一個任務的第一筆，每次只讀一列的 `task_id` 或 `time`（`json_extract`），不必改
  schema。`RichMessagesOf` 和 `SessionEventsOf` 讀一頁，`EachSessionEvent` 和 `EachEarlier` 則
  每次讀 500 列，讓等待資料庫唯一連線的寫入可以在中間執行。時間軸匯出和上傳檔清理都用這兩個；
  清理在伺服器的鎖之外讀取較早的結構化訊息和事件。
- 檔案以獨占鎖定模式搭配 WAL 開啟，所以第二個 Tendyard 無法使用它；新建立的檔案權限為 0600。
- 啟動時伺服器會還原對話、佇列和工作階段參照；對話會把參照交給 factory，讓 agent
  接續它自己的工作階段。還原後，先前待處理的請求會標示為已過期。
- 無法讀取的資料列會記錄後略過，讓伺服器仍能啟動。編號的 migration 負責更新資料表結構，
  `PRAGMA user_version` 記錄版本。
- 每個 migration 都標明執行後最舊可以寫入檔案的結構版本。只新增資料表或欄位的 migration 沿用
  先前的值，所以較舊的 Tendyard 可以繼續使用較新版本 migrate 過的檔案，並維持檔案的結構版本不變。
  改變較舊 Tendyard 寫入內容的 migration 會提高這個值，並記錄在 `meta`（`min_writer_schema`，
  附上帶來它的版本）；較舊的 Tendyard 遇到這種檔案會拒絕啟動，並指出需要的版本。`meta` 也記錄
  最後關閉檔案的 Tendyard（`writer_version`）。
- `conversation_state` 把為工作階段選擇的設定、用量限制造成的停止和等待重試的失敗回合存成一個
  JSON 物件：`{"version": 2, "settings": {...}, "limit_stop": {...}, "retry_wait": {...}}`；
  重設時保留。新增欄位不改版本，較舊的 Tendyard 讀它認得的部分；會誤導舊版的改變才提高版本。第 2 版把
  供應商與模型存成一組，因為只還原模型可能在錯誤的端點上選用它。遇到更高版本的 Tendyard 啟動時不帶保存的狀態，之後的狀態
  變更與正常關閉也會保留這個未知的 envelope，不會用預設值覆寫。
- 較舊的 Tendyard 不認得的資料，它重設或移除訊息時也不會清掉。還原時，訊息已不存在或已換成
  另一則的任務會丟棄；訊息資料列無法讀取的任務也一樣。
- 上傳的檔案放在 `<state-db>.uploads`，與資料庫一起保留（沒有狀態資料庫時放在暫存目錄，停止時
  刪除）。啟動時、每小時，以及重新啟動或切換工作階段清空對話後，`upload_prune.go` 會刪除對話
  （訊息、rich message、時間軸、請求、佇列）完全沒有引用、而且超過 7 天的 checksum 目錄：只要
  有一串十六進位字元包含該 checksum 就算引用，路徑、`/uploads` URL 和 JSON 都涵蓋在內；修改時間
  和這個伺服器最後一次存入它的時間都要超過 7 天。這 7 天是留給瀏覽器的草稿，草稿的附件還不在對話裡。
  只有以 checksum 命名、裡面只有一般檔案的真實目錄會經由 `os.Root` 刪除；symlink 和其他東西
  都不會動。有刪除檔案時，會以 Info 記錄刪除的數量和 bytes。

hub 把狀態保存在 `--state` 旁、以它命名的一個 SQLite 資料庫（`DatabasePath`：預設的 `instances.json`
是 `hub.db`，`<name>.json` 是 `<name>.db`；`lib/hubdb`；由 `lib/hub/storage.go` 開啟）。hub 的每個部分（store、活動、delivery ID、推播、派工的狀態）把狀態放在
記憶體、標記變動，並實作 `hubdb.Part`：背景的 flusher 在各部分要求的最短延遲（一秒）內，把所有標記的部分
寫進同一個 transaction，所以一起發生的變動會一起 commit；transaction 失敗的部分一秒後再寫一次。
`Update` 立刻寫入，給確定保存後才回應的變動用（供應商、新的推播金鑰、GitHub App）。`Close` 寫入剩下的部分。
store 只寫有變動的實例，一個實例一列（`instances`：JSON 格式的紀錄、是否停止、活動鍵、確認過的網址、進行中
區段的開始時間），每個工作區段也各自一列（`work_spans`），在區段結束時插入一次，超過保留的 7 天就刪除。
hub 的設定（`"favorites"`，即 `hubSettings`，經由 `store.updateSettings` 修改）是一份 document。hub 處理過的
webhook 事件的 delivery ID 也是一列一列（`deliveries`），保留到各自的簽章失效，所以重新啟動後重送的事件同樣
會被拒絕；它們依時間過期，不依數量。schema 版本以 `PRAGMA user_version` 做 migration；較新的 hub 的資料庫會讓
hub 停止啟動。同一時間只有一個 hub 能開啟資料庫（`locking_mode=EXCLUSIVE`、`ErrInUse`）。

5.17 之前的 hub 用的是 JSON 檔案，5.17 到 5.24 第一次啟動時會匯入它們。還沒有資料庫的 hub 若在旁邊看到其中任何一個，
或看到 `--state` 是其他名稱的 5.17 hub 在 `<name>.json.pre-sqlite` 旁留下的 `hub.db`，就不啟動（`checkLegacyFiles`），
不會從空的狀態開始（[儲存、備份與降版](hub.zh-TW.md#儲存備份與降版)）。

推播在資料庫保存一份 document（`push_store.go`）：VAPID 私鑰在 hub 第一次啟動時產生並寫入，
讓瀏覽器的訂閱在重新啟動後仍然有效；裝置，以及從設定中移除的裝置 ID（`revoked`，最近 200 個），由 `hubdb.DocumentWriter`
在變動後一秒內和 `Close` 時寫入，所以推播服務的回應不必各自寫一次檔。一台裝置就是一個訂閱，加上它的
名稱、設定（`PushPrefs`，`push_prefs.go`）、它的推播服務最近一次收下和拒絕推播的時間，以及 `expires_at`：
頁面每次載入都會為它續期（`PUT /api/push/subscription`），帶著 session cookie 時，它隨那個 session 結束
（簽發時間 + 30 天）；`token_id` 是 hub token 的 HMAC，換了 token 啟動的 hub 會忘掉這台裝置。
從設定中移除裝置（`revoke`）後，它的頁面續期會回 410，直到那個頁面重新開啟推播（`enable`），頁面接著會關掉推播；
帶著 endpoint 登出（`DELETE /api/session`）會在 hub 上移除這台裝置，不論瀏覽器自己的取消訂閱結果如何。
超過 50 台裝置時，新的裝置先取代 session 已結束的，再取代最舊的。API 以 endpoint
的 SHA-256 前 8 個位元組指稱裝置：持有 endpoint 就能推播，所以它不會離開 hub。

notifier 在 `push_notify.go`。其中一個像瀏覽器的串流一樣訂閱 store，為每個實例記住它在等什麼
（`instanceapi.AttentionKey`）和最近的任務。看到某個實例的第一筆狀態時，只記下這些。出現新的等待，或看過正在
執行的任務結束、沒有在等什麼時，啟動 5 秒的計時器（`pushDelay`，用 hub 的時鐘）；時間到時，實例仍是那個狀態
才推播：為同一件事需要你且沒有靜音，或同一個任務已結束且未讀。另一個跟著派工（`Subscribe`、`Board`），job 的
pull request 出現，或 job 變成 `failed` 或 `done` 時，立刻推播。每台要收這則推播的裝置（`PushPrefs.wants`：
推播的種類、agent 的群組或釘選（只算目前有 agent 的群組），以及裝置時區裡的勿擾時段）各自拿到為它加密的 payload（`{"kind", "title",
"body", "id", "issue", "tag", "badge"}`，`badge` 是當下需要你的 agent 數），每個實例或 issue 一個 `Topic`，
讓還留著舊推播的推播服務以新的取代，每個推播服務一個 VAPID token，用到到期前一小時；推播服務回 404 或 410
的裝置會移除。推播由 pusher 在背景送出（`goSendAll`），`Run` 返回前會等它們送完（`stop`）。頁面的 service worker
（`chat/public/hub/sw.js`）設定 app 圖示的徽章，並顯示推播，除非 hub 頁面有某個視窗位於焦點（Safari 一律
顯示，因為推播沒顯示任何東西的訂閱，Safari 會結束它）。點通知時，聚焦 hub 頁面的一個視窗並由它開啟 agent 或
issue（`usePush`）；沒有開著的頁面時，以 `#<id>` 或 `?issue=<key>` 開啟頁面。頁面開著時，由它自己設定徽章。

活動（`lib/hub/activity`：`activity.go`、`activity_db.go`）是資料庫裡的資料列，和其他部分一起寫入，只寫有變動的列：最多存
一年的小時（`activity_hours`），每小時以 Unix 秒表示的開始時間為鍵。工作時間在每個
區段結束時加入，依涵蓋的小時拆開；活動記得每個實例算到哪裡（`counted`），所以同一個區段不會加兩次：
啟動時從實例的區段補算，或請求時加上進行中的區段，都不會重複。摘要還可能列出的 48 小時內，每個 scope
的花費分開保存（`recent`），寫入時取代舊值，不累加；超過 48 小時就併入各小時的合計。無法解析或版本
不同的 `activity.json` 不會匯入，活動重新開始記錄：裡面是統計數字，不是 hub 執行時需要的資料。

除了各小時，活動還依 UTC 日期保存一份細目（`activity_by.go`，`activity_by` 資料列，從 `by_since` 開始）：
`agent/<種類>`、`project/<名稱>` 以及 `dispatch/issues`、`dispatch/pull_requests`、`dispatch/merged`
這些鍵下，每天一列工作秒數、USD 和次數。工作時間和合計一起加入（`AddWork` 收到實例的
`activity.Who`，由 `followActivity` 從 store 的 `changeWork` 交給它）；scope 的花費在併入合計時加入，算給最後設定那些小時的實例所屬的 agent 和專案
（`scopes`，scope 還在 `recent` 時一起保存）。`Activity.CountIssues` 和 `notifyIssues` 一樣跟著
派工的看板，每個 job 的每一輪只算一次（`countJobs`）：活動記得上次計算時每個 job 的位置（`activity_jobs`），計數和
這個標記在同一個 transaction 裡 commit，所以 hub 不論在哪個時間點被砍掉，每一輪都只從資料庫記得的位置算一次；
資料庫第一次啟動時，只記下 job 目前的位置。細目最多保留 500 個鍵（`maxActivityKeys`；agent 和派工的鍵一定保留），保留期間和各小時
相同。`GET /api/wrapped`（`wrapped.go`）和 `GET /api/activity` 一樣用 `activity.totals` 算出那一年
每天的合計，加總那些日子的細目（UTC 日期算在它中午所在的當地日期），其餘交給純函式 `summarizeYear`。

hub 資料庫裡的每份 document 在 `documents` 資料表記著它那一類的版本，由 `hubdb.LoadDocument` 檢查：
版本不同或無法解析的 document 會讓 hub 停止啟動（`settings`、`push`、`providers`），
只有 `openrouter` 例外：它是快取，會略過，直到下次更新取代它。派工自己讀它的 document（`dispatch`，由 `decodeState`
檢查 JSON 裡的 `version`，以及 `github_app`），讀不懂時同樣不啟動。launcher 的 `jobs.json` 也用同樣的方式讀取
（`lib/host/jobs.go` 的 `loadStore`：損壞或版本不同的檔案會讓 launcher 停止啟動），並經由 `lib/atomicfile` 整份寫入。

供應商帳本（`lib/providerlog`）是設定檔旁的 `provider-ledger.jsonl`（預設為
`~/.agentapi/provider-ledger.jsonl`），權限 0600，同一台主機上這位使用者的所有 Tendyard 共用。每一行是一筆紀錄，
`{"at": "<RFC 3339>", "agent": "claude", "session": "<agent 的工作階段 ID>", "provider": "<ID 或 default>"}`，
以 `O_APPEND` 一次寫入。Tendyard 在第一次附加時、之後最多一天一次，丟掉超過 90 天的紀錄；只有真的有這麼舊的
紀錄時，才透過 `atomicfile` 重寫檔案。附加和重寫輪流取得 `provider-ledger.jsonl.lock`（`lib/filelock`），
不會因此遺失紀錄。讀取時只讀上次之後新增的部分；檔案變小，或上次讀到的最後一行已經不在原處（被重寫）時，
從頭重新讀取。工作階段的紀錄被丟掉後，它的呼叫算 agent 自己的；agent 每次啟動都會記一筆新的，所以只有
在同一個供應商上連續跑了 90 天、中間沒有重新啟動或切換的工作階段，才會失去它的紀錄。

SIGUSR1 會把排隊中的變更寫入狀態資料庫。

<a id="重新啟動與更新"></a>

## 重新啟動前先驗證替換程式，再交接工作

- `DELETE /messages` 會清除對話、請求和佇列並重新啟動 agent；新的 agent 啟動前，Tendyard 會執行
  `claude update`、`codex update`、`pi update --self` 或 `agy update`（`cmd/server/agents.go` 的 `agentSpec.update`，
  只在直接執行 CLI、不是包裝程式時），最多 3 分鐘，在獨立的 process group 中執行，並持有使用者
  快取目錄裡的鎖（Linux 為 `~/.cache/agentapi/codex-update.lock`），所以執行同一個 CLI 的多個實例
  會輪流更新。agent 關閉後，由 `Restart` 開始新的工作階段，並重新讀取 CLI 的 `--version`。
- 替換 agent 只有一個負責者：生命週期的轉移函式（`lib/native/machine.go`），由對話的 supervisor
  （`native.Supervisor`，`lib/native/supervisor.go`）記錄每一次替換；兩者都由對話的鎖保護。每一次
  替換都經由它們開始：伺服器發起的（重新啟動、開啟另一個工作階段、
  切換供應商、更新 agent 的 CLI），以及對話自己發起的（結束的 agent 再啟動、供應商切換失敗後的
  復原、檢查登入時啟動新的 agent）。伺服器發起的替換彼此以 409 拒絕，但可以取代對話自己發起的
  替換；每次替換只算一次，帶著只會遞增的世代編號，並以 `replacing`、接著 `done`（新的 agent 可以
  接受回合或在等待登入）或 `failed` 通知 `Observer`。`Launches` 計算已經開始啟動的 agent 數。
- 伺服器發起的替換分成兩步。`BeginRestart`、`BeginSwitch`、`BeginRelaunch` 和
  `BeginProviderSwitch` 向 supervisor 開始替換，並在 `s.mu` 底下讓舊 agent 退役：之後忽略它的
  事件；有回合在執行或正在壓縮 context 時，`BeginSwitch` 會以 `ErrTurnActive` 拒絕，而且不改動
  任何東西。`Replacement.Run` 接著在不持有 `s.mu` 的情況下關閉舊 agent、更新 CLI 並啟動新的
  agent（`runReplacementLocked`）；在新的 agent 開始啟動前就失敗或 panic 的替換算是 `failed`，
  它的舊 agent 會被關閉。
  這段期間 supervisor 會暫停佇列，其他替換和人工回覆協定會得到 409 或沒有內容，不需要 `s.mu`
  的請求（`/status`、`/handoff`、`/queue`）照常回應。Stop 會取消進行中的重新啟動。接續工作階段
  的歷史會在取得 `s.mu` 之前讀取。
- agent 結束後由對話再啟動（見 [Native adapter 把各 agent 協定轉成共用事件](#native-transport)），不使用 `s.mu`：從結束到
  agent 再次執行算一次替換，不論要啟動幾次，所以這段期間訊息會在佇列中等待。最後一次嘗試失敗
  後，伺服器繼續提供服務，生命週期為 `failed`，直到重新啟動或切換工作階段啟動新的 agent。
- Tendyard 本身收到 SIGUSR2 時會原地重新啟動（見[啟動時連接 agent 與 server，關閉時釋放資源](#啟動與關閉)），改用更新放在原啟動
  路徑上的執行檔。使用 `--state-db` 時會還原對話，agent 也會接續原本的工作階段；沒有時 agent
  同樣會接續工作階段（`AGENTAPI_RESUME_SESSION`），對話則從工作階段的紀錄讀回。`agentapi restart [port…|--all]`（`cmd/restart`）讀取登記目錄（呼叫者的；透過 `sudo`
  執行時是 `SUDO_USER` 的家目錄），挑出這台主機上、行程屬於該使用者、執行的是 `agentapi server`
  （`/proc/<pid>`，其他系統用 `ps`）且能原地重新啟動的登記檔，逐一送出訊號（自己所在的那個最後），
  並等每個實例以新的 server ID 重新登記、在原連接埠回應 `GET /status`。新執行檔沒通過停止
  前的檢查（`--version`、`--validate`）時，Tendyard 照原樣繼續執行，指令會在 `--timeout` 到了之後
  回報，原因寫在它的紀錄裡。`agentapi update --restart` 會對仍在執行舊執行檔的 Tendyard 做同樣的事。
  hub 不會原地重新啟動，由服務管理工具重新啟動。
- 開啟 `--allow-update` 時，`POST /update`（`update.go`）會把 Tendyard 更新到最新發行版並原地重新
  啟動，由一個跟著伺服器生命週期的 goroutine 執行。`checking` 查詢發行版，並以 `--version` 執行
  磁碟上的程式。`downloading` 把發行版安裝到程式的位置（`lib/selfupdate`）；共用程式的另一個
  Tendyard 已經更新過、磁碟上的程式夠新時就略過。`waiting` 會暫停佇列，到期的繼續和重試也一起等，
  直到 agent 沒有進行中的回合、壓縮或待回覆的請求（`native.Conversation.Busy`；已經結束的 agent
  沒有這些），而且沒有替換在進行。這段等待（`idle_restart.go` 的 `idleWaiter`，更新 agent 的 CLI
  時也共用）會在每次狀態變化、每次替換有變化（`Supervisor.Changes`：替換結束時不一定改變狀態）、
  以 `"now"` 催促時，以及每秒檢查一次。`restarting` 在 `s.mu` 底下開始：從此
  訊息留在佇列、不會開始重新啟動 agent，人工回覆協定也不提供內容。接著呼叫和 SIGUSR2 相同的
  重新啟動。`"now"` 會略過等待，`DELETE /update` 在重新啟動前都能取消更新。失敗時（包括重新
  啟動前的檢查：新發行版無法以目前的設定或狀態資料庫啟動），狀態變成 `failed` 並附上錯誤，伺服器
  繼續提供服務。每一步都會改變摘要的 `update`，`summary_update` 會把它帶給 hub。每次請求都會
  重新解析程式路徑，`blocked` 也每分鐘重新檢查，所以中途設好的 symlink 會馬上生效。
- 同樣開啟 `--allow-update` 時，`POST /agent/update`（`agent_update.go`）會更新 agent 的 CLI，並在
  原本的工作階段上重新啟動 agent。伺服器的 `agentCLI` 保存 `agent_cli`：版本取自 CLI 的 `--version`，
  在啟動時、更新後，以及會順便更新的重新啟動後讀取（`httpapi.AgentCLIConfig.Version`，一次只跑一個，
  10 秒）；更新的進度以 `SetAgentCLI` 發布，會送出 `status_change` 並改變摘要。一個跟著伺服器生命週期
  的 goroutine 執行 CLI 的更新指令（`AgentCLIConfig.Update`：`cmd/server` 的 `agentUpdate`，指令和鎖都
  與重新啟動時相同），再讀取版本；版本沒變就以 `done` 結束，不重新啟動。`waiting` 和更新 Tendyard
  時一樣會暫停佇列，等待方式也相同，直到 agent 不再 `Busy`、也沒有替換在進行；`"now"` 會略過等待。
  `restarting` 以 `native.Conversation.BeginRelaunch` 讓 agent 退役（對話保留，新的 agent 會像結束後
  再啟動那樣接續工作階段），只以 `Replacement.Start` 執行 `runReplacementLocked`，所以不會再更新一次
  CLI。CLI 安裝完成後才啟動的 agent（`Supervisor.Launches`），不論是哪一次替換啟動的，執行的都已經
  是新的 CLI，更新直接以 `done` 結束，不會再重新啟動一次。`DELETE /agent/update` 只能在 `waiting` 時取消。
- `/status` 會回報生命週期：`starting`、`ready`、`running`、`restarting`、`exited` 或
  `failed`。前三種由 `EmitStatus` 依對話的狀態推得；其他的由伺服器依 supervisor 的事件設定
  （`nativeObserver.Replacement` 呼叫 `SetLifecycle`：替換進行中為 `restarting`，失敗時為 `failed`），
  狀態不會取代它們（舊 agent 在重新啟動期間可能仍會回報），直到替換完成時的 `ReleaseLifecycle`。

<a id="shell-終端機"></a>

## Server 在 agent 之外管理一個共用 shell

`lib/shellterm` 會在 agent 的工作目錄、以虛擬終端機（`creack/pty`）執行一個 login shell，
環境變數和 agent 相同，但不含 Tendyard 自己的變數。第一個用戶端開始觀看時它才啟動，沒有人
觀看時也會繼續執行。它的輸出會寫進 256 KiB 的捲動緩衝區（從行首截斷）和每個觀看者的緩衝區。
捲動緩衝區是環狀的，加入一段輸出所花的時間只和那段輸出的長度成正比，與緩衝區大小無關。落後
512 個區塊的觀看者會斷線，重新連線後再取得捲動緩衝區。`GET /terminal` 串流 `output`
（base64）和 `exit` 事件，`POST /terminal/input` 輸入按鍵，一次一個請求；程式不讀輸入、終端機的緩衝區滿了時，
請求最多等 10 秒，之後以 503 放棄（用戶端離開時也會放棄）。`/terminal/resize` 調整大小，
以最後一次調整為準。`GET /terminal/ws`（`terminal_ws.go`；huma 不支援 WebSocket，所以是 chi 的路由，
使用 `github.com/coder/websocket`）在一條連線上以 JSON 訊息處理這三件事，給位在「每個請求都很慢」的
proxy 後面的用戶端使用。它讀取和串流相同的觀看者 channel，所以慢的 socket 不會拖住 shell；一個負責讀取
的 goroutine 依序輸入按鍵，伺服器每 25 秒 ping 一次。聊天介面（`lib/terminal-connection.ts`）使用
socket，socket 在第一則訊息前就關閉時，改用串流和請求。關閉時會掛斷終端機，2 秒後終止 shell 的 process group。

<a id="檔案"></a>

## 檔案端點在範圍與大小限制內讀取工作目錄

`GET /files/content` 和 `GET /files/diff` 提供聊天介面的檔案檢視器。路徑不存在時，檢視器會向
`GET /files/find` 查詢工作目錄底下路徑結尾相符的檔案（不分大小寫）：以廣度優先走訪，略過隱藏
目錄、相依套件和 Go 的 module cache（除非路徑本身就在裡面），並在走過 50,000 筆或 2 秒後停止。
路徑在 agent 的工作目錄內解析，並追蹤、檢查 symlink；也可以用絕對路徑指向這台主機的暫存目錄
（`TempDirs`：`os.TempDir`，Unix 上另有 `/tmp`），agent 會把暫存檔寫在那裡；那裡的檔案在該目錄內
開啟（`os.Root`），symlink 無法通到外面。只讀取一般檔案，最多 1 MiB。diff 在儲存庫
中只以唯讀方式執行 git（`rev-parse`、`ls-files`、`cat-file`，並關閉 fsmonitor），再在暫存目錄中
以 `git diff --no-index` 比對已 commit 和目前檔案的副本，不使用使用者或系統的 git 設定，所以不會
執行儲存庫設定的任何程式。

`GET /git/changes` 和 `POST /git/draft`（`lib/gitdraft`）對整個儲存庫遵守同樣的規則。git 只列出
tree 和 index（`ls-tree`、`ls-files --stage --debug`、`ls-files --others`）、印出物件（`cat-file
--batch`，不套用 filter），以及讀取 ref 和 commit（`rev-parse`、`symbolic-ref`、`merge-base`、
不檢查簽章的 `log`），並關閉 fsmonitor、拒絕 lazy fetch 和所有傳輸協定（`GIT_NO_LAZY_FETCH`、
`GIT_ALLOW_PROTOCOL`）。index 和工作樹由 Tendyard 自己比對：先看 index 記下的 stat 資料（大小和
mtime，除非檔案是在寫入 index 的同一刻改的，也就是 racily clean），否則就像 git 計算 blob 一樣
雜湊檔案內容。因此被 filter 改寫的檔案（Git LFS、換行字元）只要 stat 資料變了，就會顯示為已修改。
擬稿用的 patch 和檔案檢視器的 diff 一樣，是在暫存目錄中比對兩邊的副本：最多 300 個檔案、每邊
1 MiB、合計 32 MiB，再截到 200,000 位元組，由各檔案公平分配、在行尾切斷（`TruncateDiff`），
所以一個很大的產生檔不會擠掉其他檔案。`Drafter` 一次只跑一份草稿，最多 90 秒，使用 `cmd/server`
指定的 agent CLI（`gitDraftAgent`：adapter 執行的程式），prompt 從 stdin 傳入，環境是
`procenv.ForAgent` 的；見[安全性](security.zh-TW.md#擬稿會執行-agent-的-cli)。

預覽使用同樣的根目錄。`GET /files/preview`（`lib/htmlpreview`）回傳的 HTML 檔中，
以相對路徑引用的樣式表、腳本、圖片、字型和影音都會轉成 data: URL：只收副檔名符合用途的檔案
（樣式表必須是 `.css`，腳本必須是 `.js`），不接受隱藏目錄內或檔案所在根目錄外的檔案，每個最多
4 MiB，合計 16 MiB。不論樣式表 import 同一個檔案多少次，每個檔案只讀一次；16 MiB 用完後就不再讀取，
請求結束時也會停止。聊天介面把頁面放在設了 `allow-scripts`、但沒有 `allow-same-origin` 的
sandbox iframe 中，iframe 載入 `preview-frame.html`（`chat/public/`），再把聊天介面傳來的頁面寫進
自己：`srcdoc` 會繼承聊天介面的 Content-Security-Policy，而它只執行聊天介面自己的行內腳本；伺服器則
替這個頁面送出專屬的政策（`lib/httpmw/csp.go` 的 `previewCSP`，和頁面裡 `PREVIEW_CSP` 的 meta 相同）。
頁面沒有 origin，所以它的腳本讀不到聊天介面，也無法帶著 session cookie
呼叫 API，而且頁面引用的東西都不會從 Tendyard 載入（前面若有代理，代理的 cookie 也帶不過
去）。`GET /files/image` 和 `GET /uploads` 一樣依內容判斷點陣圖，另外也依副檔名提供 SVG
（`GET /uploads` 從不提供 SVG）；兩者都會加上 `nosniff` 和會開啟 sandbox 的
Content-Security-Policy。`GET /files/pdf` 只提供前 1 KiB 內有 `%PDF-` 的一般檔案，最多 50 MiB
（超過回 413），以 `application/pdf` 和相同標頭送出；`http.ServeContent` 會處理 Range 請求。聊天介面
用 pdf.js 繪製，打包工具把它的 worker 輸出成聊天介面的一個 chunk，所以聊天介面的政策
（`worker-src 'self'`）不需要放寬；pdf.js 不使用 WebAssembly，政策也就不需要 `'wasm-unsafe-eval'`。

上傳的檔案存成 `<checksum>/<name>`（`upload_store.go`），checksum 是內容 SHA-256 的前 8 bytes，
所以路徑不會改變；沒有被引用的檔案在 7 天後刪除（見[持久保存的狀態在重新啟動後還原對話與 hub 紀錄](#持久保存)）。

<a id="安全模型"></a>

## 存取控制保護 agent 已具備的操作能力

- 系統沒有獨立的使用者帳號或角色。通過 token 驗證（若已啟用）及主機、來源檢查的用戶端，
  即可使用 agent 的能力：
  agent 以 bypass 權限模式啟動，shell 終端機可以執行指令。
- `--api-token`：以固定時間比對。瀏覽器透過 `POST /auth/session` 登入，它會設定一個
  HttpOnly、SameSite=Strict 的 cookie，裡面存的是 token 的 HMAC 而不是 token 本身，所以更換
  token 會讓所有瀏覽器登出。靜態的聊天介面檔案和 `/auth/session` 會略過 token 檢查；登入時
  會自行檢查 token。
- `--bind` 限制誰能連線，`--allowed-hosts` 決定接受哪些 `Host` 標頭（預設接受 `localhost` 和任何
  IP 位址，用來防範 DNS rebinding），`--allowed-origins` 決定哪些來源可以從
  瀏覽器呼叫 API。其他來源的網頁送出會造成改動的請求（GET、HEAD、OPTIONS 以外）時，除非那個來源
  列在清單上，否則一律拒絕；`*` 不信任任何來源（`lib/httpmw/crossorigin.go`：net/http 的
  `CrossOriginProtection`，加上清單裡含 `*` 的來源）。server 和 hub 都以同樣方式檢查 WebSocket
  的升級請求；hub 的 session cookie 只是 SameSite=Lax。
- server、hub 和 launcher 給用戶端 10 秒送完請求的標頭，閒置 2 分鐘的 keep-alive 連線會關閉。
  回應寫多久則不設限，因為事件串流會一直開著。hub 以 secret 簽章、不需要 session 的路由（`/hooks`、
  `POST /api/providers/sync`、launcher 換 token）也只給 10 秒送完 body（`boundBodyRead`）。
- 上傳的檔案存放在私有目錄，只回傳圖片。工作目錄和暫存目錄（`/tmp`、`$TMPDIR`，以絕對路徑指定）以外的檔案無法開啟。
- webhook 會把設定要送的內容（包括對話）送到它的網址，而 `PUT /webhook` 可以修改網址；它的
  HMAC secret 只能寫入、無法讀回。
- 透過 API 更新預設關閉，要用 `--allow-update`（或設定檔中的 `allow-update: true`）開啟。它只會從
  GitHub 安裝 k1dav-c/agentapi 符合這個平台的最新正式發行版：下載的檔案必須符合發行版的
  `checksums.txt`，執行起來也必須是那個版本，請求無法指定版本或網址。Tendyard 從不執行 `sudo`，
  只取代使用者能寫入其目錄的程式，否則回報一次性的修正方式（`blocked`）。`POST /update` 會造成
  改動，所以其他來源的網頁送不出這個請求；它也和其他端點一樣需要 token。
- hub（`lib/hub`）持有實例的 API token，只會送到以它的 secret 簽章的事件（timestamp 和 body 的
  HMAC，不超過 10 分鐘，每次傳送只處理一次）或已登入者加入的實例網址。代理只轉送到已連上的實例
  （hub 正從它的網址讀到這個實例的摘要），所以連線中不轉送，網址由另一個實例回應時（摘要裡是
  別的實例 ID）也不轉送。事件必須寫明是哪一次執行（`server_id`），而且只能搬動 hub 確定網址已失效的
  實例（超過連線寬限仍連不上，或那裡回應的是另一個實例），已連上或連線中的實例、手動加入的實例
  一律不動；實例搬走後，hub 不再送出它自己的 token。檔案記下 hub 最後一次讀到各實例摘要的網址，hub
  重新啟動後先從那裡追蹤。每台加入的主機都有同一個 secret，所以任何一台仍然可以把新的實例 ID，或位址
  已經不回應的實例 ID，指向自己的位址，拿到 `--instance-token`；每台主機各用一把金鑰才能根除。job 的 Tendyard 則改用它的 launcher 的 token（`instance.token`，放在 launcher token 背書的 `host.*` 事件裡），hub 只把它送給 ID 是某個 job、網址又位在那個 job 所在主機的 launcher 位址上的實例。
- 派工（`lib/dispatch`）只採計 hub 讀到的、job 目前這次 run 的 Tendyard process（`server_id`）送來的
  `task.*` 事件：hub 傳入以那次執行讀到這個實例摘要的網址（`taskInstanceURL`），`TaskEvent` 檢查
  這個網址位在 run 所在主機的 launcher 網址的位址上；launcher 網址有綁定的 launcher token 背書
  （`sameMachine`）。在自己的位址宣告某個 job 實例 ID 的主機，改不了那個 job 的狀態或花費；複製實例
  ID 和執行的主機仍然可以，因為每個事件都是用共用的 secret 簽章。hub 只呼叫 http 或 https、不含帳密的
  launcher 網址，而且位址必須通過 `checkLauncherAddr`（沒有 `--allow-loopback-launchers` 時不能是
  loopback，也不能是 link-local 或未指定位址）：`HostEvent` 檢查一次，名稱解析後每次連線再檢查一次
  （`newLauncherClient` 裡 dialer 的 `Control`，不經 proxy、不跟隨重新導向，`launcher.go`）。內網位址
  照常允許，所以持有 secret 的機器仍可讓 hub 對內網的其他機器呼叫 launcher API。實例也有同樣的檢查
  （`lib/hub/instance_url.go`）：`receiveWebhook` 拒絕（400）不是 http 或 https、含帳密、查詢字串或
  片段，或位址是 `netguard` 一律不允許的網址；沒有 `--allow-loopback-instances` 時 loopback 上的實例仍會
  保留，由 `follow` 立刻顯示無法連線，錯誤裡寫明要設的旗標。`readSummaries`、`fetchSummary` 和 proxy
  在每次請求前檢查網址（`checkInstanceURL`），預設的 client（`newInstanceClient`）除了連到環境變數的
  proxy 之外，每次連線都檢查，也不跟隨重新導向。

  推播 endpoint 是已登入的頁面交給 hub、讓 hub POST 過去的網址，所以 hub 只接受瀏覽器推播服務的
  endpoint（`checkPushService`：`pushServiceHosts`、`*.googleapis.com`、`*.push.apple.com`、
  `*.push.services.mozilla.com`、`*.notify.windows.com`，以及 `--push-service-hosts`），在頁面訂閱時
  檢查一次，每次推播前再檢查一次；它的推播 client 不跟隨重新導向（`newPushClient`）。

  瀏覽器以 hub token 登入，換取
  帶有簽發時間、以 token 和 session 的 epoch 簽章的 HttpOnly、SameSite=Lax cookie，30 天後 hub 不再接受。
  `POST /api/session/revoke-all`（`session_epoch.go`）把 epoch 往前推並存進資料庫 meta 的
  `session_epoch`，所有 cookie 不必換 token 就失效；這些 cookie 開著的請求跟著結束（`requireSession` 把它們
  綁在 epoch 的 context 上），它們的 session 續期的推播裝置也會移除（`pushStore.endSessions`）。登入和
  bearer token 送錯的 token（由 `session.go` 的 `authorize` 計，每個收 bearer token 的路由都經過它：
  `requireSession`、`GET /api/session` 和 `POST /api/dispatch`，後者的 dispatch token 也算正確）依連線位址（IPv6 以 /64）在
  `signin_limit.go` 計數：10 分鐘內 10 次就拒絕那個位址（429、`Retry-After`），直到最早的一次離開時間窗，
  最多記 4,096 個位址。代理會移除瀏覽器的 cookie 以及 `Authorization`、
  `Origin`、`Referer`、`Sec-Fetch-*` 標頭，也會移除實例的 `Set-Cookie`，雙方的憑證都不會傳到另一邊。
  hub 和 Tendyard 一樣，拒絕其他來源的網頁送出會造成改動的請求；設定 `--allowed-hosts` 時，只回應
  用這些名稱或 IP 位址連來的瀏覽器。代理在每個回應加上 `Content-Security-Policy: sandbox`，實例送來的
  內容不會以 hub 的網頁身分執行；代理也拒絕修改實例的 webhook，因為 webhook 決定 hub 把 token 送到哪裡。
  讓主機加入用的 secret，只有設了 token 的 hub 才會交給已登入的瀏覽器（`GET /api/join`）；啟動時的
  log 一律不寫。
- 模型供應商的金鑰放在設定檔（其他人讀得到時 Tendyard 會警告）和 hub 的資料庫（`hub.db`，0600）。
  hub 的 API 從不回傳金鑰（`has_key` 只說有沒有）；`POST /api/providers/sync` 會回傳金鑰，但只回應以
  hub secret 簽章的請求，並以從 secret 衍生（HKDF-SHA256）的金鑰用 AES-256-GCM 加密，所以金鑰不會以
  明文經過一般 HTTP。持有 secret 的每台主機都拿得到每一把金鑰。agent 永遠拿不到金鑰：它帶著這個行程的
  token，透過 `127.0.0.1` 上的供應商代理呼叫供應商，由代理加上金鑰。同一個使用者底下的行程可以從 agent 的
  環境變數讀到這個 token，在 Tendyard 執行期間透過代理呼叫供應商，但看不到金鑰。
- 上層 agent 工作階段會為它執行的指令設定環境變數（包含機密資訊）；agent 不會繼承這些變數，也不會拿到 Tendyard 的機密：API token、webhook 與 hub 的 secret 和
  token（`lib/procenv`）。

<a id="子行程環境"></a>

### 子程序保留登入設定，但移除父工作階段的秘密資訊

Tendyard 從另一個 agent 工作階段中啟動時，會先清除繼承的工作階段標記與機密資訊，再啟動
子 agent；CLI 的更新（`claude update`、`codex update`、`pi update --self`、`agy update`）、它的 `--version`，
以及以 headless 方式擬 commit 和 pull request 說明（`claude -p`、`codex exec`）也一樣。這可避免子 agent 沿用上層的工作階段識別或沙箱標記。
實作見 [lib/procenv/procenv.go](../lib/procenv/procenv.go)。

**Claude Code 工作階段變數**

| 變數 |
| --- |
| `CLAUDECODE` |
| `CLAUDE_CODE_ENTRYPOINT` |
| `CLAUDE_CODE_SESSION_ID` |
| `CLAUDE_CODE_CHILD_SESSION` |
| `CLAUDE_CODE_SESSION_ATTENDED` |
| `CLAUDE_CODE_EXECPATH` |
| `CLAUDE_CODE_MESSAGING_SOCKET` |
| `CLAUDE_CODE_MESSAGING_TOKEN` |
| `CLAUDE_CODE_SSE_PORT` |
| `CLAUDE_PID` |
| `CLAUDE_EFFORT` |
| `CLAUDE_AGENT_SDK_VERSION` |
| `CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS` |
| `CLAUDE_CODE_SDK_READS_SESSION_STATE` |

**Codex 工作階段變數**

| 變數 |
| --- |
| `CODEX_THREAD_ID` |
| `CODEX_SANDBOX` |
| `CODEX_SANDBOX_NETWORK_DISABLED` |
| `CODEX_CI` |
| `CODEX_INTERNAL_ORIGINATOR_OVERRIDE` |
| `CODEX_TUI_RECORD_SESSION` |
| `CODEX_TUI_SESSION_LOG_PATH` |

**其他移除的變數**

| 變數 |
| --- |
| `PI_CODING_AGENT` |
| `AI_AGENT` |
| Tendyard 的機密：`AGENTAPI_*_TOKEN` 與 `AGENTAPI_*_SECRET`（`AGENTAPI_API_TOKEN`、`AGENTAPI_WEBHOOK_SECRET`、`AGENTAPI_HUB_SECRET`、`AGENTAPI_HUB_TOKEN`、`AGENTAPI_HUB_INSTANCE_TOKEN`、`AGENTAPI_GENERATED_API_TOKEN`） |

`CLAUDE_CONFIG_DIR`、`CODEX_HOME`、`PI_CODING_AGENT_DIR` 與 `ANTHROPIC_*` 等設定會保留。
清除之後，Claude Code adapter 會再設定它的協定需要的 `CLAUDE_CODE_ENTRYPOINT=sdk-cli`
與 `CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1`。共用的 shell 另外會移除 Tendyard 自己的
`AGENTAPI_*` 變數。

<a id="聊天介面"></a>

## 內建聊天介面與其他用戶端使用相同 HTTP API

`chat/` 是 Next.js 15 與 React 19 的應用程式，用 bun 建置成靜態輸出。`make embed` 會把建置
結果複製到 `lib/httpmw/chat/`，再由 `fileserver.go` 以 `go:embed` 嵌入。建置時使用一個佔位的基礎
路徑，由伺服器改寫成 `--chat-base-path`（預設為 `/chat`）。每個回應都帶有 Content-Security-Policy
（`csp.go`）：每個頁面的政策列出它行內腳本的 SHA-256 雜湊值，在啟動時從實際提供的頁面算出，也就是已填入
基礎路徑和程式版本之後（行內腳本含有這兩者，建置時算的雜湊值只會符合一種基礎路徑和版本），並讓 `--allowed-origins`
的來源可以嵌入它；見[安全性](security.zh-TW.md#內容安全政策限制聊天介面和-hub-頁面能執行的內容)。聊天介面也能以開發伺服器獨立執行
（`bun run dev`，加上 `?url=<伺服器>`），`/chat/embed` 則是嵌入其他頁面用的版本（`hub=1`：在 hub
的框架裡，它依 hub 用視窗訊息送來的內容畫出 hub 的實例列，見 `lib/hub-frame-messages.ts` 和
[框架協定](#框架協定)）。hub 會保留最近開過的 agent 的框架（4 個，手機上 2 個；
`components/hub/hub-frames.tsx`、`lib/hub-frames.ts`），隱藏且不可操作，在 DOM 中的順序固定不變，因為瀏覽器會
重新載入被搬動的框架。hub 會對每個保留的框架送出 `shown`，讓隱藏中的聊天介面不把任務標成已讀、也不發提醒
（`components/hub/frame-shown.ts`），而使用者的操作（`back`、`open` 等）只接受目前顯示的框架送來的。
隱藏的聊天介面在 3 秒後還會暫停（`lib/chat-activity.ts`、`components/use-chat-activity.ts`），背景分頁中的則在
30 秒後暫停：關閉 `/events` 串流（`ChatStream.suspend`、`EventSourceConnection.suspend`）和終端機的 socket 或串流，
並停止定期讀取（花費、agent 的 CLI、Lineage、舊版伺服器的佇列），這樣全在 hub 來源網域上的框架就不會占滿瀏覽器對它的
六條 HTTP/1.1 連線。再次顯示時，它從自己的 `since=`/`epoch=` 接續，不顯示提示。hub 的清單、標記和提醒來自
hub 自己的 `/api/events`，不靠框架。hub 顯示中、但已暫停（分頁在背景）的聊天介面，依 hub 在 `instance` 訊息中轉送的
實例狀態提醒（`components/hub/frame-state.ts`、`alertForHubTransition`：回合結束後實例會是 `unread`，不論多短）；
其他時候由即時串流觸發提醒，所以每個變化只提醒一次。單獨開啟的已暫停聊天介面每 15 秒讀一次 `GET /status`
（`use-suspended-status.ts`），並依狀態中的 `turn` 計數補上兩次讀取之間開始又結束的回合（`missedFinish`、
`lib/alert-bus.ts`）。

`/chat/hub/` 是 hub 的頁面（`components/hub-view.tsx`，各部分與 hook 在 `components/hub/`，各列共用的 props 在
`HubListContext`；邏輯在 `lib/hub.ts`，也就是實例、它的狀態和串流的事件，旁邊還有 `lib/hub-groups.ts`、
`hub-machines.ts`、`hub-filter.ts`、`hub-format.ts`、`hub-spend.ts`、`hub-work.ts`、`hub-version.ts`
和 `hub-order.ts`；所做的變更經由 `lib/hub-api.ts`；瀏覽器保存的設定經由 `lib/hub-settings.ts`；推播經由 `lib/hub-push.ts`（hub 端）和 `lib/hub-push-browser.ts`（瀏覽器端），提醒（含鈴鐺選單）經由 `components/hub/use-hub-alerts.ts`（`alerts-menu.tsx`、`use-push.ts`、`push-settings.tsx`），
service worker、web app manifest 和圖示在 `public/hub/`，由 `scripts/hub-icons.mjs` 繪製），由
`agentapi hub serve` 以同一份建置提供。開啟的每個 agent 和 Issues 頁，各是瀏覽器歷史紀錄中的
一頁（`lib/hub-route.ts`、`useHubRoute`）。它的 Issues 頁（`components/hub/issues/`：
頁面、卡片、含狀態和 run 時間軸的詳細資料、交辦選單；`use-dispatch.ts` 讀 issue 並執行動作）建立在
`lib/hub-issues.ts` 的看板模型上（依區塊排列的卡片、建議的 agent 與主機、時間軸），派工的呼叫在
`lib/hub-dispatch.ts`，每個回應進來時都會檢查。hub 的 GitHub App 由 Issues 和設定的 GitHub 分頁共用一份
（`lib/hub-github-store.ts`、`useHubGitHub`），頁面重新顯示時會再讀一次。設定的 Providers 分頁
（`components/hub/providers-settings.tsx`，資料在 `use-providers.ts`，編輯器與它的連線檢查在
`provider-editor.tsx`，邏輯在 `lib/hub-providers.ts`）用來編輯模型供應商，供應商清單和總覽的 Providers
卡片共用一份（`lib/hub-providers-store.ts`、`useHubProviders`），`components/hub/provider-prices.tsx` 顯示並選擇模型價格。主機和 job 隨串流的 `dispatch`
事件送來，Issues 按鈕上的數字和清單上處理 issue 的 agent 的標籤（`HubListContext.jobs`）也用它；操作的
回應會先顯示在看板上，直到串流裡的 job 一樣新為止。

hub 的 API 不是用 huma 寫的，它的傳輸型別是產生出來的：
`make gen` 從 Go 型別（`hub.Schema`）寫出 `lib/hub/hub-schema.json`，`bun run gen:api` 再從它寫出
`lib/hub-schema.ts`，連同頁面要檢查的上限 `hubLimits`；`/api/events` 的每個事件都由 `parseHubEvent`
讀取。

- `components/chat-provider.tsx` 組合用戶端狀態與 API 操作。動作與 API 呼叫來自
  `useChatActions()`，這個物件永遠不變，所以只做動作的元件不會重新 render；狀態則用
  `useChatSelector`（`lib/store.ts`）分片讀取，元件只在它讀的那一片改變時才重新 render。
  對話（訊息、結構化訊息、請求、任務，以及它們位於伺服器對話的哪一點）是單一個 `useReducer`：
  每一種變更都由 `lib/conversation-state.ts` 的 `conversationReducer` 套用，不需 React 就能測試。
  `use-event-stream.ts`、`use-queue.ts`、`use-drafts.ts` 與 `use-session-cache.ts` 分別 dispatch
  事件、快取的對話和重設，追蹤訊息佇列、送出訊息並保留草稿直到伺服器收到，以及快取對話；
  `use-earlier-tasks.ts` 一次讀一頁較早的任務，`use-session-reset.ts` 在伺服器沒有以新 epoch
  重設時清空對話，`use-agent-answers.ts` 回覆請求或再檢查一次登入。
- 事件串流使用 `/events?sync=1`，並記錄最後序號以便增量重播（`lib/chat-stream.ts`）。很長的
  重播每 1.5 秒先顯示一次進度，但排在訊息之後的請求和任務會沿用 chat 原有的，等重播自己的送到
  才取代；屬於別的對話的會立刻拿掉：重播送來的同 ID 訊息已是另一則的任務，以及在重播最早一則
  訊息之前就提出的請求。從最新任務開始送的重播，不論分成幾批套用，都會排回對話原本的順序
  （`PendingEvents`：ID 比前一則小的訊息代表較早的任務開始了，每則結構化訊息跟著它所屬的任務，
  即 `richOrder`）。
  `EventSourceConnection`（`lib/event-source.ts`，以及 hook `use-event-source.ts`）讓它、hub 頁面
  的串流和 shell 終端機的備用串流保持連線：結束的串流會立刻重新開啟、不顯示提示，除非一直失敗；失敗的串流
  （401、proxy 的 502）在退避後重試；有心跳的串流沒了動靜，由 watchdog 重新連線；瀏覽器恢復連網
  或回到分頁時也會重新連線。暫停的連線不保留串流，也不等待任何事，直到恢復為止。每個事件都會檢查它的類型需要的欄位，
  並各自套用：格式錯誤的事件會略過並記下警告，但仍算進重播的結尾。事件內容的型別來自產生的 schema（`lib/events.ts`），null 的清單在
  事件抵達時就換成空清單。chat 不認得的任務或 sub agent 狀態（來自較新的伺服器；hub 會用自己的
  建置開啟各版本的實例），也在這裡換成認得的值。IndexedDB 為每個伺服器保存對話供下次開啟時載入：
  只存最近 20 個任務，和完整重播一樣（`CACHED_TASKS`），不存使用者讀過的更早分頁；這些任務超過 10,000 筆紀錄時存得更少。
  每則訊息一筆紀錄，位置從快取開始的地方算起，只寫入改變的部分並刪除保留範圍以外的紀錄，同時記下所存內容的序號。
  超過 14 天沒用或超過 10,000 筆紀錄的伺服器快取會刪除，超過 100 個伺服器或總計 50,000 筆紀錄時，刪除最久沒用的；
  載入時檢查，儲存時最多每分鐘檢查一次；hub 的每個實例各算一個伺服器（`lib/session-cache.ts`）。舊格式的快取會直接捨棄
  （資料庫版本 3）。
- chat 保留從它載入的第一個任務到最新任務的內容。完整重播帶來最近 20 個任務；`earlierTasks`
  （`lib/history.ts`）從第一個任務的 `number` 算出伺服器在它之前還有幾個任務，`loadEarlier` 讀取
  前一頁（`getHistoryPage`：用同一個 `before` 讀 `GET /tasks`、`/messages` 和
  `/rich-messages`），再由 `prependPage` 放到前面；若 chat 的第一個任務在這期間變了，就不放。
  使用者捲到接近頂端或按 Show earlier tasks 時，`message-list.tsx` 會讀一頁，`use-keep-position.ts`
  則在這頁 render 期間讓原本顯示的第一個任務留在原位。搜尋只涵蓋已載入的任務，搜尋列可以載入
  其餘的。下載工作階段時讀取 `GET /timeline/export`。
- `lib/timeline-builder.ts` 的 `TimelineBuilder` 將訊息分組為任務（任務的狀態、步驟與搜尋在
  `lib/task-timeline.ts`），從第一個變更處重建並保留未變的物件，讓經過 memo 的任務與工具呼叫不必重新 render。每一段就是伺服器的一個任務（`task_update`，
  和請求一樣保存與快取）：steer 進去的訊息（`steered`）留在其中，依時間排在它的步驟之間；伺服器
  不送任務時，每則使用者訊息各成一段。每一段的狀態取自伺服器的任務；結構化的活動依 `task_id`
  歸到所指的任務，只有沒有標記的活動才依時間放置。任務的花費是它執行期間的模型呼叫。佇列依
  `queue_update` 事件更新；每次連線時讀取 `GET /queue`，只有一直沒收到事件時才每 60 秒讀取一次。
  render 出錯時會顯示 `chat-error-boundary.tsx`，可以清除快取的對話後重新載入。
- `lib/chat-api.ts` 是型別化的 HTTP 用戶端，`lib/api-schema.ts` 保存由 OpenAPI schema 產生的型別。
  每個請求都以產生的 `paths` 裡的路由和方法指定（`route("POST", "/queue/{id}/steer", {id})`），
  伺服器拿掉的路由就無法通過型別檢查；API 的型別都是 schema 型別的別名。它和 hub 的用戶端
  （`hub-api.ts`、`hub-dispatch.ts`、`hub-push.ts`，以及 hub 兩種更新共用的 `hub-updatable.ts`：
  `hub-update.ts` 的 Tendyard 更新和 `agent-cli.ts` 的 agent CLI 更新各是一個 `Updatable`，
  由 `components/hub/updatable.tsx` 的選單項目、對話框和 Versions 卡片的各部分使用）共用 `lib/http.ts`：
  `Fetcher`、帶著回應狀態碼的 `ApiError`、拒絕的回應內容說了什麼（`refusal`：hub 的錯誤，或 huma
  的 detail 與欄位錯誤），以及送出 JSON 的請求。`lib/` 不從 `components/` 匯入。
- `components/chat.tsx` 負責頁面版面：訊息清單（任務、工具呼叫列、思考）、輸入框上方的停靠區
  （狀態列、登入卡片、請求卡片、用量限制卡片、重試卡片、prompt cache 過期提醒）、
  輸入框（`message-input.tsx`，含斜線指令、工作階段設定和用量指示；模型選單把 agent 自己的模型和
  每個供應商的模型分組列出，帳號不只一個時也列出帳號，`lib/session-settings.ts`）、Explorer
  （`explorer.tsx`：尚未 commit 的變更與 commit、pull request 擬稿，`git-changes.tsx` 和
  `lib/git-changes.ts`；先前的工作階段和它們的花費，`session-history.tsx`；webhook 設定，
  `webhook-settings.tsx`）、sub agent 的
  Lineage 面板（`lineage.tsx`）、檔案檢視器（含 PDF 預覽 `pdf-preview.tsx`，開啟 PDF 時才載入
  pdf.js，`lib/pdf.ts`；以及變更筆記 `review-notes.tsx`、`line-notes.tsx`，依伺服器存在
  localStorage，直到送出或對話的 epoch 改變，`lib/review-notes.ts`；以及檔案分頁 `file-tabs.tsx`，
  分頁清單由 `lib/file-tabs.ts` 依伺服器存在 localStorage，各分頁讀到的內容在分頁開著時留在
  記憶體）以及 shell
  終端機（`shell-view.tsx`，來自 `/terminal/ws`，否則 `/terminal`，`lib/terminal-connection.ts`）。Mermaid 程式碼區塊和 `.mmd` 檔案由
  `mermaid-preview.tsx` 畫出圖表，開啟圖表時才載入 Mermaid。標明語言的程式碼區塊先以純文字
  顯示，等這類區塊接近畫面或瀏覽器閒置時，`lib/markdown/lazy-highlight.ts` 才載入 highlight.js
  （`lib/markdown/code-block-highlight.ts`），之後所有區塊改以顏色重繪：同樣的文字包進 span，仍在
  同一個 `code` 元素裡，保留它複製 Markdown 用的 `data-md` 標記。沒有標明語言的區塊維持純文字，
  和以前一樣（不自動偵測）。檔案檢視器用同一個 lowlight 實例（`lib/highlight-langs.ts`）上色，
  隨它的對話框一起載入。
- `lib/` 將邏輯封裝為獨立模組，並附有 Bun 測試：任務分組、工具格式化、檔案參照、diff、斜線
  指令、設定、用量、花費（`cost.ts`：任務在工作階段呼叫中的份額、各期間的加總）、chat 和 hub
  顯示的數量、金額與時間（`format.ts`）、終端機按鍵、驗證。`use-session-cost.ts` 會在回合結束時和回合執行中讀取 `GET /cost`；第一次讀取之後會帶上
  `from` 和 `digest`，只取得之後新增的呼叫。用到 chat 狀態或只屬於某個元件的 hook，放在
  `components/` 裡、靠近使用它的地方；和 chat 無關的 hook（`use-loaded.ts`、`use-copy.ts`、
  `use-persisted.ts`）放在 `lib/`。測試共用的 fixture 和假物件放在 `src/test/`；需要執行 effect 的測試檔
  （react-dom/client、hook）會呼叫 `withDOM`（`src/test/dom.ts`）取得 happy-dom 的 document，其他測試檔
  在伺服器端算繪。

<a id="框架協定"></a>

### hub 頁面和它的框架以有版本的協定溝通

hub 的頁面和每個框架裡的聊天介面以視窗訊息溝通（`lib/hub-frame-messages.ts`）。兩者都由 hub 提供，
來源網域相同；雙方都會檢查訊息的來源網域、是否來自對方的視窗，以及 `source: "agentapi.hub"`，並逐欄
讀取（聊天介面用 `parseToFrame`，hub 用 `parseFromFrame`）。不認得的訊息和欄位都會略過，所以不同建置的
聊天介面和 hub 頁面也能搭配：沒收到 `favorites` 時，輸入框就不顯示 ☆。

| 訊息 | 傳送方 | 欄位 | 起始版本 |
| --- | --- | --- | --- |
| `ready` | 聊天介面 | `v`、`app`（協定 1） | 0 |
| `instance` | hub | `instance`（實例列要顯示的：ID、名稱、狀態、標籤、分頁，以及可省略的 agent、主機、版本、更新、同一台主機的 agent）；`v`、`app`（協定 1） | 0 |
| `favorites` | hub | `favorites`，全部的我的最愛，給輸入框的 ☆ 用（`components/message-input/favorites-menu.tsx`） | 0（聊天介面 3.5） |
| `shown` | hub | `shown`：hub 是否正顯示這個框架 | 0（聊天介面 4.5） |
| `back`、`home`、`cancel-update`、`manage-favorites` | 聊天介面 | 無 | 0 |
| `open` | 聊天介面 | `id`：同一台主機的另一個 agent | 0 |

聊天介面每次載入（包括重新載入）都會送出 `ready`；hub 以 `instance`、`favorites` 和 `shown` 回應，之後
內容有變動時再送一次。交握訊息帶有協定版本 `FRAME_PROTOCOL`：整數 `v`，以及 `app`，也就是傳送方頁面
所屬的 Tendyard 建置。提供頁面的程式會把自己的版本填進頁面的 `tendyard-version` meta 標籤
（`lib/httpmw/fileserver.go`，由 `lib/app-version.ts` 讀取）；只有瀏覽器每次載入都會檢查的頁面帶有它，
瀏覽器永久快取的建置資源則沒有。沒有 `v` 的訊息來自協定 1 之前的一端，視為協定 0，建置不明。協定 1 在
協定 0 的訊息上加了 `v` 和 `app`。舊的一端會讀錯的變更要升到下一個版本，由同時認得兩者的一端先看對方的
`v`；舊的一端少了也無妨的欄位則不必。

頁面開著時 hub 以另一個版本重新啟動，保留的框架不會知道，頁面則會從串流的 `hub_version` 得知。每個框架
的建置是它最近一次 `ready` 的 `app`（協定 0 的聊天介面則是它送出 ready 時 hub 的版本），建置和 hub 不同的
框架會在顯示時重新載入（`lib/hub-frames.ts`、`reloadOnShow`）：收在後面時不載入，免得保留的框架為了可能
沒人再開的聊天介面同時載入；顯示中時也不載入，因為可能有人正在輸入，它會在下次顯示時載入。新的聊天介面
就緒前，由 hub 的實例列頂替。頁面本身則以一個 toast 提供重新載入，直到使用或關閉為止
（`components/hub/use-hub-updated.ts`）；頁面的建置是它載入時提供的版本，否則是串流第一次給的版本。
在那之前，頁面靠寬鬆的解析繼續運作。

<a id="測試"></a>

## 套件、介面與端對端測試分別驗證不同邊界

- Go 測試和程式碼放在一起，以 `CGO_ENABLED=0` 執行；和時間有關的程式碼使用 `coder/quartz`
  的時鐘。
- Adapter 有模擬 agent 行程的測試骨架、以真實 CLI 的去識別化擷取資料建立的重播測試
  （`testdata/`），以及把它們的結構化訊息和工作階段紀錄解析器的結果相比對的一致性測試。
  `nativetest` 為對話與 HTTP 測試提供假 adapter。
- 錄製的通訊協定測試能抓到改了通訊協定的 CLI 新版。`make record-fixtures`
  （`internal/protorecord/record`）讓每個 adapter 對已登入的真實 CLI 跑幾個便宜的情境：一般回合、
  詢問模式下的核准、中斷、切換模型和接續工作階段。包在 adapter 的 `StartProcess` 外的 tee 記下每一行
  stdin 和 stdout 的方向與時間，以及對 adapter 的呼叫。寫入 `lib/native/<agent>/testdata/recorded/`
  之前，去識別化工具會替換暫存專案、家目錄、使用者、主機、email、憑證、帳號欄位和 UUID，並把 CLI 回報的
  機器與帳號資訊（外掛、技能、指令、子 agent、MCP 伺服器、方案、Claude Code 的用量報告）換成固定的中性內容；fixture 的
  標頭記錄 CLI 版本。`protoreplay` 不需要 CLI 就能重播 CLI 那一端：adapter 寫出的內容必須和錄製的相符
  （ID 會對應、時間不比對、順序不拘），adapter 記錄的警告（通訊協定漂移）也會讓測試失敗。各 adapter 的
  `recorded_test.go` 再檢查它回報給 Sink 的內容。CLI 更新後重新錄製並執行測試：請求改變、出現新的紀錄
  類型或回合結束不見，都會讓測試失敗。`TestFixturesAreScrubbed` 在 fixture 含有疑似機密或家目錄時失敗。
- `e2e/` 以腳本化的 Claude Code `e2e/fakeclaude` 測試伺服器執行檔，包括原地重新啟動。
- CI 執行 `golangci-lint`（包含對列舉的 exhaustive 檢查）、`paralleltestctx` 和 `make gen`
  （OpenAPI schema、hub 的 schema 和由它們產生的聊天介面型別都必須和程式碼一致）；聊天介面有 eslint、`bun test` 和
  `tsc`。CI 也以 race detector 執行 `lib/` 和 `cmd/` 的測試，全都在 repo 自架的 Linux 測試 runner 上；
  沒有任何 job 測 macOS 或 Windows。Release workflow 先問 `release-version.sh` 這個 commit 會不會
  發行任何版本，會的話才對它執行這些測試（以可重複使用的 workflow 呼叫 `go-test.yml`），通過後才發行；
  推送到 `main`、手動執行和手動發布的發行版都一樣。它在自己專用的 runner 上執行（見 MAINTAINERS.md）。
  pull request 自己執行所有 job，但來自 fork 的不執行，因為它們的程式碼會在 runner 的機器上執行。
  Release workflow 也會檢查每個執行檔都是為對應平台建置的；如果之後的推送已發行包含這個 commit 的
  版本，或這個 commit 已不在 `main` 上，這次推送就不會發行。

<a id="設計原則"></a>

## 共用介面約定讓 agent 與用戶端彼此獨立

- Tendyard 透過 Claude Code、Codex、Pi 和 Antigravity CLI 的結構化協定驅動它們，而不是它們的終端機介面。
- 用戶端依能力（capabilities）決定要提供什麼，從不依 agent 類型。
- Adapter 回報完整的快照；由對話和 emitter 把它們轉成更新。
- 嘗試編號和不重複的 ID 確保被替換掉的 agent 無法改變對話。
- 送到瀏覽器的內容都可以重播：訊息、結構化訊息和請求的每次變更都有序號，其餘內容整份重播，
  落後的用戶端會重新載入狀態。
