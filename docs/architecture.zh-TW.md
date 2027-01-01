# 架構

[English](architecture.md) | 繁體中文

Tendyard 用單一 Go 執行檔 `agentapi` 分別執行 agent、協調主機與啟動 issue job。
實作上把程序控制、狀態與用戶端分開處理。

- **執行：**Native adapter 驅動 Claude Code、Codex、Pi 與 Antigravity CLI，每個 `agentapi server` 執行一個 agent。
- **狀態：**對話 emitter 保存用戶端讀取的狀態，搭配佇列與持久保存。
- **存取：**HTTP API、事件串流與內建聊天介面透過共用控制提供狀態。
- **協調：**hub 監看實例並派發 issue，主機上的 launcher 負責執行 job。

本指南說明各部分怎麼接在一起。每個套件自己的註解（`go doc ./lib/<pkg>`，寫在它的 `doc.go`）列出它的
型別、檔案和鎖的規則；本指南只連到套件，不重複這些內容。功能與用法見 [README](../README.zh-TW.md)。

## 目錄

- [Adapter 透過同一個對話 emitter 回報變動](#總覽)
- [套件分開處理傳輸、狀態與 HTTP](#儲存庫結構)
- [啟動時連接 agent 與 server，關閉時釋放資源](#啟動與關閉)
- [HTTP handler 呼叫對話並讀取 emitter](#http-伺服器)
- [Native adapter 把各 agent 協定轉成共用事件](#native-transport)
  - [本機代理讓供應商金鑰不必進入 agent 環境](#模型供應商)
  - [帳號是 agent 指向的目錄](#帳號)
- [Emitter 保存對話狀態並通知訂閱者](#事件與對話狀態)
  - [新增狀態必須遵循 observer 與持久保存的介面約定](#新增一項對話狀態)
- [佇列依 agent 是否就緒依序送出訊息](#訊息佇列)
- [持久保存的狀態在重新啟動後還原對話與 hub 紀錄](#持久保存)
- [重新啟動前先驗證替換程式，再交接工作](#重新啟動與更新)
- [Server 在 agent 之外管理一個共用 shell](#shell-終端機)
- [檔案端點在範圍與大小限制內讀取工作目錄](#檔案)
- [存取控制保護 agent 已具備的操作能力](#安全模型)
  - [子程序保留登入設定，但移除父工作階段的秘密資訊](#子行程環境)
- [內建聊天介面與其他用戶端使用相同 HTTP API](#聊天介面)
  - [hub 頁面和它的框架以有版本的協定溝通](#框架協定)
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
呼叫對話，從 emitter 讀取狀態。寫進狀態資料庫只有一條路：native → observer → emitter → `Persister`。

<a id="儲存庫結構"></a>

## 套件分開處理傳輸、狀態與 HTTP

| 範圍 | 套件 |
| --- | --- |
| CLI | [`cmd/`](../cmd/)：`server`、`list`、`hub`、`host`、`account`、`restart`、`update`、`stats` |
| 伺服器與 HTTP | [`lib/httpapi`](../lib/httpapi/)（路由、佇列、模組）、[`lib/httpmw`](../lib/httpmw/)（server 和 hub 共用的部分：Host 與來源檢查、壓縮、內嵌的聊天介面和它的 CSP） |
| 對話狀態 | [`lib/convstate`](../lib/convstate/)（emitter）、[`lib/conversation`](../lib/conversation/)、[`lib/transcript`](../lib/transcript/)、[`lib/agentstate`](../lib/agentstate/)（native agent 回報的值；末端套件） |
| Agent | [`lib/native`](../lib/native/) 和每個 adapter 各一個套件（`claude`、`codex`、`pi`、`agy`、`demo`），以及 [`agentio`](../lib/native/agentio/)、[`jsonrpc`](../lib/native/jsonrpc/)、[`procutil`](../lib/native/procutil/)、[`nativetest`](../lib/native/nativetest/) |
| 工作階段與花費 | [`lib/agentlog`](../lib/agentlog/)（每個 agent 一種紀錄格式）、[`lib/sessions`](../lib/sessions/)、[`lib/pricing`](../lib/pricing/)、[`lib/drift`](../lib/drift/)（協定漂移） |
| 供應商與帳號 | [`lib/provider`](../lib/provider/)、[`lib/hublogin`](../lib/hublogin/)（hub 的登入 token）、[`lib/hubsync`](../lib/hubsync/)（兩者如何從 hub 取得）、[`lib/hubjoin`](../lib/hubjoin/)（主機的金鑰）、[`lib/providerproxy`](../lib/providerproxy/)、[`lib/providerlog`](../lib/providerlog/)、[`lib/accounts`](../lib/accounts/)、[`lib/agenthome`](../lib/agenthome/)、[`lib/procenv`](../lib/procenv/) |
| 持久保存 | [`lib/statedb`](../lib/statedb/)（對話）、[`lib/hubdb`](../lib/hubdb/)（hub）、[`lib/writeretry`](../lib/writeretry/)、[`lib/atomicfile`](../lib/atomicfile/)、[`lib/filelock`](../lib/filelock/) |
| 工作目錄 | [`lib/workspacefs`](../lib/workspacefs/)、[`lib/gitdraft`](../lib/gitdraft/)、[`lib/gitrepos`](../lib/gitrepos/)、[`lib/htmlpreview`](../lib/htmlpreview/)、[`lib/shellterm`](../lib/shellterm/) |
| Webhook 與介面約定 | [`lib/webhook`](../lib/webhook/)、[`lib/instanceapi`](../lib/instanceapi/)（實例 ↔ hub）、[`lib/hostapi`](../lib/hostapi/)（launcher ↔ hub）、[`lib/handoff`](../lib/handoff/)、[`lib/insights`](../lib/insights/)（使用情形的事件清單和計數；leaf 套件） |
| Hub | [`lib/hub`](../lib/hub/) 與 [`activity`](../lib/hub/activity/)、[`usage`](../lib/hub/usage/)、[`limits`](../lib/hub/limits/)、[`fleetdrift`](../lib/hub/fleetdrift/)、[`insights`](../lib/hub/insights/)、[`tasks`](../lib/hub/tasks/)、[`repos`](../lib/hub/repos/)、[`providers`](../lib/hub/providers/)、[`logins`](../lib/hub/logins/)、[`orgreport`](../lib/hub/orgreport/)、[`machinekeys`](../lib/hub/machinekeys/)，[`lib/dispatch`](../lib/dispatch/)、[`lib/github`](../lib/github/)、[`lib/webpush`](../lib/webpush/)、[`lib/jsonapi`](../lib/jsonapi/)、[`lib/sse`](../lib/sse/)、[`lib/netguard`](../lib/netguard/)、[`lib/netaddr`](../lib/netaddr/) |
| 統計 | [`lib/orgstats`](../lib/orgstats/)（hub 向組織回報的內容）和 [`collector`](../lib/orgstats/collector/)（`agentapi stats serve`）、[`lib/signinlimit`](../lib/signinlimit/)（和 hub 共用的登入次數限制） |
| Launcher | [`lib/host`](../lib/host/) |
| 主機 | [`lib/userconfig`](../lib/userconfig/)、[`lib/registry`](../lib/registry/)、[`lib/selfupdate`](../lib/selfupdate/)、[`lib/logctx`](../lib/logctx/)、[`lib/util`](../lib/util/) |
| 內部 | [`internal/version`](../internal/version/)、[`internal/protorecord`](../internal/protorecord/)（錄製的協定 fixture）、[`internal/docscheck`](../internal/docscheck/)、[`internal/changelog`](../internal/changelog/) |
| 用戶端與測試 | [`chat/`](../chat/)（Next.js）、[`e2e/`](../e2e/) |

內部的 import 只有一個方向，從指令指向末端套件：

- `cmd/server` → `lib/httpapi` → `lib/convstate`、`lib/webhook`、`lib/native`、`lib/statedb`、
  `lib/httpmw`、`lib/workspacefs`、`lib/gitdraft`、`lib/gitrepos`。只有伺服器會用到 `lib/native`。
- `lib/convstate`、`lib/webhook` → `lib/instanceapi` → `lib/agentstate` → `lib/util`。native
  adapter 和 `lib/statedb` 也依賴 `lib/agentstate`，彼此不互相依賴。
- `lib/statedb`、`lib/hubdb` 和 `lib/webhook` → `lib/writeretry`，它不 import 這個 repo 的任何套件。
- `lib/httpapi`、`lib/hub` 和 `lib/hub/insights` → `lib/insights` → `lib/util`：頁面、實例和 hub 共用同一份使用情形的事件清單。
- `cmd/hub`、`lib/hub` → `lib/instanceapi`、`lib/httpmw`：hub 不會連伺服器一起建置。
- `lib/hub` → `lib/dispatch` → `lib/hostapi`、`lib/github`、`lib/jsonapi`：hub 不會連 launcher
  一起建置。
- `cmd/stats` → `lib/orgstats/collector` → `lib/orgstats` → `lib/insights`，以及 `lib/hub/orgreport` →
  `lib/orgstats`：收集服務和 hub 只共用回報的格式。
- `cmd/mcp` → `lib/hubmcp` → `lib/instanceapi`：hub 的用戶端，不 import hub 也不 import 伺服器。
- `cmd/host` → `lib/host` → `lib/hostapi`、`lib/instanceapi`、`lib/jsonapi`，以及為了主機用量的
  `lib/sessions` 和 `lib/accounts`：launcher 不會連伺服器或 hub 一起建置。

<a id="啟動與關閉"></a>

## 啟動時連接 agent 與 server，關閉時釋放資源

`agentapi server [flags] -- <agent command>`（`cmd/server`）：

1. 旗標依序來自命令列、`AGENTAPI_*` 環境變數或 `~/.agentapi/config.yaml`（`--config`）。開頭的
   `~` 代表家目錄。`--state-db`、`--pid-file` 和 `--public-url` 裡的 `{port}` 與 `{hostname}` 在
   啟動時填入。`--public-url` 裡的 `{ip}` 則保留：webhook 派送器替每個事件、摘要和登錄項目填入通往
   webhook 網址的路由來源位址，在背景查詢。agent 類型取 `--type`，沒有就取 agent 指令的名稱；其他
   agent 一律拒絕。沒有 `--state-db` 的伺服器會在設定檔旁取得一個，依連接埠、agent 和工作目錄命名
   （連接埠 0 時沒有；`off` 可關閉）。
2. 指令依 agent 類型建立 `native.Factory`。每個 adapter 會先檢查 agent 的參數，拒絕和它的協定衝突的
   參數。
3. 有狀態資料庫時，`statedb.Open` 開啟檔案、取得獨占鎖並遷移 schema。
4. `httpapi.NewServer` 建立 emitter、還原保存的狀態（拒絕為其他 agent 類型或工作目錄寫的檔案）、建立
   對話、註冊路由，並啟動對話、佇列迴圈和 webhook 派送器。`Start` 開始監聽、寫入登錄項目並提供服務。
5. 收到 SIGINT、SIGTERM 或 SIGHUP 時，webhook 送出 `instance.stopped`（最多等 2 秒），並移除登錄
   項目。進行中的重新啟動會取消，HTTP 伺服器關閉，佇列迴圈停止，agent 和 shell 關閉，狀態資料庫寫入
   後關閉。SIGUSR1 只把狀態資料庫寫入磁碟，不停止伺服器。agent 結束不會讓伺服器停止：對話會再啟動它。
6. SIGUSR2 或透過 API 更新時，伺服器原地重新啟動。伺服器先用 `--version` 執行新程式，再以它的參數
   加上隱藏的 `--validate` 執行，各 10 秒。`--validate` 像啟動時一樣解析設定，在不啟動任何東西、不寫
   任何檔案的情況下盡量檢查。檢查失敗時，伺服器記錄原因後繼續執行。否則它像步驟 5 一樣停止，保留 PID
   檔，再 `exec` 同一個程式。

   單獨的 `--api-token` 產生的 token 會放在 `AGENTAPI_GENERATED_API_TOKEN` 傳下去，用戶端不必重新
   登入。沒有狀態資料庫時，初始提示是否已送出和 agent 的工作階段，分別放在
   `AGENTAPI_INITIAL_PROMPT_SENT` 和 `AGENTAPI_RESUME_SESSION` 傳下去：新程式像
   `POST /sessions/{id}/resume` 一樣讀取工作階段的紀錄並接續。佇列、請求、選擇的設定和暫停狀態不會帶過去。
   每個登錄項目都註明伺服器會原地重新啟動（`restarts_in_place`），供 `agentapi restart` 使用。

<a id="http-伺服器"></a>

## HTTP handler 呼叫對話並讀取 emitter

[`lib/httpapi`](../lib/httpapi/) 用 chi 處理路由，用 huma 處理有型別的 API 操作。huma 也產生 OpenAPI
schema，由 `make gen` 寫入 `openapi.json`。請求依序經過以下 middleware：

1. Host 授權：`Host` 標頭必須是允許的主機（不看連接埠）。
2. 請求記錄。成功的讀取記在 Debug 層級，輪詢 `GET /status` 的用戶端不會塞滿紀錄；變更和被拒絕的請求
   記在 Info，伺服器錯誤記在 Warn。
3. 壓縮文字、JSON、事件串流和聊天介面的檔案。hub 也用同一個 middleware。
4. 對允許的來源套用 CORS（含憑證），讓聊天介面的 cookie 在其他來源也能用。
5. 跨來源保護：來自不受信任來源、會造成改動的瀏覽器請求一律拒絕。WebSocket 升級請求雖然是 GET，
   也算在內。
6. 有 `--api-token` 時驗證 token：Bearer token 或聊天介面的 session cookie。它在 CORS 之後執行，所以
   預檢請求能通過，401 回應也帶有聊天介面讀取它所需的 CORS 標頭。

`Server` 保存對話核心：native 對話和它的 supervisor、emitter、佇列、狀態資料庫。`Server.mu` 只保護對話。
其他功能（檔案、git、終端機、上傳、驗證、webhook、工作階段、摘要、供應商、花費、帳號、兩種更新）
都是模組，有自己的欄位和鎖，只看得到伺服器的一小部分。兩種更新只透過兩個介面碰觸對話，所以各自需要
agent 閒置的那一步會在 `Server.mu` 底下執行。

鎖的順序只寫在一個地方，也就是 `lib/httpapi/server.go` 的 `Server.mu`：對話的設定鎖、`Server.mu`、
對話的鎖（也保護 supervisor）、一個功能模組的鎖、emitter 的鎖，然後是 webhook 派送器和狀態資料庫的鎖。

`lib/httpapi` 串起三個不懂 HTTP 的套件。emitter 持有自己的鎖時，只呼叫不會阻塞的東西：`Persister`
（狀態資料庫把寫入排進佇列）、webhook 的狀態處理（只排進佇列），以及摘要裡的實例。webhook 只透過訂閱
讀取 emitter，就像 `/events` 用戶端。檔案檢視器透過 [`lib/workspacefs`](../lib/workspacefs/) 讀取，
它的拒絕會轉成 400、403 或 404。huma 依 Go 型別的名稱命名 schema，不管型別宣告在哪個套件，所以 handler
直接使用那些套件的型別，不需要別名。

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

`stable` 會變成 API 的 `stable` 狀態（agent 閒置，或只在等待回答）；`initializing` 和 `changing`
會變成 `running`。

```mermaid
flowchart LR
  http["HTTP handler"] -- "StartTurn, Steer, Interrupt,<br/>Respond, ApplySettings, Compact" --> conv["native.Conversation"]
  conv -- "呼叫" --> adapter["Adapter<br/>claude, codex, pi, agy, demo"]
  adapter -- "stdin" --> proc["Agent 行程"]
  proc -- "stdout" --> adapter
  adapter -- "Sink 事件" --> conv
  conv -- "Emitter：訊息、狀態" --> emitter["EventEmitter"]
  conv -- "Observer：狀態、結構化訊息、<br/>請求、工作階段" --> observer["nativeObserver"]
  observer --> emitter
  emitter -- "Persister" --> db[("狀態資料庫")]
```

[`lib/native`](../lib/native/) 的 `Conversation` 在 `Adapter` 之上執行對話，每種 agent 協定一個
adapter：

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

// Resume says which session an adapter opens: Ref, or a copy of it with
// Fork, or a new one when Ref is empty.
type Factory func(resume Resume) (Adapter, error)
```

- **Sink。**adapter 透過 `Sink` 回報 agent 做的事：回合、結構化訊息、時間軸事件、請求、工作階段的名稱
  和參照、登入失效、錯誤。Sink 呼叫來自 adapter 的讀取迴圈，不會重疊。結構化訊息每次變長都整份送出
  （快照，不是差異）。同一個 factory 建立的各個 adapter 之間，訊息和請求的 ID 不會重複，因為一個對話的
  壽命比它的 adapter 長。
- **能力。**選用的介面提供設定、壓縮和用量。`Capabilities` 說明 agent 支援 steer、中斷、接續、圖片、
  設定和壓縮中的哪些。API 和聊天介面依這些提供操作，而不是依 agent 類型。
- **生命週期。**agent 的生命週期是只有一個擁有者的狀態機，規格見
  [native-lifecycle.md](specs/native-lifecycle.md)。每個啟動、替換或失去 agent 的事件，都在對話的鎖
  底下經過同一個轉換函式。它推進階段（`starting`、`running`、`waitingLogin`、`restartDelay`、
  `replacing`、`failed`、`closed`），並回傳效果（啟動、計時器、查詢帳號），這些效果在鎖外執行，再把
  結果送回來。每個 adapter 都屬於一次嘗試；來自較舊 adapter、計時器或啟動的事件會被丟棄，被取代的啟動
  也不會建立 adapter。
- **登入與結束。**找不到登入的 adapter 會回傳 `LoginRequiredError`：對話回報 `login_required`，每 5 秒
  或收到 `POST /login/retry` 時再試一次。agent 自己結束，或對話自行發起的啟動失敗時，會在 2、10、30 秒
  後在原本的工作階段上再啟動。最後一次也失敗後，生命週期是 `failed`，直到重新啟動或切換。agent 執行滿
  5 分鐘後，次數重新計算。
- **回合。**訊息只會在 agent 閒置且沒在壓縮時開始回合；否則伺服器把它排進佇列。agent 沒確認寫入的訊息
  （`ErrUnconfirmed`：逾時、取消、agent 結束）仍可能送到，所以它的回合保持進行中，直到 agent 的事件結束它。
- **請求。**核准、提問和計畫會變成有狀態的請求（`pending`、`resolved`、`withdrawn`、`expired`）。回答最多
  送到 adapter 一次；回合結束時仍開著的請求會過期。機密的回答除了送給 agent 的輸入之外，到處都會遮蔽。
- **暫停。**帳號用量上限中止的回合，以 `limited` 停止原因結束；因可能自行恢復的上游錯誤（5xx、429、
  連線失敗）失敗的回合，以 `transient` 結束。對話只保留一個暫停狀態：用量上限停止或重試等待，它會擋住
  佇列。到重置時間的繼續（`--auto-continue`），或在 `--retry-delays` 的下一個間隔後的重試，會在佇列的
  tick 上比排隊的訊息先送出。開始新回合就結束暫停。
- **Observer。**訊息和狀態以外的變更送到 `Observer`，由伺服器實作來更新 emitter。對話的狀態
  （`agentstate.ConversationState`）有任何部分變更時整份回報。呼叫 observer 時持有對話的鎖，所以它
  不能回頭呼叫對話。
- **格式漂移。**每種紀錄格式只在一個地方解碼（[`lib/agentlog`](../lib/agentlog/)），adapter、歷史和
  花費共用。adapter 寬鬆地解碼協定：型別變了的欄位會略過，而不是丟掉整筆紀錄，因為弄丟回合結束會讓回合
  永遠停在進行中。不認得的紀錄、變了的欄位、異常行為，以及工作階段紀錄檔中不認得的紀錄，都會交給
  伺服器唯一的收集器（[`lib/drift`](../lib/drift/)），附上 agent、CLI 版本和簡短的 key。它保留 64 個
  key 和各自的次數與時間，提供摘要的 `drift` 和 `GET /drift`，hub 再彙整整個機群；每個 key 第一次出現時
  以 Warn 記錄，之後每小時最多一次。
- **行程。**[`procutil`](../lib/native/procutil/) 在獨立的行程群組中啟動 agent，使用
  [`lib/procenv`](../lib/procenv/) 的環境。每個 agent 有一個迴圈 goroutine 讀取輸出並呼叫 Sink。停止
  agent 前，adapter 會中斷進行中的回合並最多等 3 秒，免得工作階段紀錄停在沒有結果的工具呼叫上。停止時
  先關閉 stdin，3 秒後對群組送 SIGTERM，再 2 秒後送 SIGKILL；不論 agent 怎麼結束，都會持續送訊號直到
  群組消失。
- **工作階段與花費。**[`lib/sessions`](../lib/sessions/) 從 agent 的工作階段紀錄增量讀取先前的工作
  階段、sub agent 和花費。`lib/pricing` 為每次呼叫計價，除非呼叫送到的模型供應商有這個模型的價格。fork
  複製的呼叫只算一次，算在最早的工作階段。

各 adapter：

| Adapter | 行程 | 協定 |
| --- | --- | --- |
| `claude` | `claude -p --input-format stream-json --output-format stream-json ...` | stdin 和 stdout 上的 stream-json 訊息，加上 Claude Code 的控制協定：`initialize`、`can_use_tool`（核准、提問、計畫）、`set_permission_mode`、`set_model`、`apply_flag_settings`、`get_settings`、`get_context_usage`、`interrupt` |
| `codex` | `codex app-server` | JSON-RPC：`thread/start`、`thread/resume` 或 `thread/fork`、`thread/inject_items`、`turn/start`、`turn/steer`、`turn/interrupt`、`thread/compact/start`、`model/list`；核准、提問和 MCP elicitation 以 server request 送來 |
| `pi` | `pi --mode rpc --session-id <id>`（副本用 `--fork <id>`） | JSON lines：`prompt`（也用來 steer）、`abort`、`get_state`、`get_available_models`、`set_model`、`set_thinking_level`、`compact`；擴充功能的對話框以 UI request 送來 |
| `agy` | `agy acp` | 透過 JSON-RPC 的 Agent Client Protocol：`initialize`、`session/new`、`session/resume` 或 `session/load`、`session/prompt`（它的回應結束回合）、`session/cancel`、`session/set_mode`、`session/set_model`、`session/set_config_option`；核准以 `session/request_permission` 送來 |
| `demo` | 無 | 模擬的 agent，會串流思考、一次工具呼叫和回覆，並開啟每一種請求 |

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
  adapter -. "RelaunchError" .-> http["PUT /settings"]
  http -- "BeginProviderSwitch" --> conv
  adapter -- "Endpoint" --> proxy["providerproxy.Proxy<br/>127.0.0.1"]
  agent["Claude Code, Codex"] -- "the proxy's token" --> proxy
  proxy -- "Lookup, the key" --> provider["the provider"]
  source --> proxy
```

- **來源。**[`lib/provider`](../lib/provider/) 的 `Source` 先列出設定檔的供應商，再列出 hub 上 ID 不在
  設定檔裡的供應商。伺服器在 agent 啟動前先同步一次 hub 的供應商，之後每分鐘一次，對象是它加入的 hub
  （啟動時的 webhook，或之後 `agentapi hub join` 寫入的；絕不是 `PUT /webhook` 設定的）。請求寫明主機，
  以主機自己的金鑰簽章（還沒改用金鑰的主機用 hub 的共用 secret）；回應用從它衍生的金鑰加密，並綁定請求的
  nonce，無法重播，別台主機的金鑰也打不開。加入的 hub 網址改變時，它的供應商會被移除，用著其中之一的 agent
  會換回自己的供應商；同一個網址換了新金鑰則保留。
- **代理。**agent 透過 [`lib/providerproxy`](../lib/providerproxy/) 呼叫供應商，永遠拿不到金鑰。代理在
  `127.0.0.1` 上監聽，每個行程有一個隨機 token；沒帶 token 的呼叫得到 401，不會送到任何供應商。它把
  `/<id>/anthropic/…` 和 `/<id>/openai/…` 轉送到供應商的 base URL 並加上金鑰，雙向串流，不跟隨重新導向。
  沒有能監聽的代理時，啟動或切換會失敗，而不是把金鑰交出去。它也記錄每個供應商最近一小時的健康狀況，
  由 `GET /settings` 和摘要回報。
- **切換。**Claude Code 在執行中切換（用代理的網址和 token 送 `apply_flag_settings`，再送 `set_model`）。
  明確失敗時會還原；沒確認的回應則視為狀態不明：adapter 不再接受回合，替換的 agent 從上一個已知的供應商
  和模型啟動。Claude Code 換回自己的供應商，以及 Codex 的每次切換，都需要新的行程。這時伺服器在對話的
  設定鎖裡準備替換，放開鎖之後才啟動。這段期間設定變更得到 409，訊息在佇列裡等待。Codex 把 thread 綁在
  供應商上，所以它開一個新 thread，以文字取得對話的訊息。
- **依供應商計算用量。**每次模型呼叫都算在它送到的供應商。Codex 的紀錄寫明供應商；Claude Code 的沒有，
  所以 Tendyard 把每個工作階段從何時起用哪個供應商記在供應商帳本
  （[`lib/providerlog`](../lib/providerlog/)，見[持久保存的狀態在重新啟動後還原對話與 hub 紀錄](#持久保存)）。
- **價格。**供應商可以帶有它的模型的價格，來自設定檔或 hub；hub 會把它的模型對應到 OpenRouter 公開的
  價目表。送到這種模型的呼叫，改用這個價格計價，而不是 `lib/pricing` 的價格。

<a id="帳號"></a>

### 帳號是 agent 指向的目錄

Claude Code 和 Codex 把登入和狀態放在一個目錄中，可以用變數移到別處（`CLAUDE_CONFIG_DIR`、
`CODEX_HOME`）。帳號（[帳號](agents.zh-TW.md#帳號)）就是這樣一個目錄，
`~/.agentapi/accounts/<agent>/<name>`（[`lib/accounts`](../lib/accounts/)）。agent 自己的目錄是
`default`。切換帳號就是用另一個值啟動 agent。

- **共用。**每個帳號把工作階段紀錄、歷史和使用者的設定連結到預設目錄，所以在任何帳號下都能接續工作
  階段，`lib/sessions` 也照常運作。憑證從不共用。agent 以改名方式儲存共用檔案時，連結會被帳號自己的
  檔案取代。
- **設定。**選擇的帳號是保存狀態中所選設定的一部分。每次啟動前，對話會解析它，把它的環境交給
  adapter。不能再用的帳號會退回 `default`。
- **切換。**`PUT /settings` 換帳號時，會像供應商重新啟動一樣，在同一個工作階段上替換 agent。agent 等待
  登入時，帳號是唯一能改的設定。同時改帳號和供應商會被拒絕。
- **用量上限。**用量上限停止會記下發生的帳號，直到上限重置，或 agent 又能在上面回答。上限適用於登入相同的
  每個帳號（`accounts.Account.Identity`，從 agent 的檔案讀出）。除非設了 `--account-auto-switch=false`，對話會換到
  下一個已登入、未達上限的帳號，並讓停止時的繼續立即到期。
- **新增。**`POST /accounts` 只建立新的帳號目錄並建立連結；下一次讀取設定就會列出它。

<a id="事件與對話狀態"></a>

## Emitter 保存對話狀態並通知訂閱者

`EventEmitter`（[`lib/convstate`](../lib/convstate/)）保存用戶端讀取的內容：訊息、結構化訊息、時間軸、
請求、任務、佇列和狀態快照（狀態、生命週期、伺服器 ID、回合、工作階段、能力、設定、用量、用量上限停止、
重試等待、登入）。

- 訊息、結構化訊息、請求、任務或佇列的每次變更都取得下一個 `seq`。對話有一個 `epoch`，歷史被改寫時
  （收回訊息、重設、當機後還原）會換新。這種變更會關閉訂閱；用戶端帶著舊的 epoch 重新連線，取得完整重播。
- `GET /events` 串流 `message_update`、`status_change`、`rich_message_update`、`agent_error`、
  `request_update`，以及每 15 秒一次的 `heartbeat`。加上 `?sync=1` 時，串流先送 `session_sync`，再加上
  `task_update` 和 `queue_update`（沒有選擇加入的用戶端永遠收不到），epoch 相符時只重播 `since=<seq>`
  之後的變更，並設定 SSE ID，讓 `EventSource` 從 `Last-Event-ID` 接續。落後超過緩衝區的訂閱者會被移除，
  再重新連線。
- 有狀態資料庫時，emitter 只保留最近 100 個任務的結構化訊息和時間軸；更早的頁面從資料庫讀取。完整重播
  包含最近 20 個任務，對 `sync=1` 用戶端從最新的任務送起，讓使用者正在看的任務先完整送到。已關閉的請求
  保留最後關閉的 50 個。
- 使用者訊息開始一個任務；任務期間加入的訊息會 steer 它。agent 閒置且沒有開著的請求時，任務在 3 秒的
  寬限後結束，讓工作有機會繼續。結構化訊息送達時取得進行中任務的 `task_id`。
- emitter 為同時監看多個實例的用戶端維護摘要：狀態、`attention`（agent 為什麼需要使用者）、標題、最新
  任務、請求、佇列、用量、`spend`、`drift` 和 `unread`。每次變更重算一次，只有內容不同時才把 `summary_update` 送到
  `/events?only=summary`。伺服器每分鐘從工作階段紀錄算一次 `spend`，也依供應商分開；它的 `scope` 讓 hub
  把讀同一批紀錄的兩個實例只算一次。`POST /tasks/seen` 記錄用戶端最後一次顯示對話的時間。
- [`lib/webhook`](../lib/webhook/) 像 `/events` 用戶端一樣訂閱 emitter，把它的事件轉成 `task.*`、
  `request.*`、`message.*`、`tool.*`、`login.*`、`limit.*` 和 `agent.error` 事件，一次送一個並重試，以
  `--webhook-secret` 簽章。狀態在 `running` 和 `stable` 之間變更時送出 `run.status_changed`。
- 有狀態資料庫時，emitter 把每次變更交給它的 `Persister`，由它在自己的 goroutine 編碼，所以串流中的長
  訊息不會拖住 emitter。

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

agent 忙碌時，訊息在伺服器的佇列裡等待，人工回覆（`POST /handoff/reply`）也一樣。迴圈每 500 毫秒檢查
第一則訊息能不能送出。到期的繼續或重試會先送出。

回合能不能開始，所有呼叫端都由同一個地方決定：agent 的 supervisor（`native.Supervisor.Gate`）。它看得到
agent 的每一次替換，不論是誰發起的，也看得到更新模組登記的暫停。Tendyard 停止、重新啟動或替換 agent 時，
什麼都不會開始：`POST /message` 把訊息排進佇列，人工回覆協定不提供任何內容。更新在等 agent 閒置時，繼續、
重試和佇列也會等待；使用者送出的訊息仍會送到 agent。佇列最前面的訊息也要等 agent 閒置、沒有暫停狀態。

被拒絕的訊息最多嘗試 5 次。寫入沒有得到確認的訊息會立刻丟掉，因為它可能已經送到 agent。stdin 寫入隨呼叫
的 context 結束，所以不再讀取的 agent 無法佔住伺服器的鎖。佇列每次變更都和對話一起保存，所以已送出或已
刪除的訊息在當機後不會再送一次。

<a id="持久保存"></a>

## 持久保存的狀態在重新啟動後還原對話與 hub 紀錄

[`lib/statedb`](../lib/statedb/) 把對話保存在 SQLite（純 Go 的 `modernc.org/sqlite`，建置不需要 cgo）。

- 資料表有 `messages`、`rich_messages`、`session_events`、`requests`、`queue`、`tasks` 和 `meta`。
  `meta` 保存 agent 類型和工作目錄、epoch 和 seq、工作階段、保存的對話狀態、透過 API 改過的 webhook
  設定、`seen_at`，以及哪個 schema 可以寫入這個檔案。
- 寫入先排進佇列，每 200 毫秒在一個交易裡寫入，串流不必等磁碟。失敗的批次會和之後的寫入合併再試，間隔
  從 50 毫秒倍增到 30 秒；連續失敗四次後聊天介面會收到警告，寫入恢復時再收到一次。保留超過 64 MiB 時，
  變更會被丟掉，檔案也不會標記為正常關閉。
- 正常關閉時檔案標記為正常關閉。當機後，對話換一個新的 epoch，用戶端重新完整載入。檔案以獨占鎖和 WAL
  開啟，權限 0600。
- 啟動時，伺服器還原對話、佇列和工作階段參照，讓 agent 接續自己的工作階段。原本開著的請求還原後是已過期。
  讀不出來的資料列會記錄後略過。
- 編號的遷移更新 schema，記錄在 `PRAGMA user_version`。只新增內容的遷移保留可寫入檔案的最舊 schema；
  改變舊版 Tendyard 寫入內容的遷移會提高它，舊版就會拒絕這個檔案，並說明需要哪個版本。
- `conversation_state` 把所選設定、用量上限停止和重試等待存成一個 JSON 物件，
  `{"version": 2, "settings": {...}, "limit_stop": {...}, "retry_wait": {...}}`。會誤導舊版 Tendyard 的
  欄位會提高版本。第 2 版把供應商和模型放在一起。遇到更高版本的 Tendyard 不帶保存的狀態啟動，並保留
  不認得的內容，不會覆寫它。
- 上傳的檔案放在 `<state-db>.uploads`（沒有狀態資料庫時，放在停止時移除的暫存目錄），存成
  `<checksum>/<name>`。每小時，以及對話清空之後，伺服器移除對話中沒有任何地方參照、且超過 7 天的上傳。

hub 把狀態存在 `--state` 旁的一個 SQLite 資料庫，依它命名（預設的 `instances.json` 對應 `hub.db`），
透過 [`lib/hubdb`](../lib/hubdb/) 存取。hub 的每個部分（實例、工作區段、用量紀錄、派工數字、用量上限、協定漂移、webhook 傳送 ID、設定、
推播、供應商、派工）把狀態放在記憶體並標記變更。一個背景寫入器在一秒內把所有標記的部分寫進同一個交易，
一起做的變更會一起提交。必須先保存才能回應的變更（供應商、新的推播金鑰、GitHub App）會立即寫入。文件
帶有版本；版本不同或解析失敗的文件會讓 hub 停止，快取除外。同一時間只有一個 hub 能開啟資料庫。還沒有
資料庫的 hub，旁邊有 5.17 之前的 hub 留下的 JSON 檔時會拒絕啟動（[儲存、備份與降版](hub.zh-TW.md#儲存備份與降版)）。
hub 啟動時和每天會用 `VACUUM INTO` 把資料庫快照到旁邊的 `backups`，保留最近 7 天和 4 週各自最新的一份，
每次快照後送給瀏覽器 `backup` 事件；`agentapi hub restore` 在持有資料庫鎖的情況下，用 SQLite 的 backup
API 把快照複製回去。實例的 `--state-db` 沒有備份：它只存一段對話，agent 自己的工作階段紀錄也有保存。

- 推播的 VAPID 金鑰在第一次啟動時產生，所以訂閱在重新啟動後仍然有效。裝置隨續期它的 session 結束，或在
  hub 的 token 改變時失效。在設定中移除的裝置會被拒絕，直到它的頁面再次開啟推播。最多保留 50 個裝置。
- 用量紀錄（[`lib/hub/usage`](../lib/hub/usage/)）是 agent 花費和工作時間唯一的一份紀錄：每個花費 scope
  依模型供應商和模型分開的花費，以及每個實例的工作時間，一年又一天內逐小時，之後兩年內逐 UTC 日期
  （`usage_*` 資料表，schema 2）。活動卡片、年度回顧（[`lib/hub/activity`](../lib/hub/activity/)）和趨勢
  都讀它。每個 scope 會從實例的 `GET /spend/history` 補一次 hub 自己記錄之前的日子，比一次回報列出的
  小時更長的空檔，也會用同一個端點帶 `from` 和 `before` 補上（`usage_scopes.heard` 和 `gaps`）。每一列都有
  `source`（`instance`、`backfill`、`gap`、`launcher`，或 `activity-import`：6.2 之前的 hub 的活動帳，
  由 schema 5 併入，只計入用量紀錄本身在同一小時或同一個 UTC 日期沒有的部分），scope 也記下它的主機：主機的 launcher 會回報這台主機的每個 scope
  （`POST /api/usage/report`），雜湊和在該目錄執行的實例相同（`sessions.Store.SpendScope`），所以不論
  誰回報，一個 scope 的一個小時只有一列。`usage_machines`（schema 4）記錄每台主機的 launcher 最後一次
  回報的時間，`usage_machine_scopes`（schema 6）則在數字有效的期間（15 分鐘）保留它最新的每個 scope
  一天和一週的數字，重新啟動後仍在。
- 年度回顧用的派工數字（`dispatch_counts`、`dispatch_jobs`）保留一年又一天內開始、開出 pull request 和
  結束為 done 的每一輪，每輪只算一次。
- 用量上限保留每個訂閱帳號最近一次由摘要回報的各個時段、使用它的實例，以及 30 天的取樣，每個時段每 10
  分鐘最多一筆。
- 協定漂移（[`lib/hub/fleetdrift`](../lib/hub/fleetdrift/)）依實例和每次執行，保留各實例摘要回報的漂移
  （`drift_entries`，schema 6），每個 key 在最後一次出現後保留 30 天，最多 500 列。
- 使用情形（[`lib/hub/insights`](../lib/hub/insights/)）依 UTC 日期、事件和它的屬性保留計數
  （`insights_days`，schema 7），含時間長度的總和與分桶，保留 90 天，另記錄是否開啟（meta 列
  `insights_enabled`）。實例只在記憶體裡保留自己的計數，最多 2,000 個鍵，直到下一個 `insights.batch`
  （每 5 分鐘）和停止時（最多等一秒）；當掉會失去還沒送出的部分，沒有 hub 的實例什麼都不保留。
- 向組織的回報（[`lib/hub/orgreport`](../lib/hub/orgreport/)）保留回報的位址、連結裡的金鑰和最後送出的日期（文件 `org_report`）。
  每天的數字在送出時由用量紀錄、任務卡片和使用情形算出，不另外保存。
- 任務卡片（[`lib/hub/tasks`](../lib/hub/tasks/)）保留每個任務的訊息、回覆、花費和評價（`task_cards`），
  以及發生過的事（`task_events`，兩者都是 schema 8），直到使用者刪除。卡片的 ID 由實例、任務的開始時間和訊息
  算出，重送的任務還是同一張卡片；已結束的不會變回執行中，已刪除的也不會復原。是否保留記錄在 meta 列
  `tasks_enabled`。資料庫開啟 SQLite 的 `secure_delete`，刪除時也會截短 WAL，檔案裡不會留下刪掉的文字。
  搜尋以 `LIKE` 掃過所有卡片。實例這端（`lib/httpapi` 的 `taskCards`）和 webhook 的觀察者一樣讀取 emitter，
  並把每張卡片留在自己的狀態資料庫（`task_outbox`），直到 hub 收下任務的結果。
- 從 hub 頁面交辦的任務，送出前就有卡片：頁面先送到 `/api/tasks`，留下一列狀態為 `queued` 的紀錄（`handoff.go`，
  schema 9），再自己送出訊息；送不出去時就把卡片收回。hub 不會傳任何參照給實例：該實例第一個內容相同的任務會取代
  排隊中的那一列，沿用它的時間，以及它要重做哪張卡片（`redo_of`；`thread` 是各輪的第一張）。所以只要是會送出卡片的
  版本都能用。代價是在 agent 的佇列裡改過內容的任務認不出來：等 agent 閒置、佇列也空了，排隊中的卡片會顯示
  **Not started**。
- agent 透過 `agentapi mcp`（[`lib/hubmcp`](../lib/hubmcp/)）查詢卡片。它是走 stdio 的 MCP server，把
  `instanceapi.AgentQuery` 以主機自己的金鑰簽章後送到 `POST /api/agents/query`；meta 列 `tasks_agents` 開啟時，
  hub 才會回應（`lib/hub` 的 `queryAgents`）。
- git repo（[`lib/hub/repos`](../lib/hub/repos/)）是每個實例最近一次的 `git.repos`，存成一份有版本的文件。實例讀取 git
  自己的檔案找出它們（[`lib/gitrepos`](../lib/gitrepos/)），不執行 git，也不保留任何東西。頁面的交辦輸入框在瀏覽器裡
  比對這些 repo（`chat/src/lib/hub-assign.ts`），並向 hub 查詢類似的任務（`lib/hub/tasks` 的 `Similar`）。

launcher 把 job 存在 `~/.agentapi/jobs.json`，透過 `lib/atomicfile` 整份寫入；檔案損壞或版本不同時
launcher 會停止。

供應商帳本（[`lib/providerlog`](../lib/providerlog/)）是設定檔旁的 `provider-ledger.jsonl`，權限 0600，
同一台主機上這個使用者的所有實例共用。每一行是
`{"at": "<RFC 3339>", "agent": "claude", "session": "<the agent's session ID>", "provider": "<ID or default>"}`，
在鎖檔保護下一次寫入附加。超過 90 天的項目最多一天刪一次。讀取端只讀上次之後附加的內容，檔案被改寫後
從頭讀起。工作階段的項目被刪掉的呼叫，算在 agent 自己的供應商。

SIGUSR1 會把狀態資料庫寫入磁碟。

<a id="重新啟動與更新"></a>

## 重新啟動前先驗證替換程式，再交接工作

- 替換 agent 的只有一個擁有者：生命週期的轉換函式，再由對話的 supervisor 記錄每一次替換；兩者都由對話
  的鎖保護（見 [native-lifecycle.md](specs/native-lifecycle.md)）。伺服器發起的替換（重新啟動、換工作
  階段、切換供應商或帳號、更新 agent 的 CLI）彼此以 409 互斥，並會取代對話自行發起的替換（agent 結束後、
  復原、登入檢查）。每次替換只算一次，以 `replacing`、再以 `done` 或 `failed` 告知 observer。
- 伺服器發起的替換分兩步。第一步在 `Server.mu` 底下開始，讓舊 agent 退場：從此忽略它的事件。回合進行中
  或正在壓縮 context 時，切換會以 409 拒絕，不做任何改變。關閉舊 agent、啟動新 agent 時不持有
  `Server.mu`。這段期間 supervisor 擋住佇列；`/status`、`/handoff` 和 `/queue` 仍會回應。
- `DELETE /messages` 清空對話、請求和佇列，並在新的工作階段上重新啟動 agent。新 agent 啟動前，Tendyard
  執行 CLI 的更新指令（`claude update`、`codex update`、`pi update --self`、`agy update`），最多 3 分鐘，
  並持有使用者快取目錄中的鎖，讓共用同一個 CLI 的實例輪流更新。
- Tendyard 收到 SIGUSR2 時原地重新啟動（見[啟動時連接 agent 與 server，關閉時釋放資源](#啟動與關閉)）。
  `agentapi restart` 一次對這台主機上一個登錄的實例送訊號，等它以新的伺服器 ID 重新登錄。新執行檔沒通過
  檢查的實例會照舊執行，原因寫在它的紀錄裡。hub 不會原地重新啟動，由它的服務管理員重新啟動。
- `POST /update`（需要 `--allow-update`）把最新發行版安裝到程式的位置
  （[`lib/selfupdate`](../lib/selfupdate/)），等到 agent 沒有回合、壓縮、開著的請求或替換，再原地重新
  啟動。`"now"` 跳過等待；`DELETE /update` 在重新啟動開始前可以取消。失敗時狀態留在 `failed`，伺服器繼續
  提供服務。每一步都會改變摘要的 `update`，hub 看得到。
- `POST /agent/update`（需要 `--allow-update`）執行 CLI 的更新指令，以同樣方式等 agent 閒置，再在原本的
  工作階段上重新啟動 agent。版本沒變，或安裝後已有 agent 啟動過時，它以 `done` 結束，不重新啟動。
- `/status` 回報 `starting`、`ready`、`running`、`restarting`、`exited` 或 `failed`。前三種跟著對話的
  狀態；其他的由伺服器依 supervisor 的替換設定。

<a id="shell-終端機"></a>

## Server 在 agent 之外管理一個共用 shell

[`lib/shellterm`](../lib/shellterm/) 在 agent 的工作目錄裡，以虛擬終端機執行一個登入 shell，環境是
agent 的環境去掉 Tendyard 自己的變數。第一個用戶端訂閱時啟動，所有用戶端離開後仍繼續執行。輸出寫入
256 KiB 的捲動緩衝區和每個觀看者的緩衝區；落後的觀看者會被移除，重新連線後取得捲動緩衝區。
`GET /terminal` 串流 base64 的 `output` 和 `exit` 事件，`POST /terminal/input` 輸入（shell 不讀取時
10 秒後回 503），`/terminal/resize` 設定大小。`GET /terminal/ws` 在一條 WebSocket 上傳這三種，給每個
請求都會被代理拖慢的用戶端使用；socket 失敗時聊天介面改用串流。關閉時會掛斷終端機，2 秒後結束 shell 的
行程群組。

<a id="檔案"></a>

## 檔案端點在範圍與大小限制內讀取工作目錄

檔案檢視器（[`lib/workspacefs`](../lib/workspacefs/)）讀取 agent 工作目錄裡的路徑（會跟隨並檢查
symlink），或以絕對路徑讀取暫存目錄裡的路徑（`os.TempDir`，Unix 上還有 `/tmp`），透過 `os.Root` 開啟，
symlink 無法把路徑帶出去。只讀一般檔案，最多 1 MiB。`GET /files/find` 依路徑結尾尋找 agent 提到的檔案，
廣度優先，最多 50,000 個項目或 2 秒。

diff 和「變更」分頁（[`lib/gitdraft`](../lib/gitdraft/)）從不執行 repo 設定的程式。git 只讀取物件、ref
和 index，並關閉 fsmonitor、拒絕所有傳輸協定。Tendyard 自己比較工作目錄和 index，並在暫存目錄裡用
`git diff --no-index` 比較兩邊的副本，不使用使用者或系統的 git 設定。擬稿用的 patch 會裁到 200,000
位元組，公平分給各檔案。一次只擬一份稿，最多 90 秒，以 headless 方式執行 agent 的 CLI；見
[安全性](security.zh-TW.md#擬稿會執行-agent-的-cli)。

`GET /files/preview`（[`lib/htmlpreview`](../lib/htmlpreview/)）回傳 HTML 檔，把它以相對路徑參照的檔案
內嵌成 data URL（副檔名要相符、不在隱藏目錄、每個最多 4 MiB、總共 16 MiB）。聊天介面把它放在沒有
`allow-same-origin` 的 sandbox iframe 裡顯示，iframe 載入有自己 Content-Security-Policy 的
`preview-frame.html`。頁面沒有來源網域，所以它的腳本讀不到聊天介面，也無法帶著 cookie 呼叫 API。
`GET /files/image` 和 `GET /files/pdf`（最多 50 MiB）會送出 `nosniff` 和 sandbox 政策。

上傳的檔案存成 `<checksum>/<name>`，checksum 是內容 SHA-256 的前 8 個位元組，所以路徑不會改變；沒用到的
在 7 天後移除（[持久保存的狀態在重新啟動後還原對話與 hub 紀錄](#持久保存)）。

<a id="安全模型"></a>

## 存取控制保護 agent 已具備的操作能力

使用說明見 [security.zh-TW.md](security.zh-TW.md)。

- 系統沒有獨立的使用者帳號或角色。通過主機與來源檢查、以及（若已啟用）token 驗證的用戶端，就擁有 agent
  的能力：agent 以 bypass 權限模式啟動，shell 終端機可以執行指令。
- `--api-token` 以固定時間比對。瀏覽器透過 `POST /auth/session` 登入，它設定一個 HttpOnly、
  SameSite=Strict 的 cookie，存的是 token 的 HMAC，所以更換 token 會讓所有瀏覽器登出。
- `--bind` 限制誰能連線，`--allowed-hosts` 決定接受哪些 `Host` 標頭（預設接受 `localhost` 和任何 IP
  位址，用來防範 DNS rebinding），`--allowed-origins` 決定哪些來源可以從瀏覽器呼叫 API。其他來源的網頁
  送出會造成改動的請求時，除非那個來源列在清單上，否則一律拒絕；server 和 hub 都以同樣方式檢查 WebSocket
  升級請求。這些檢查在 [`lib/httpmw`](../lib/httpmw/)。
- server、hub 和 launcher 給用戶端 10 秒送完請求標頭，閒置 2 分鐘的 keep-alive 連線會關閉。hub 以
  主機金鑰簽章、不需要 session 的路由也只給 10 秒送完 body。
- 上傳的檔案存放在私有目錄，只回傳圖片。工作目錄和暫存目錄以外的檔案無法開啟。
- webhook 會把設定要送的事件（包括對話）送到它的網址，而 `PUT /webhook` 可以修改網址；它的 HMAC
  secret 只能寫入、無法讀回。
- 透過 API 更新預設關閉，要用 `--allow-update` 開啟。它只安裝這個平台最新的正式發行版，並以發行版的
  `checksums.txt` 檢查，請求無法指定版本或網址。Tendyard 從不執行 `sudo`。
- 每台主機用自己的金鑰簽章（[`lib/hub/machinekeys`](../lib/hub/machinekeys/)，
  [規格](specs/machine-credentials.md)），金鑰由 `agentapi hub join --code` 以加入碼取得，`rotate` 更換
  （[`lib/hubjoin`](../lib/hubjoin/)）。hub 的頁面可以透過主機上的一個實例，讓還在用共用 secret 的主機換成自己的金鑰：
  實例提供公鑰（`POST /hub/key/offer`），hub 的加入碼只對這把公鑰有效。
  hub 只用請求所聲稱主機的金鑰檢查事件、供應商同步和 token 請求，拒絕已撤銷的主機，並在
  `--refuse-shared-secret` 之前接受沒有金鑰的主機用共用的 `--secret`。hub 把金鑰（HMAC 需要原值）存在
  資料庫，加入碼則只存雜湊。hub 收過的事件、token 請求、用量回報和更換金鑰的請求也記在資料庫，直到簽章失效，
  重送的一律拒絕。job 的 GitHub token 和供應商同步的回應一樣用這把金鑰加密，前提是 launcher 有送 nonce
  （6.11 以上）。
- hub 持有實例的 API token，只會送到有簽章的事件（timestamp 和 body 的 HMAC，不超過 10 分鐘，
  每次傳送只處理一次）或已登入者加入的實例網址。代理只轉送到已連上的實例。事件只能搬動 hub 確定網址已
  失效、而且屬於簽章主機的實例。一台主機的金鑰仍然可以把這台主機的新實例 ID 指向自己的位址，拿到
  `--instance-token`。job 的 Tendyard 改用它的 launcher 的 token，只會送給
  位在那個 job 所在主機位址上的實例。
- 派工只採計 job 目前這次執行送來的 `task.*` 事件，而且 hub 要在那次執行所在主機的位址上讀到它。hub 只
  呼叫 http 或 https、不含帳密的實例、launcher 和推播服務網址，絕不連 link-local 或未指定位址，loopback
  只在設了 `--allow-loopback-instances` 或 `--allow-loopback-launchers` 時才允許。網址檢查一次，名稱解析
  後每次連線再檢查一次，client 也不跟隨重新導向（[`lib/netguard`](../lib/netguard/)）。推播 endpoint
  必須屬於瀏覽器的推播服務或 `--push-service-hosts`。
- 瀏覽器以 hub token 登入，換取 HttpOnly、SameSite=Lax 的 cookie，以 token 和 session 的 epoch 簽章，
  30 天有效。`POST /api/session/revoke-all` 把 epoch 往前推，不必換 token 就結束所有 session。同一個位址
  10 分鐘內送錯 10 次 token 會得到 429。代理會移除瀏覽器的 cookie 以及 `Authorization`、`Origin`、
  `Referer`、`Sec-Fetch-*` 標頭，也會移除實例的 `Set-Cookie`，在每個回應加上
  `Content-Security-Policy: sandbox`，並拒絕修改實例的 webhook。已登入的瀏覽器可以產生加入碼，只能從設了
  token、而且仍接受共用 secret 的 hub 取得它（`GET /api/join`）。
- 模型供應商的金鑰放在設定檔（其他人讀得到時 Tendyard 會警告）和 hub 的資料庫（0600）。hub 的 API 從不
  回傳金鑰；同步只回應以主機金鑰（或共用 secret）簽章的請求，並以從它衍生的金鑰用 AES-256-GCM 加密。
  每台加入的主機都拿得到每一把金鑰。agent 永遠拿不到金鑰：它帶著這個行程的 token，透過供應商代理呼叫供應商。
  同一個使用者底下的行程可以讀到這個 token，在 Tendyard 執行期間使用代理，但看不到金鑰。
- hub 派送的登入 token（[`lib/hub/logins`](../lib/hub/logins/)、[`lib/hublogin`](../lib/hublogin/)）用同樣的方式傳送
  （[`lib/hubsync`](../lib/hubsync/)），但有兩點不同：只有選給這個 token 的主機，以自己的金鑰簽章才拿得到；而且 agent
  確實會在環境變數裡拿到它。只有 CLI 說沒有自己的登入時才會用。
- 上層 agent 工作階段會為它執行的指令設定環境變數（包含機密資訊）；agent 不會繼承這些變數，也不會拿到
  Tendyard 的機密：API token、webhook 與 hub 的 secret 和 token（[`lib/procenv`](../lib/procenv/)）。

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
| Tendyard 的機密：`AGENTAPI_*_TOKEN` 與 `AGENTAPI_*_SECRET`（`AGENTAPI_API_TOKEN`、`AGENTAPI_WEBHOOK_SECRET`、`AGENTAPI_HUB_SECRET`、`AGENTAPI_HUB_TOKEN`、`AGENTAPI_HUB_INSTANCE_TOKEN`、`AGENTAPI_GENERATED_API_TOKEN`），以及 `AGENTAPI_HUB_JOIN_CODE` |

`CLAUDE_CONFIG_DIR`、`CODEX_HOME`、`PI_CODING_AGENT_DIR` 與 `ANTHROPIC_*` 等設定會保留。
清除之後，Claude Code adapter 會再設定它的協定需要的 `CLAUDE_CODE_ENTRYPOINT=sdk-cli`
與 `CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1`。共用的 shell 另外會移除 Tendyard 自己的
`AGENTAPI_*` 變數。

<a id="聊天介面"></a>

## 內建聊天介面與其他用戶端使用相同 HTTP API

`chat/` 是 Next.js 與 React 的應用程式，用 bun 建置成靜態輸出。`make embed` 把建置結果複製到
`lib/httpmw/chat/`，由執行檔內嵌。建置時使用一個佔位的基礎路徑，由伺服器改寫成 `--chat-base-path`
（預設為 `/chat`）。每個回應都帶有 Content-Security-Policy，行內腳本的雜湊值在啟動時、填入基礎路徑和
版本之後才算出；見[安全性](security.zh-TW.md#內容安全政策限制聊天介面和-hub-頁面能執行的內容)。聊天
介面的程式碼結構見 [chat/README.md](../chat/README.md#the-code-separates-rendering-state-and-generated-api-types)。

- 聊天介面讀取 `/events?sync=1`，記住最後的 `seq` 以便增量重播。結束的串流會重新開啟；失敗的串流在退避
  後重開；沒有動靜的串流由 watchdog 重開。每個事件各自檢查、各自套用；格式錯誤的事件略過並發出警告。
  IndexedDB 為每個伺服器保留最近 20 個任務，供下次造訪使用。
- 對話是一個 reducer，不需要 React 就能測試。元件分片讀取狀態，只有自己那一片改變時才重新渲染。更早的
  任務在讀者往上捲時一頁一頁讀取。
- API 的型別由 `openapi.json` 產生，請求從中指定路由和方法，所以伺服器拿掉的路由會無法通過型別檢查。
  hub 的 wire 型別也以同樣方式由 `lib/hub/hub-schema.json` 產生。
- `/chat/hub/` 是 hub 的頁面，由 `agentapi hub serve` 以同一份建置提供。它在框架裡開啟每個 agent 的
  聊天介面（`/chat/embed?hub=1`），並保留最近開過的 agent 的框架（4 個，手機上 2 個），隱藏起來。隱藏的
  聊天介面不會把任務標為已看，也不發出提醒，並在 3 秒後暫停串流（在背景分頁則是 30 秒），免得這些框架
  用光瀏覽器連到 hub 的連線。hub 的清單、徽章和提醒來自它自己的 `/api/events`，不是來自框架。Usage 頁的卡片也一樣：
  hub 合併後送出的 `limits`、`usage` 和 `activity` 事件（`lib/hub/live.go`）讓卡片重新讀取數字，`drift`
  則帶著 hub 保留的協定漂移；hub 不送這些事件時，卡片改為定時讀取。

<a id="框架協定"></a>

### hub 頁面和它的框架以有版本的協定溝通

hub 的頁面和每個框架裡的聊天介面以視窗訊息溝通（`chat/src/lib/hub-frame-messages.ts`）。兩者都由 hub 提供，
來源網域相同；雙方都會檢查訊息的來源網域、是否來自對方的視窗，以及 `source: "agentapi.hub"`，並逐欄
讀取（聊天介面用 `parseToFrame`，hub 用 `parseFromFrame`）。不認得的訊息和欄位都會略過，所以不同建置的
聊天介面和 hub 頁面也能搭配：沒收到 `favorites` 時，輸入框就不顯示 ☆。

| 訊息 | 傳送方 | 欄位 | 起始版本 |
| --- | --- | --- | --- |
| `ready` | 聊天介面 | `v`、`app`（協定 1） | 0 |
| `instance` | hub | `instance`（實例列要顯示的：ID、名稱、狀態、標籤、分頁，以及可省略的 agent、主機、版本、更新、同一台主機的 agent）；`v`、`app`（協定 1） | 0 |
| `favorites` | hub | `favorites`，全部的我的最愛，給輸入框的 ☆ 用（`components/message-input/favorites-menu.tsx`） | 0（聊天介面 3.5） |
| `shown` | hub | `shown`：hub 是否正顯示這個框架 | 0（聊天介面 4.5） |
| `task` | hub | `task`：要顯示的任務，來自它的[卡片](hub.zh-TW.md#任務)（`id` 是它的訊息，`startedAt`，以及每次要求都會增加的 `ask`，重送時只算一次） | 0（聊天介面 6.6） |
| `back`、`home`、`cancel-update`、`manage-favorites` | 聊天介面 | 無 | 0 |
| `open` | 聊天介面 | `id`：同一台主機的另一個 agent | 0 |

聊天介面每次載入（包括重新載入）都會送出 `ready`；hub 以 `instance`、`favorites` 和 `shown` 回應，之後
內容有變動時再送一次。交握訊息帶有協定版本 `FRAME_PROTOCOL`：整數 `v`，以及 `app`，也就是傳送方頁面
所屬的 Tendyard 建置。提供頁面的程式會把自己的版本填進頁面的 `tendyard-version` meta 標籤；只有瀏覽器
每次載入都會檢查的頁面帶有它，建置資源則沒有。沒有 `v` 的訊息來自協定 1 之前的一端，視為協定 0，建置
不明。舊的一端會讀錯的變更要升到下一個版本，由同時認得兩者的一端先看對方的 `v`；舊的一端少了也無妨的
欄位則不必。

頁面開著時 hub 以另一個版本重新啟動，保留的框架不會知道，頁面則會從串流的 `hub_version` 得知。建置和
hub 不同的框架會在下次顯示時重新載入：收在後面時不載入，免得保留的框架同時載入；顯示中時也不載入，因為
可能有人正在輸入。頁面本身則以一個 toast 提供重新載入。

<a id="測試"></a>

## 套件、介面與端對端測試分別驗證不同邊界

- Go 測試和程式碼放在一起，以 `CGO_ENABLED=0` 執行；和時間有關的程式碼使用 `coder/quartz` 的時鐘。
  `TestLifecycleModel` 以隨機的事件序列檢查 native 生命週期的不變條件。
- Adapter 有模擬 agent 行程的測試骨架、以真實 CLI 的去識別化擷取資料建立的重播測試，以及把它們的結構化
  訊息和工作階段紀錄解析器的結果相比對的一致性測試。`nativetest` 為對話與 HTTP 測試提供假 adapter。
- 錄製的協定測試能抓到改了協定的 CLI 新版。`make record-fixtures` 讓每個 adapter 對已登入的真實 CLI 跑
  幾個便宜的情境，記下每一行 stdin 和 stdout。寫入 `lib/native/<agent>/testdata/recorded/` 之前，去識別化
  工具會移除路徑、名稱、憑證、帳號欄位和 ID。[`protoreplay`](../internal/protorecord/protoreplay/) 不需要
  CLI 就能重播 CLI 那一端：adapter 寫出的內容必須相符，協定漂移的警告也會讓測試失敗。CLI 更新後重新錄製
  並執行測試。fixture 含有疑似機密或家目錄，或已登入帳號的電子郵件、組織、工作區、方案或 ID 不是
  `REDACTED` 時，`TestFixturesAreScrubbed` 會失敗。
- `e2e/` 以腳本化的 Claude Code `e2e/fakeclaude` 測試伺服器執行檔，包括原地重新啟動。
- CI 執行 `golangci-lint`（包含對列舉的 exhaustive 檢查）、`paralleltestctx`、`make gen`（產生的 schema
  和聊天介面的型別都必須和程式碼一致），以及聊天介面的 eslint、`bun test` 和 `tsc`。`lib/` 和 `cmd/` 的
  測試也會以 race detector 執行。測試的 job 都在 repo 自架的 Linux runner 上執行；沒有任何 job 測 macOS 或
  Windows。來自 fork 的 pull request 不執行，因為它們的程式碼會在 runner 的機器上執行。
- 推送到 `main` 時，依 Conventional Commit 訊息發行。Release workflow 先問 `release-version.sh` 這個
  commit 會不會發行任何版本，再執行測試（以可重複使用的 workflow 呼叫 `go-test.yml`），通過後才發行。它在
  自己專用的 runner 上執行（見 MAINTAINERS.md），檢查每個執行檔都是為對應平台建置的，並把 `CHANGELOG.md`
  的 `## Unreleased` 項目移到新版本底下。如果之後的推送已發行包含這個 commit 的版本，或這個 commit 已不在
  `main` 上，這次推送就不會發行。

<a id="設計原則"></a>

## 共用介面約定讓 agent 與用戶端彼此獨立

- Tendyard 透過 Claude Code、Codex、Pi 和 Antigravity CLI 的結構化協定驅動它們，而不是它們的終端機介面。
- 用戶端依能力（capabilities）決定要提供什麼，從不依 agent 類型。
- Adapter 回報完整的快照；由對話和 emitter 把它們轉成更新。
- 嘗試編號和不重複的 ID 確保被替換掉的 agent 無法改變對話。
- 送到瀏覽器的內容都可以重播：訊息、結構化訊息和請求的每次變更都有序號，其餘內容整份重播，
  落後的用戶端會重新載入狀態。
