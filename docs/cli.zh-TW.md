# CLI 參考

[English](cli.md) | 繁體中文

`agentapi` CLI 可啟動 agent、把主機接到 hub，以及維護執行中的實例。依需要的角色選擇指令：

- **執行 agent：**`server` 啟動 API 與聊天介面；`account` 管理 Claude Code 和 Codex 可以切換的帳號。
- **協調主機：**`hub` 監看實例並派發 issue，`host` 執行工作主機上的 launcher，`mcp` 讓 agent 在 hub 上查詢過去的任務。
- **維護實例：**`list`、`restart` 與 `update` 用來檢查或替換執行中的 server。

下方依指令列出旗標，最後提供[資源量測](#資源用量)。

## `agentapi server`

啟動 HTTP 伺服器以控制 agent。若要為 agent 加上啟動參數，請將完整指令放在 `--` 分隔符號之後。

```bash
agentapi server -- claude --allowedTools "Bash(git*) Edit Replace"
```

agent 是 Claude Code、Codex、Pi 或 Antigravity CLI（見 [Agent](../README.zh-TW.md#agent)）：

```bash
agentapi server -- codex -a on-request
agentapi server -- pi
agentapi server -- agy
```

### 旗標

每個旗標都可以改用環境變數設定：`AGENTAPI_` 加上大寫的旗標名稱，並把 `-` 換成 `_`
（例如 `AGENTAPI_ALLOWED_HOSTS`）。清單在旗標中以逗號分隔，在環境變數中以空白分隔。

也可以寫在 `~/.agentapi/config.yaml`（`--config` 可指定其他檔案），以旗標名稱為 key，套用到這個
使用者啟動的每個伺服器；旗標或環境變數會覆蓋設定檔。不是旗標名稱的設定會記在 log 中；讀不了的檔案會
記下並略過，agent 仍會啟動。[`agentapi hub join`](#agentapi-hub) 會寫入這個檔案；含有 secret 時
請只讓擁有者讀取（`chmod 600`）。檔案或目錄設定開頭的 `~` 代表家目錄，不論設定來自哪裡。
`state-db` 和 `pid-file` 指的檔案只能給一個伺服器使用，所以寫在設定檔時，路徑中都要有 `{port}`
（`{hostname}` 也會填入）；沒有的話，每個伺服器都會略過這個設定並記下警告，旗標或環境變數則照常
有效。不寫 `state-db` 也會保留對話，預設就是[每個實例一個狀態資料庫](agents.zh-TW.md#持久保存的工作階段)；
`state-db: off`（或 `""`）會關閉它。

```yaml
webhook-url: http://hub.vpn:3290/hooks
webhook-secret: s3cret
webhook-events: [instance.*, task.*, request.*]
public-url: http://dev-1.vpn:{port}
```

| 旗標 | 預設值 | 說明 |
| --- | --- | --- |
| `-t`, `--type` | 由 agent 指令判斷 | agent 類型：`claude`、`codex`、`pi`、`agy` 或 `native-demo`；見 [Agent](../README.zh-TW.md#agent) |
| `-p`, `--port` | `3284` | 監聽的連接埠 |
| `--bind` | 所有網路介面 | 監聽的位址；見[監聽位址](security.zh-TW.md#監聽位址) |
| `--state-db` | `~/.agentapi/state/<port>-<agent>-<directory>.db` | 保存對話、並接續 agent 工作階段的 SQLite 檔案；`{port}` 和 `{hostname}` 會填入；`off` 關閉；`--port 0` 預設沒有；見[持久保存的工作階段](agents.zh-TW.md#持久保存的工作階段) |
| `--terminal` | `true` | 給聊天介面使用、位於 agent 工作目錄的 shell；見[終端機](agents.zh-TW.md#終端機) |
| `--auto-continue` | `false` | 回合因用量限制停下時，在限制重置後繼續；見[達到用量限制時](agents.zh-TW.md#達到用量限制時) |
| `--account-auto-switch` | `true` | 用量限制讓 Claude Code 或 Codex 停下時，換到下一個已登入且未受限制的[帳號](#agentapi-account)、在同一個工作階段上重新啟動它，並繼續回合；沒有這樣的帳號時，改由 `--auto-continue` 決定；見[帳號](agents.zh-TW.md#帳號) |
| `--retry-delays` | `30s,1m,2m,5m*12` | 回合因暫時性的 API 錯誤失敗後，每次重試前等多久（`5m*12`：重複 12 次）；`off` 關閉重試；見[暫時性的 API 錯誤](agents.zh-TW.md#暫時性的-api-錯誤) |
| `--prices` | | 每百萬 tokens 模型價格的 JSON 檔，新增或取代內建價格；見[工作階段花費](agents.zh-TW.md#工作階段花費) |
| `-I`, `--initial-prompt` | | 給 agent 的第一則訊息；以管線輸入時從 stdin 讀取 |
| `-W`, `--term-width`, `-H`, `--term-height` | | 已棄用且沒有作用：PTY transport 的終端機大小 |
| `--api-token` | 關閉 | 要求 Bearer token；不帶值時會產生隨機 token 並印出；見 [API token 驗證](security.zh-TW.md#api-token-驗證) |
| `-a`, `--allowed-hosts` | `localhost`、`127.0.0.1`、`[::1]` | IP 位址以外接受的 `Host` 名稱，`*` 表示全部；見[允許的主機](security.zh-TW.md#允許的主機) |
| `-o`, `--allowed-origins` | `http://localhost:3284`、`http://localhost:3000`、`http://localhost:3001` | 允許從瀏覽器呼叫 API 的來源，`*` 表示全部；見[允許的來源](security.zh-TW.md#允許的來源) |
| `--webhook-url` | | webhook 事件 POST 的目的網址；見 [Webhook](api.zh-TW.md#webhook) |
| `--webhook-events` | `run.status_changed` | 要送的事件：類型、群組（`task.*`）或 `*` |
| `--webhook-secret` | | 為每次傳送簽章的 secret（`X-AgentAPI-Signature-256`） |
| `--webhook-heartbeat` | `60s` | `instance.heartbeat` 的間隔；`0` 為關閉 |
| `--instance-id` | `<hostname>:<port>` | 在 `GET /summary` 和每個 webhook 事件中代表這個實例的 ID；見[監看多個實例](api.zh-TW.md#監看多個實例) |
| `--name` | 工作目錄的名稱 | 監看多個實例的用戶端顯示的名稱 |
| `--registry` | `true` | 執行期間在登記目錄保留登記檔；見[監看多個實例](api.zh-TW.md#監看多個實例) |
| `--registry-dir` | `~/.agentapi/instances` | 登記目錄 |
| `--public-url` | | 可以連到這個實例的網址，會放在 `GET /summary` 和每個 webhook 事件中；`{port}` 和 `{hostname}` 會填入，`{ip}` 則填入這台主機通往 webhook 網址那條路由上的 IPv4 位址（沒有 webhook 網址或找不到這條路由時，取第一個私有網路位址，其次是 CGNAT 位址），執行期間最多每 30 秒重新查詢一次；查不到時沿用上一個位址 |
| `--config` | `~/.agentapi/config.yaml` | 設定檔：以旗標名稱設定，優先順序低於旗標和環境變數 |
| `--allow-update` | `false` | 讓 API 用戶端（例如 hub）把 Tendyard 更新到最新發行版，再原地重新啟動，也能更新 agent 的 CLI，再在原本的工作階段上重新啟動 agent；見[透過 API 更新](api.zh-TW.md#透過-api-更新)與[更新 agent CLI](api.zh-TW.md#更新-agent-cli) |
| `--report-git-repos` | `true` | 告訴這個 Tendyard 加入的 hub，工作目錄所在和往下三層以內有哪些 git repo：擁有者和名稱、路徑、分支和最近使用的時間，不含檔案內容；見 [git repo](hub.zh-TW.md#git-repo) |
| `--webhook-timeout` | `10s` | 每次傳送的逾時時間 |
| `--webhook-max-attempts` | `3` | 傳送的嘗試次數 |
| `--webhook-payload-template` | | POST 內容的 Go `text/template` 範本 |
| `-c`, `--chat-base-path` | `/chat` | 聊天介面的基礎路徑 |
| `--pid-file` | | 寫入伺服器行程 ID 的檔案，給關閉腳本使用；`{port}` 和 `{hostname}` 會填入 |
| `--log-level` | `info` | 記錄的最低層級：`debug`、`info`、`warn` 或 `error` |
| `-P`, `--print-openapi` | | 印出 OpenAPI schema 後結束 |

Tendyard 把 log 寫到標準輸出，每筆一行 `time=… level=… msg=…`。`--log-level debug`（或
`AGENTAPI_LOG_LEVEL`、設定檔中的 `log-level`）會加上排查問題用的內容，例如 agent 的命令列、登入
檢查，以及成功的讀取（狀態碼低於 400 的 `GET`、`HEAD`、`OPTIONS` 請求；用戶端會輪詢 `GET /status`，
所以 `info` 不記這些）；`warn` 和 `error` 則略過例行的紀錄。層級不正確時，伺服器不會啟動。

## `agentapi update`

將 Tendyard 執行檔更新為 GitHub 上的最新發行版。

```bash
agentapi update            # 下載並安裝最新版本
agentapi update --check    # 僅檢查是否有可用更新
agentapi update --force    # 即使已是最新版本也執行更新
agentapi update --restart  # 更新後讓執行中的實例改用新版本
agentapi update --restart --allow-update  # 之後也讓 hub 可以更新它們
```

更新前，Tendyard 會先依據該版本的 `checksums.txt` 清單，以 SHA-256 驗證下載的執行檔，
通過後才取代目前的執行檔。若清單不存在、格式錯誤、檢查碼與下載檔案不符，或下載的執行檔執行起來
不是該版本，就會拒絕更新。取代執行檔時，使用的鎖定檔和[透過 API 更新](api.zh-TW.md#透過-api-更新)相同。
查詢發行版最多 1 分鐘；等待鎖定檔、下載與取代執行檔則最多 10 分鐘。

執行中的實例在重新啟動前仍是舊版本。`--restart` 會像
[`agentapi restart --all`](#agentapi-restart) 一樣，重新啟動仍在執行舊執行檔的 Tendyard；
執行檔已是最新版本時也會重新啟動，因為可能是其他更新取代了它。
透過 `sudo` 執行時（安裝在 `/usr/local/bin`），重新啟動的是執行 `sudo` 那位使用者的 Tendyard，
依據該使用者的登記目錄。hub 不在其中：請用服務管理工具重新啟動，例如
`systemctl restart agentapi-hub`。

`--allow-update` 會在 `--restart` 之前，先把 `allow-update: true` 寫進設定檔（`--config`，預設是
執行 `sudo` 那位使用者的 `~/.agentapi/config.yaml`，檔案擁有者仍是該使用者），重新啟動後的
Tendyard 從此就能由 [hub](hub.zh-TW.md#從-hub-更新) 更新。設定檔裡的其他設定都會保留，
和 `agentapi hub join --allow-update` 一樣。搭配 `--check` 時不會寫入任何東西。

## `agentapi restart`

原地重新啟動執行中的實例，例如在更新取代執行檔之後：

```bash
agentapi restart 3285 3286  # 這些連接埠上的實例
agentapi restart --all      # 你在這台主機上的所有實例
```

`agentapi restart` 從[登記目錄](api.zh-TW.md#監看多個實例)找到這些 Tendyard，並送出 SIGUSR2。Tendyard 會先以
`--version` 執行啟動時的程式，再以之後要用的參數和環境變數執行一次，確認它能以這些設定啟動：
旗標、`AGENTAPI_*` 環境變數和設定檔、agent 的參數，以及它能寫入的狀態資料庫。任一項失敗時（例如
更新帶來的發行版不接受某個設定），記下原因並繼續提供服務，`agentapi restart` 也會回報它仍照原樣
執行。成功時就像關閉那樣停止（中斷並關閉 agent、寫入狀態資料庫、刪除登記檔，webhook 也會送出
`instance.stopped`），再在同一個行程中
以相同的參數和環境變數執行同一個路徑。PID 不變，所以 PID 檔和等待它的上層 shell（例如 Coder
workspace 的啟動腳本）仍然有效，輸出也照舊寫到原本的地方。這個指令會等到每個實例以新的
`server_id` 在原連接埠上回應，並印出新版本。

- 有狀態資料庫時（預設），對話會保留，agent 也會接續原本的工作階段。關閉時，agent 同樣會接續
  工作階段：重新啟動會把工作階段的 ID 交給新程式，新程式再從工作階段的紀錄讀回對話，就像從
  [先前的工作階段](agents.zh-TW.md#先前的工作階段)開啟它一樣。僅限 Claude Code、Codex 和 Pi。佇列、待回覆的
  請求、選擇的設定，以及用量限制的停止或重試等待都會重新開始，先前送過的 `--initial-prompt`
  也不會再送出。紀錄已經不在的工作階段會重新開始，聊天介面會顯示警告。
- 只會重新啟動你自己的 Tendyard，而且登記檔必須對應到執行中的 `agentapi server`。透過 `sudo`
  執行時，指的是執行 `sudo` 那位使用者的 Tendyard。
- 這個指令若是在某個 Tendyard 底下執行（例如 agent 執行 `agentapi update --restart`），那個
  Tendyard 會最後才重新啟動；重新啟動會關閉 agent，這個指令也可能隨之結束。
- `--registry-dir` 可讀取其他登記目錄，`--timeout`（預設 `1m`）限制等待每個實例的時間。
- Windows 不支援。

## `agentapi list`

從[登記目錄](api.zh-TW.md#監看多個實例)列出這台主機上執行中的實例，以及每個 `GET /summary` 的內容：
閒置、工作中、需要你處理什麼（`needs request`），以及未讀的任務。

```bash
agentapi list
NAME      AGENT   STATE                  URL                    TITLE
api       claude  needs request, unread  http://localhost:3284  Fix the failing test
frontend  codex   working                http://localhost:3285  Add the settings page
```

`--json` 以 JSON 輸出登記檔和摘要，`--registry-dir` 讀取其他目錄，`--api-token`（或
`AGENTAPI_API_TOKEN`）會送給需要 token 的實例。

## `agentapi account`

管理 Claude Code 和 Codex 可以使用的訂閱帳號；見[帳號](agents.zh-TW.md#帳號)。每個帳號是設定檔旁
`accounts/` 中的一個目錄（`~/.agentapi/accounts/<agent>/<name>`）；`--config` 指定另一個設定檔，
也就換了目錄。`default` 是 agent 自己的目錄，一定存在。

```bash
agentapi account add codex work
The codex account work is /home/me/.agentapi/accounts/codex/work.
Shared with /home/me/.codex: sessions, archived_sessions, history.jsonl, session_index.jsonl, config.toml, AGENTS.md, skills.

Sign it in yourself:

  CODEX_HOME=/home/me/.agentapi/accounts/codex/work codex login --device-auth

--device-auth signs in with a code on any device; `codex login` opens a browser on this machine.

agentapi account list
AGENT   ACCOUNT  SIGNED IN  LOGIN                       DIRECTORY
claude  default  yes        me@example.com (Example)    /home/me/.claude
codex   default  yes        me@example.com (plus)       /home/me/.codex
codex   work     yes        me@work.example.com (team)  /home/me/.agentapi/accounts/codex/work
```

- `add <claude|codex> [name]` 建立帳號的目錄，連結到帳號共用的部分，並印出讓它登入的指令。名稱
  可用英文字母、數字、`.`、`_` 和 `-`，開頭必須是字母或數字，最長 64 個字元；不指定時為 `account-<n>`。連結指向的歷史若還不在預設目錄中，會先在那裡建立。再執行
  一次 `add` 會連結預設目錄之後新增的部分，並保留帳號自己的檔案：agent 重新儲存共用檔案時
  （Claude Code 可能改寫 `settings.json`），會以帳號自己的副本取代連結，`add` 會列出這些檔案。
  刪掉它再執行 `add`，就會改回共用預設目錄的檔案。伺服器在以某個帳號啟動 agent 前，也會補上缺少
  的連結。聊天介面的 **Add account…**（`POST /accounts`）也用同樣的方式建立新帳號。
- `list [claude|codex]` 顯示每個帳號，以及它的憑證是否存在：憑證檔（`.credentials.json`、
  `auth.json`），或 macOS 上憑證存在鑰匙圈中的 Claude Code，則看 `.claude.json` 記錄的帳號。
  它不會檢查憑證是否仍然有效。**LOGIN** 是帳號登入的是誰，
  取自 `.claude.json` 或 `auth.json` 中的 ID token；使用 API key 時為 `-`。`--json` 以 JSON 依 agent 輸出帳號。
- `remove <claude|codex> <name>` 移除帳號的目錄，包括它的憑證。目錄中的連結會一起移除，但不會
  移除它們指向的共用紀錄和設定。agent 正使用這個帳號的伺服器，下次會以 `default` 啟動它。`default` 無法移除。

## `agentapi hub`

執行監看多個實例的 hub，或把這台主機上的 Tendyard 接到 hub；見[執行 hub](api.zh-TW.md#執行-hub) 和
[加入 hub](api.zh-TW.md#加入-hub)。

```bash
agentapi hub serve --token "$HUB_TOKEN" --instance-token "$AGENTAPI_TOKEN"
agentapi hub join http://hub.vpn:3290/hooks --code "$JOIN_CODE" --public-url 'http://{ip}:{port}'
agentapi hub status
agentapi hub rotate
agentapi hub leave
agentapi hub restore ~/.agentapi/hub/backups/hub-20261218T030000Z.db
```

`serve` 執行 hub：`--token`（或 `AGENTAPI_HUB_TOKEN`）是登入用的 token（改用 `--no-token` 則不需登入，
適合本身已在另一層登入後面的 hub，例如 Coder workspace app），`--instance-token`（或
`AGENTAPI_HUB_INSTANCE_TOKEN`，否則 `AGENTAPI_API_TOKEN`）會送給它們。`--state` 保存實例，
`--port` 和 `--bind` 設定監聽位置，`--allowed-hosts` 是瀏覽器可以用來開啟 hub 的名稱（不設定時任何名稱都可以），`--log-level`（或 `AGENTAPI_HUB_LOG_LEVEL`）設定要記錄多少。
[issue 派工](hub.zh-TW.md#issues)用到的是 `--dispatch-token`（或 `AGENTAPI_HUB_DISPATCH_TOKEN`）：
用戶端（GitHub workflow 的 runner）只能拿它呼叫 `POST /api/dispatch`。hub 把 GitHub App 存在 `--state`
旁的資料庫（預設的 `instances.json` 是 `hub.db`，`<name>.json` 是 `<name>.db`）；已棄用的
`--github-app-file` 只用來指出 5.17 之前的 hub 的檔案，還沒有資料庫的 hub 看到它就不啟動。`--allow-loopback-launchers`
讓 hub 可以呼叫 loopback 位址上的 launcher，也就是在 hub 這台主機上、以 `localhost` 加入的 launcher；
預設只呼叫其他主機位址上的 launcher。`--allow-loopback-instances`（或
`AGENTAPI_HUB_ALLOW_LOOPBACK_INSTANCES=1`）對 Tendyard 實例做同樣的事，例如 hub 這台主機上位於
`http://127.0.0.1:3284` 的實例；沒設時這種實例會顯示無法連線，而 link-local 位址上的實例 hub 一律不連
（見[實例位址](hub.zh-TW.md#instance-addresses)）。`--push-service-hosts` 在瀏覽器的推播服務之外，加上 hub 可以送出
[推播](hub.zh-TW.md#推播)的主機（主機名稱，或以 `.domain` 表示它的子網域）。
hub 啟動時和每隔 `--backup-interval`（預設 `24h`；`0` 表示關閉）會把資料庫快照到 `--backup-dir`
（預設是資料庫旁的 `backups`），保留最近 `--backup-keep-days` 天（7）和 `--backup-keep-weeks` 週（4）
各自最新的一份（見[儲存、備份與降版](hub.zh-TW.md#儲存備份與降版)）。

`restore <snapshot>` 在 hub 停止時，用快照取代 hub 的資料庫：有 hub 開著資料庫時、或快照來自較新的
hub 時會拒絕，並把被取代的資料庫留成 `hub.db.before-restore-<UTC 時間>`。`--state` 的意思和 `serve` 的一樣。

已淘汰的 `--secret`（或 `AGENTAPI_HUB_SECRET`）是 6.1 之前架設的 hub 的共用 secret，沒有自己金鑰的主機
用它簽章時 hub 仍然接受，直到設了 `--refuse-shared-secret`（或 `AGENTAPI_HUB_REFUSE_SHARED_SECRET=1`）
（見[讓主機改用自己的金鑰](hub.zh-TW.md#讓主機改用自己的金鑰)）。

`join` 把 hub 的 webhook 寫進 `~/.agentapi/config.yaml`，並套用到正在執行、已登記的 Tendyard。
`--code`（或 `AGENTAPI_HUB_JOIN_CODE`）是 hub 頁面上的加入碼，`join` 用它換取這台主機自己的金鑰，
事件就以這把金鑰簽章（已淘汰的 `--secret` 或 `AGENTAPI_HUB_SECRET` 則改用 hub 的共用 secret）。
`--events` 選擇事件（預設 `instance.*`，hub 只需要
這些，其餘都從摘要得知），`--public-url` 是 hub 連回它們的網址（`{ip}` 會跟著主機的位址走；
設定檔和 Tendyard 都保留 `{ip}`），
`--api-token`（或 `AGENTAPI_API_TOKEN`）會送給需要 token 的實例，`--config` 和 `--registry-dir`
可指定其他檔案；`status` 和 `leave` 也接受這三個旗標。`join` 會先送給 hub 一個有簽章的測試事件，
hub 沒收下就停止；hub 還沒啟動時，可以用 `--no-check` 略過。當下無法修改的 Tendyard，會在重新啟動時套用設定檔。`--allow-update` 會另外寫入
`allow-update: true`，Tendyard 重新啟動後，hub 就能[透過 API 更新它們](api.zh-TW.md#透過-api-更新)；`leave` 會保留這個設定。`rotate` 以舊金鑰簽章，替主機換一把新金鑰，舊的立刻失效，並像 `join` 一樣
套用；`status` 會說明主機是用自己的金鑰還是共用 secret 簽章。

## `agentapi stats`

```bash
agentapi stats serve --organization "Acme" --token "$STATS_TOKEN"
```

`serve` 執行組織的收集服務：接收有開啟回報的 hub 每天送來的數字，並顯示每個人怎麼使用 Tendyard。旗標、收集的內容和加入人員的方式，請見
[組織的使用統計](stats.zh-TW.md)。

## `agentapi mcp`

由 agent 啟動、走 stdin 和 stdout 的 MCP server，讓它在主機加入的 hub 上，查詢所有主機的 agent 做過什麼、哪個 agent 有某個 git repo：
`search_tasks`、`get_task` 和 `list_agents`（見[agent 可以查詢過去的任務](hub.zh-TW.md#讓-agent-查詢任務)）。它只能讀取，
沒有旗標；要先在 hub 設定打開 **Let agents look tasks up** 才會回應。

```bash
claude mcp add --scope user tendyard -- agentapi mcp
codex mcp add tendyard -- agentapi mcp
```

hub 的位址和主機的金鑰都從 `agentapi hub join` 寫入的 `~/.agentapi/config.yaml` 讀取；主機還沒加入 hub，或仍以共用
secret 簽章時，會說明原因並結束。agent 不會看到 hub 的 token。

## `agentapi host`

在已加入 hub 的主機上執行 [issue 派工](hub.zh-TW.md#issues)的 launcher：hub 每派一個 GitHub
issue 到這台主機，它就在該 issue 分支的 git worktree 裡啟動一個實例，之後再停掉。整套派工的
架設見 [examples/issue-dispatch](../examples/issue-dispatch/README.md)。

只有要接 issue 的主機才需要 launcher。光是 `agentapi hub join`，主機上的 Tendyard 就會回報給 hub，
在清單裡看得到、也能開啟。launcher 回報的是主機本身（能跑的 agent、repo、容量和 job），顯示在 Issues
的主機列，並讓 hub 能在這台主機上啟動 Tendyard；這些 Tendyard 和其他的一樣會回報。launcher 不需要另外
設定 hub，直接讀 `hub join` 寫入的設定，`join` 或 `rotate` 改了主機的金鑰時也會重新讀取。兩者分開，是因為 launcher 讓 hub 能在主機上啟動程式，加入 hub
則不會。

```bash
agentapi hub join http://hub.vpn:3290/hooks --code "$JOIN_CODE" --public-url 'http://{ip}:{port}'
agentapi host install --now
agentapi host status
```

| 指令 | 旗標 | 作用 |
| --- | --- | --- |
| `serve` | `--config`、`--log-level`（`info`）、`--no-usage-report` | 在前景執行 launcher；`--no-usage-report`（或 `AGENTAPI_HOST_NO_USAGE_REPORT=1`）讓它不回報這台主機的用量 |
| `status` | `--config` | 顯示 launcher、它的 hub、agent、repo 和 job |
| `install` | `--config`、`--now` | 寫入 `~/.config/systemd/user/agentapi-host.service`（執行 `agentapi host serve`）並啟用；`--now` 會一併啟動，已在執行就重新啟動。再執行一次會重寫 unit，例如程式搬了位置之後 |
| `uninstall` | | 停用、停止並移除這個 service；job 的 Tendyard 繼續執行，檔案也都保留 |

service 設了 `KillMode=process`：重新啟動或停止 launcher 時，job 的 Tendyard 繼續執行，由下一個
launcher 接手。`install` 需要 systemd user instance；登出後 user service 會停止時，`install` 會提醒你，
用 `sudo loginctl enable-linger <user>` 讓它們繼續執行。

沒有 systemd 的環境（容器，例如 Coder workspace）裡，`install` 會停在 `no systemd user instance`。
這時照這台主機啟動其他程式的方式，用你自己的身分執行 `agentapi host serve`，不要加 `sudo`
（launcher 讀的是你的 `~/.agentapi/config.yaml`，token 也存在你的 `~/.agentapi`）：

```bash
nohup agentapi host serve >~/.agentapi/host.log 2>&1 &
```

這樣只會維持到 workspace 停止。Coder workspace 可以寫進範本，每次啟動都會執行：

```hcl
resource "coder_script" "agentapi_host" {
  agent_id     = coder_agent.main.id
  display_name = "AgentAPI launcher"
  run_on_start = true
  script       = "nohup agentapi host serve >\"$HOME/.agentapi/host.log\" 2>&1 &"
}
```

launcher 讀 `agentapi hub join` 寫入的 `webhook-url` 和 `webhook-secret`，以及
`~/.agentapi/config.yaml` 的 `host` 區段（`--config` 可指定其他檔案，launcher 的檔案放在它旁邊）：

```yaml
host:
  port: 3291                    # launcher 的 API，hub 會呼叫它
  bind: ""                      # 所有介面；建議設成 VPN 位址
  public-url: http://{ip}:3291  # hub 連回 launcher 的網址
  workdir: ~/work               # clone 和 worktree 的位置
  scan: [~/work, ~/src]         # 找既有 repo 的目錄（深度 2）
  ports: 4100-4199              # job 的實例用的 port
  max-jobs: 4
  agents: [claude, codex]       # 預設為已安裝的（claude、codex、pi、agy）
  agent: claude                 # 派工沒指定 agent 時用的 agent
  clone: true                   # 沒有的 repo 是否自動 clone
  usage-report: true            # 向 hub 回報這台主機的用量
```

launcher 每五分鐘讀一次主機上 Claude Code、Codex 和 Pi 的工作階段紀錄檔，涵蓋每個 agent 自己的目錄和
每個[帳號](#agentapi-account)的目錄，並向 hub 回報每個工作目錄的工作階段花了多少，包括在 Tendyard 之外
執行的，讓 hub 的[趨勢](hub.zh-TW.md#趨勢)和 **By machine** 算到整台主機。它只送數字和目錄名稱。
`usage-report: false`、`--no-usage-report` 或 `AGENTAPI_HOST_NO_USAGE_REPORT=1` 會關掉它。

| 檔案 | 內容 |
| --- | --- |
| `~/.agentapi/host.token` | hub 呼叫 launcher 用的 token，第一次啟動時產生。hub 會把主機名稱綁定到它：換了 token 的 launcher（檔案被刪、主機重灌）要等 hub 移除這台主機後才能加入：在 hub 的 Issues 按主機的 **×**，或呼叫 `DELETE /api/hosts/{name}`（見[疑難排解](hub.zh-TW.md#疑難排解)） |
| `~/.agentapi/instance.token` | 這台主機所有 job 的 Tendyard 的 API token，第一次啟動時產生。launcher 的事件會把它交給 hub，hub 只送給這台主機的 job，所以每台主機各有一組，不必等於 hub 的 `--instance-token` |
| `~/.agentapi/host.sock` | job 的 `git` 和 `gh` 向 launcher 拿 GitHub token 的地方 |
| `~/.agentapi/jobs.json`、`~/.agentapi/jobs/` | job 清單，以及各 job 的狀態資料庫、log 和 `gh` shim |

<a id="資源用量"></a>

## 資源量測分開呈現 server 額外負擔與 agent 用量

量測中，Tendyard 的 Go 行程占 31–34 MiB，agent 閒置時使用不到單一 CPU 核心的 0.1%。
大部分的記憶體用量來自 agent CLI，約 120–285 MiB。

以下數字是 2026-11-13 量測的：AgentAPI v5.0.0（執行檔 33 MiB）、Claude Code 2.1.302、
codex-cli 0.167.0 和 Pi 1.3.0，在 Linux、4 核心的 Intel Xeon Silver 4210（2.2 GHz）上執行，
並連著一個聊天介面（一個 SSE 用戶端）。每個 agent 跑三個簡短的回合：回覆約 200 個單字、不使用工具。
記憶體是常駐記憶體（RSS）；閒置時的 CPU 是一分鐘內單一核心的使用比例，回合則是整個回合用掉的
CPU 秒數，agent 的所有行程合計。

| Agent | Tendyard 記憶體 | Tendyard CPU（閒置） | Tendyard 每回合 CPU | Agent 記憶體 | Agent 每回合 CPU |
| --- | --- | --- | --- | --- | --- |
| Claude Code | 31 MiB | 0.08% | 0.06–0.08 秒 | 230–285 MiB | 0.5–1.2 秒 |
| Codex | 34 MiB | 0.07% | 0.09–0.13 秒 | 190–265 MiB | 0.3–0.8 秒 |
| Pi | 31–32 MiB | 0.05% | 0.11–0.13 秒 | 120–130 MiB | 0.2–0.3 秒 |
| `native-demo`（沒有 agent 行程） | 31 MiB | 0.05% | 0.01–0.02 秒 | | |

- agent 自己的記憶體會在工作階段中變動：Claude Code 從閒置時的 230 MiB 在幾個回合中增加到
  265–285 MiB；Codex 在第一個回合增加到 265 MiB，之後釋放了約 70 MiB。
- Tendyard 的程式碼（記憶體中約 17 MiB）由同一個執行檔啟動的實例共用：同時執行四個時，
  每個約占 17–21 MiB（PSS）。
- 和 v0.24.0 的同樣量測（2026-10-18，執行檔 29.5 MiB）相比，Tendyard 多用約 4 MiB（當時 27–30 MiB），
  CPU 不變；agent 本身的數字變化不大。
- 沒有計入：agent 啟動的 MCP 伺服器、它執行的指令、shell 終端機（開啟時有一個 shell）以及
  瀏覽器分頁。

長對話在狀態資料庫裡每個任務大約增加 100 KB。2026-11-10 在同一台機器上，用 `native-demo` 從
`--state-db` 還原每個任務 100 KB 的對話。AgentAPI 4.2.0 會把整段對話放在記憶體，4.3.0 起只放最近
100 個任務（[長對話](api.zh-TW.md#長對話)）：

| 任務數 | 狀態資料庫 | 記憶體，4.2.0 | 記憶體，4.3.0 | 第一次 `/events?sync=1` 重播，4.2.0 | 4.3.0 |
| --- | --- | --- | --- | --- | --- |
| 0 | | 38 MiB | 34 MiB | 0.6 KB | 0.6 KB |
| 250 | 26 MB | 71–86 MiB | 49–52 MiB | 11 MB | 0.9 MB |
| 1,000 | 105 MB | 193–245 MiB | 55 MiB | 44 MB | 0.9 MB |

剩下會增加的記憶體來自訊息和任務，每個任務幾 KB。訊息會完整留在記憶體裡，很長的提示詞也全部
算在內：2026-11-13 量測一段 1,000 個任務、內容幾乎都是 90 KB 提示詞的對話（狀態資料庫 97 MB），
AgentAPI 5.0.0 用了 148 MiB（250 個任務時 67 MiB），而第一次重播只有最近 20 個任務，維持在 1.8 MB。

規劃主機時，每個工作階段請預留約 35 MiB 給 Tendyard，再加上 agent 本身（Claude Code 或 Codex
約 350 MiB，Pi 約 150 MiB），以及它的 MCP 伺服器和指令所需的資源。

要重新量測，執行 `bun scripts/measure-resources.mjs`（僅限 Linux），它會用隔離的 Tendyard 量測：
預設只量 `native-demo`；`--agents claude,codex,pi` 指定的 agent 也會量（它們的回合會用到你的帳號）；
加上 `--long 0,250,1000` 會量長對話。結果會印成上面這些表格。
