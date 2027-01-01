# 安全性

[English](security.md) | 繁體中文

在其他人連得到連接埠之前，先保護 Tendyard：能存取 API 的人就能使用 agent 的操作能力，
而系統沒有個別使用者或角色。

- **限制連線：**選擇監聽位址或網路邊界，只讓受信任用戶端連入。
- **要求憑證：**開放存取前啟用 API token；驗證功能預設關閉。
- **約束瀏覽器存取：**允許的主機與來源會檢查瀏覽器請求，不能取代網路存取控制。
- **確認操作範圍：**API 存取權包含交辦工作、使用終端機與讀取工作目錄中的檔案。

伺服器預設在所有網路介面監聽，接受 `Host` 標頭為 `localhost` 或 IP 位址的請求。
主機檢查能防止網頁透過 DNS rebinding 呼叫它，但網路程式可以送出任何 `Host` 標頭。
沒有 token、又監聽其他主機連得到的位址時，Tendyard 會在啟動時記錄警告。

<a id="監聽位址"></a>

## 監聽位址決定哪些網路介面接受連線

伺服器預設監聽所有網路介面。用 `--bind`（或 `AGENTAPI_BIND`）可以只監聽一個位址，
例如只監聽 loopback，讓網路上的其他主機無法連線。它接受不含連接埠的 IP 位址或主機
名稱；連接埠仍由 `--port` 指定。

```bash
agentapi server --bind 127.0.0.1 -- claude
agentapi server --bind ::1 -- claude          # IPv6 本機回送位址
AGENTAPI_BIND=127.0.0.1 agentapi server -- claude
```

`--bind` 決定誰能連線；下方的 `--allowed-hosts` 決定連得上的請求可以使用哪些
`Host` 標頭。

<a id="api-token-驗證"></a>

## API token 把存取權限縮小到持有它的用戶端

所有 API 端點都可以用 Bearer token 保護。為了向下相容，驗證功能**預設為停用**。

```bash
# 自動產生隨機 token（啟動時輸出至標準錯誤）
agentapi server --api-token -- claude

# 使用指定的 token
agentapi server --api-token=my-secret -- claude

# 透過環境變數設定
AGENTAPI_API_TOKEN=my-secret agentapi server -- claude
```

自動產生的 token 在原地重新啟動（SIGUSR2、`POST /update`、`agentapi restart`）後仍然相同，
用戶端不必重新登入；重新執行 `agentapi server` 才會產生新的 token。

啟用後，每個 API 請求都必須帶上 `Authorization: Bearer <token>` 或聊天介面的
session cookie。靜態檔案路由（`/`、`/chat/*`）不受限制，讓瀏覽器不需要 token 也能
開啟聊天介面。token 以固定時間（constant time）比對。

瀏覽器無法替事件串流或圖片加上 `Authorization` 標頭，所以聊天介面會用 token 換一個
cookie 來登入：

- 開啟 `http://localhost:3284/chat/embed#token=<token>`。自動產生 token 時，伺服器
  啟動時會印出這個連結。token 放在 URL 的 fragment 中，瀏覽器不會把它送到伺服器、
  proxy 或存取紀錄；頁面換到 cookie 後就會把它從網址列移除。連結指向沒有設定
  `--api-token` 的伺服器時，會直接開啟聊天介面。
- 或直接開啟聊天介面：伺服器回應 401 時，介面會請你輸入 token。對話框會顯示是哪一台
  伺服器在要求、在它不是頁面本身的 origin 時提出警告，瀏覽器沒有保留 session cookie 時
  也會說明。按下 Cancel 之後，**Reconnect now** 會再詢問一次。

帶著 `Authorization: Bearer <token>` 呼叫 `POST /auth/session` 會設定 cookie
（`agentapi_session_<hash>`，HttpOnly、SameSite=Strict、`Path=/`，透過 HTTPS 或經由送出
`X-Forwarded-Proto: https` 的 proxy 連線時加上 Secure）。cookie 裡存的是 token 的
HMAC 而不是 token 本身，所以更換 token 會讓所有瀏覽器登出。cookie 名稱也由 token 而來，所以
同一台主機上使用不同 token 的伺服器，各自維持獨立的登入狀態。`DELETE /auth/session` 登出，
`GET /auth/session`（不需要憑證）回報 `auth_required` 與 `authenticated`。cookie 是
SameSite=Strict，其他網站的頁面無法帶著它發出請求。從其他 origin 提供的聊天介面（例如在
3000 連接埠執行的 `bun run dev`）需要把該 origin 加進 `--allowed-origins`；
`--allowed-origins '*'` 不允許帶 cookie 的請求。不同的連接埠不算不同的網站，而預設允許的來源
包含給聊天介面開發用的 `http://localhost:3000` 和 `http://localhost:3001`：在共用的主機上，
請把 `--allowed-origins` 設成你實際使用的來源，讓已登入瀏覽器的 cookie 只對它們有效。

<a id="允許的主機"></a>

## 允許的主機清單會拒絕未認可的 Host 標頭

伺服器預設只接受 `Host` 標頭為 `localhost`、`127.0.0.1`、`[::1]` 或其他任何 IP 位址的請求：DNS rebinding 需要攻擊者網頁控制的名稱，所以位址（內網、VPN 或 DHCP 會換的位址）不必列出。要用名稱開啟 Tendyard，請設定 `AGENTAPI_ALLOWED_HOSTS` 環境變數或 `--allowed-hosts` 旗標。不接受 `192.168.9.0/24` 這種網段。主機只能填主機名稱（不含連接埠）；伺服器授權時會忽略請求中的連接埠。這只檢查 `Host` 標頭；若要讓伺服器完全不對網路開放，請再用 `--bind 127.0.0.1` 只監聽 loopback（見[監聽位址決定哪些網路介面接受連線](#監聽位址)）。

要允許來自任何主機的請求，請用 `*` 作為允許的主機。

```bash
agentapi server --allowed-hosts '*' -- claude
```

要允許特定主機，請使用：

```bash
agentapi server --allowed-hosts 'example.com' -- claude
```

指定多個主機時，`--allowed-hosts` 旗標以逗號分隔，`AGENTAPI_ALLOWED_HOSTS` 環境變數以空白分隔。

```bash
agentapi server --allowed-hosts 'example.com,example.org' -- claude
# 或
AGENTAPI_ALLOWED_HOSTS='example.com example.org' agentapi server -- claude
```

<a id="允許的來源"></a>

## 允許的來源清單控制瀏覽器跨來源存取

伺服器預設允許來自 `http://localhost:3284`、`http://localhost:3000` 和 `http://localhost:3001` 的 CORS 請求。要更改哪些來源可以發出跨來源請求，請設定 `AGENTAPI_ALLOWED_ORIGINS` 環境變數或 `--allowed-origins` 旗標。

要允許來自任何來源的請求，請用 `*` 作為允許的來源：

```bash
agentapi server --allowed-origins '*' -- claude
```

要允許特定來源，請使用：

```bash
agentapi server --allowed-origins 'https://example.com' -- claude
```

指定多個來源時，`--allowed-origins` 旗標以逗號分隔，`AGENTAPI_ALLOWED_ORIGINS` 環境變數以空白分隔。來源必須包含通訊協定（`http://` 或 `https://`），也可以使用萬用字元（例如 `https://*.example.com`）：

```bash
agentapi server --allowed-origins 'https://example.com,http://localhost:3000' -- claude
# 或
AGENTAPI_ALLOWED_ORIGINS='https://example.com http://localhost:3000' agentapi server -- claude
```

除非來源列在清單上，伺服器會拒絕其他來源的網頁送出改動狀態的請求，也就是 GET、HEAD、OPTIONS
以外的方法，以及終端機這類 WebSocket 升級請求。單靠 CORS 只能擋住網頁讀取回應；瀏覽器送出表單
或 `no-cors` 模式的 `fetch` 時，不需要先做 preflight。因此伺服器還會檢查 `Sec-Fetch-Site` 和 `Origin` 標頭。
若沒有這項檢查，也沒有 `--api-token`，你開過的網站就可能替 agent 送任務，或在終端機裡打字。
`*` 讓每個網頁都能讀取回應，但不允許這類改動；需要改動的來源要明確列出。
瀏覽器以外的用戶端（curl、SDK、hub）不受這項來源檢查影響。

## 內容安全政策限制聊天介面和 hub 頁面能執行的內容

聊天介面和 hub 的頁面都會帶上 `Content-Security-Policy` 標頭。頁面只執行自己的腳本：建置產生的行內
腳本（各自以 SHA-256 雜湊值放行，Tendyard 啟動時從它提供的頁面算出，已填入 `--chat-base-path`），
以及它提供的腳本檔。用其他方式混進頁面的腳本（例如訊息算繪的漏洞）不會執行，外掛也不會。頁面只能連到
自己的來源（API、事件串流和終端機的 WebSocket），而且只有 hub 的頁面、同一來源的聊天介面，或
`--allowed-origins` 列出的來源可以用 frame 嵌入它（`frame-ancestors`；Coder 的 Tasks 頁面就是這樣嵌入
聊天介面）。圖片仍然可以從任何 `https:` 或 `http:` 位址載入，所以訊息 Markdown 裡的圖片照常顯示。

檔案檢視器的 HTML 預覽在自己的頁面 `preview-frame.html` 裡執行，它的政策把預覽放進沒有來源的沙箱：
預覽頁面的腳本、樣式和資源照常執行和載入（也可以來自其他主機），但不能 fetch、建立連線或送出表單。
從其他主機載入圖片或腳本，仍然會把一個網址送到那台主機。

某個 Tendyard 提供的聊天介面無法連到其他來源的 API（`?url=` 指向其他來源）；需要時請用開發伺服器
（`bun run dev`，它不送出政策）。

<a id="api-用戶端能做什麼"></a>

## 通過驗證的用戶端可以使用 agent 的操作能力

- 讓 agent 執行它能執行的任何事。除非命令列指定了其他模式，或 Claude Code 或 Antigravity CLI
  在沙箱外以 root 執行（此時以 ask 啟動），agent 預設以 bypass 權限模式啟動，工具直接執行、
  不詢問。Antigravity CLI 若因它自己的設定以 `accept-edits` 模式啟動，只會核准工作目錄內的編輯。
  Claude Code 會加上 `--allow-dangerously-skip-permissions`（在沙箱外以 root 執行時除外），
  所以用戶端可以把任何工作階段切換到 bypass。除非命令列指定了政策，Codex 的預設值會覆蓋
  `~/.codex/config.toml` 裡的政策。
- 在[終端機](agents.zh-TW.md#終端機)裡執行指令（預設開啟；`--terminal=false` 可以關閉）。
- 透過檔案檢視器的端點讀取 agent 工作目錄中的檔案，也能以絕對路徑讀取主機暫存目錄（`/tmp`、
  `$TMPDIR`）裡 Tendyard 的使用者讀得到的任何檔案，其他程式的檔案也包括在內；其他路徑（包括透過
  symlink）一律拒絕，diff 也只會讀取 git 儲存庫。HTML 預覽的腳本在沙箱中執行，無法存取聊天介面或
  API。`GET /files/pdf` 只送出開頭是 PDF 格式、最大 50 MiB 的檔案，以 `application/pdf` 放在什麼都
  不能執行的沙箱裡；聊天介面用 pdf.js 繪製。`GET /files/find` 會列出工作目錄底下路徑結尾相符的檔案路徑。
- 從 agent 自己的紀錄（`~/.claude`、`~/.codex`、`~/.pi`）讀取它在工作目錄中先前工作階段的對話、
  sub agent 的步驟和花費，並開啟其中任何一個工作階段。
- 在這台主機上設定好的[帳號](agents.zh-TW.md#帳號)之間切換 agent，以及新增帳號（`POST /accounts`；
  見下文）。用戶端不能讓帳號登入或移除帳號，也無法透過 API 讀到它的憑證：每個帳號把憑證放在自己的目錄中，Tendyard 只檢查憑證在不在
  （終端機則讀得到你的使用者能讀的任何檔案）。帳號之間
  共用工作階段紀錄和設定，所以能讀取一個帳號工作階段的人，也能讀取所有帳號的。
- 上傳最大 100 MB 的檔案；只有圖片會回傳。
- 修改 webhook，以及重新啟動 agent。webhook 可以把對話（`message.created`、
  `tool.completed`）送到任何網址；`GET /webhook` 不會回傳它的 secret。它不會改變
  [模型供應商](providers.zh-TW.md)從哪裡來：那是實例啟動時的 hub，或 `agentapi hub join` 寫進設定檔的 hub。
- 開啟 `--allow-update` 時，把 Tendyard [更新](api.zh-TW.md#透過-api-更新)到最新正式發行版並重新啟動，
  也能以 agent CLI 自己的更新指令[更新 agent 的 CLI](api.zh-TW.md#更新-agent-cli)。用戶端無法指定版本或來源。
- 列出 agent 所在 git 儲存庫中尚未 commit 的變更，並讓 agent 的 CLI 據此擬 commit 訊息或
  pull request 說明（`GET /git/changes`、`POST /git/draft`；見下文）。

只要有其他人連得到伺服器，就請使用 `--api-token`，並搭配 `--bind` 或反向代理。

### 新增帳號只會建立一個目錄

`POST /accounts` 只接受一個名稱。名稱只能用英文字母、數字、`.`、`_` 和 `-`，開頭必須是字母或數字，
最長 64 個字元，所以一定是 `~/.agentapi/accounts/<agent>/` 底下的一個目錄（`..`、`/` 和開頭的 `.`
都會回傳 400）。只有那個位置什麼都沒有時才會建立目錄（連結也算有東西，否則回傳 409），權限為
0700；目錄裡是指向 agent 自己目錄的連結，Claude Code 另外會複製一份 `.claude.json` 中的 MCP 伺服器
和專案信任設定，絕不包含憑證。Tendyard 從不執行登入：使用者自己在聊天介面的終端機或其他地方執行它
回傳的指令。這個端點和其他端點一樣需要 API token，hub 的 proxy 也像轉送實例的其他 API 一樣轉送它。

### 擬稿會執行 agent 的 CLI

`POST /git/draft` 會在工作目錄中以新程序啟動 agent 的 CLI，一次一個，最多 90 秒：
`claude -p --no-session-persistence --model sonnet --tools ""
--strict-mcp-config --settings '{"disableAllHooks":true}'`，或 `codex exec --ephemeral --sandbox
read-only`。它拿到的是 agent 的環境，不含 Tendyard 的 token 和 secret；不儲存工作階段，也不碰正在執行
的那一個。它用的是 CLI 自己的登入和供應商，不是工作階段所用的[帳號](agents.zh-TW.md#帳號)或
[模型供應商](providers.zh-TW.md)，所以即使工作階段用的是 gateway，patch 仍會送到 CLI 本身設定的地方。prompt 包含分支名稱、commit 標題、檔名、儲存庫的
pull request 範本和 patch（截到 200,000 位元組），並告訴模型這些都是不可信的內容，不是指示。
Claude Code 執行時沒有任何工具，patch 裡的文字沒辦法讓它執行東西；Codex 則在它的唯讀沙箱中
執行。回答只會回到用戶端；用戶端可以把它當成一般訊息送給 agent，Tendyard 本身不會 commit 或
push。只有 Claude Code 和 Codex 能擬稿（Pi 和 Antigravity CLI 回應 501）；`native-demo` 不執行
任何東西，回傳固定的草稿。

讀取變更時不會執行儲存庫設定的任何程式，即使 agent 能寫入它的 `.git/config` 和
`.gitattributes`：git 只讀取物件、ref 和 index（不跑 clean 或 smudge filter、textconv、external
diff、fsmonitor、hook、簽章檢查或 lazy fetch），工作樹由 Tendyard 自己比對，patch 則是在儲存庫
之外的副本上產生，不套用使用者的任何 git 設定。

<a id="hub"></a>

## hub 限制 token 送往哪裡、誰能保持登入

[hub](hub.zh-TW.md) 會帶著實例的 token，連到 Tendyard 實例簽章事件寫明的網址，或已登入的使用者
手動加入的網址。所以 hub 只連 http 或 https、不含帳號密碼、查詢字串或片段的網址，不跟隨實例的重新導向，
每次請求前和每次連線都檢查位址：絕不連到雲端 metadata `169.254.169.254` 這類 link-local 位址、
`0.0.0.0`，也不連自己這台主機的 loopback，除非以 `--allow-loopback-instances` 執行（見
[實例位址](hub.zh-TW.md#instance-addresses)）。內網和 VPN 位址仍然允許，所以 hub 和它網路上的主機
之間，界線依然是各主機的金鑰（見[Token 讓受信任主機共用存取權](hub.zh-TW.md#token-讓受信任主機共用存取權)）。

每台主機用自己的金鑰為它的事件、供應商同步和用量回報簽章，金鑰由 `agentapi hub join`
以 hub 頁面上的加入碼取得，或由 hub 從設定頁發給它，不會在網路上傳送。hub 只接受以請求所聲稱主機的金鑰簽章的請求，所以一台主機
不能新增、搬動或停止別台的實例，不能冒充別台回報用量，也打不開替別台加密的供應商。金鑰仍然是那台
主機上任何 agent 都讀得到的檔案：可能外洩時，到 hub 設定的[主機](hub.zh-TW.md#主機)撤銷它；讓 agent
以獨立的使用者或在沙箱裡執行，就拿不到它。6.1 之前架設的 hub 也會接受沒有金鑰的主機用共用的
`--secret`，直到以 `--refuse-shared-secret` 執行（見[讓主機改用自己的金鑰](hub.zh-TW.md#讓主機改用自己的金鑰)）。

金鑰為網路上傳送的內容簽章，也加密 hub 回應裡的機密：供應商的金鑰和登入憑證。其餘內容不加密。走一般 HTTP 時，能監聽網路的人讀得到對話，也讀得到 hub
送出的實例 API token，並能拿來使用。請把 hub 和主機放在你信任的網路或 VPN 裡。

hub 也可以把 Claude Code 和 Codex 的[登入憑證](hub.zh-TW.md#登入憑證)交給主機。它只回應你選取的主機以自己的金鑰簽章的
請求，共用密鑰一律不行，並以那把金鑰加密。這種 token 在到期或你到該服務撤銷之前，都能代表你的帳號；它放在使用它的
agent 的環境變數裡，所以那個 agent，以及提示讓它執行的任何指令，都讀得到它。hub 把 token 存在資料庫，也就包含在快照裡，
只有它的使用者讀得到。

用量回報程式（[`agentapi host`](hub.zh-TW.md#agentapi-host)）會用主機自己的金鑰簽章，向 hub 回報這台主機的用量：
每個有工作階段紀錄檔的 agent 和工作目錄，最近 48 小時每小時依模型供應商和模型分開的費用和 token、最近
24 小時和 7 天的數字，以及更早每一天的數字（只送一次），再加上 agent 和目錄名稱，不含路徑。它也會讀在
Tendyard 之外執行的工作階段紀錄檔，但不送任何提示、標題、檔案或路徑。hub 會拒絕它記在其他主機下的 scope、
用共用密鑰簽章的回報，以及已收過的回報副本。`--no-usage-report` 會關掉回報。用量回報程式不監聽任何 port，
hub 也無法透過它啟動任何程式。

hub 的 GitHub App 在你安裝的 repo 上可以讀寫 issue、讀取 metadata。它的私鑰留在 hub 的資料庫，token 也只留在 hub：
任何主機和 agent 都拿不到。hub 只會把已登入使用者送出的 issue 或留言寫到 GitHub。7.0 之前連接的 App 拿到的權限較多；
hub 要求的 token 只含上述權限，你也[可以到 GitHub 調低](setup.zh-TW.md#github-app)。公開 repo 上任何人都能寫 issue，
所以內容可能帶有 prompt injection。[把 issue 交給 agent](hub.zh-TW.md#issues) 時，內容會先放進輸入框：送出前請先讀過。

頁面和實例會為 hub 記錄[使用情形](hub.zh-TW.md#使用情形)：哪些功能有人用、使用者在哪裡卡住，以固定事件清單的計數表示。
瀏覽器只會把事件名稱和幾個小值送到自己的伺服器（手機或桌機、是否在 hub 的框架裡、結果、事件自己清單裡的變體和錯誤代碼、
agent 類型），每 30 秒和頁面關閉時送一次；沒有使用者、瀏覽器或裝置的 ID，也沒有任何文字。每個實例依日期計數，
加上它看到的 agent 狀況（請求等待時間、用量上限停止、失敗的回合、重新啟動、更新失敗），每 5 分鐘用主機的金鑰簽章，
像其他事件一樣送到它的 hub；沒有 hub 就什麼都不保留。hub 和實例會拒絕清單以外的事件、屬性或值，hub 也會拒絕
其他主機的實例送來的計數。hub 保留 90 天，除非你開啟向組織回報（見下段），否則不會送到其他地方；在 hub 的設定裡可以關閉。

hub 唯一會把你的使用情況送給別人的，是向組織的[收集服務](stats.zh-TW.md)回報，而且要你先在 hub 設定貼上連結、看過回報內容並開啟。
回報是以組織給你的名字記錄的[每日計數](stats.zh-TW.md#hub-回報的內容)，沒有可以放文字的欄位；有其他欄位的回報，收集服務會整份拒絕，兩端也都會丟掉不在清單上的
名稱。hub 把連結裡的金鑰存在資料庫，只送到收集服務的位址：不跟隨重新導向，也不連 link-local 位址。收集服務只保存金鑰的雜湊，也連不到 hub。
個人的金鑰只能回報、查詢是誰的、清除自己回報過的數字；收集服務的 token 看得到所有人的數字，只能交給事先告知過大家的人。沒有
HTTPS 或 VPN 時，路上的其他人讀得到這兩者。

[任務卡片](hub.zh-TW.md#任務)和使用情形不同，存的是文字：每個實例會把每個任務裡你的訊息開頭和 agent 的最後一則回覆，
連同錯誤、工作階段、花費和目錄，用主機的金鑰簽章後送到它的 hub。這個功能預設開啟。hub 把它們存在資料庫和備份裡，
直到你刪除卡片；登入的人都看得到，hub 會拒絕其他主機的實例送來的卡片，也不會送到其他地方。訊息或回覆裡如果有機密，
卡片裡也會有：請刪除那張卡片，或在 hub 的設定裡關閉這個功能。

每個實例也會告訴 hub，工作目錄所在和往下三層以內有哪些 [git repo](hub.zh-TW.md#git-repo)：origin 的擁有者、名稱和主機
名稱、路徑、分支，以及最近使用的時間。它只讀 git 自己的檔案，不執行 git，不會送出檔案內容或網址裡的帳號密碼，簽章和其他
事件一樣。登入 hub 的人都看得到，你允許查詢任務的 agent 也看得到，所以那時每台主機都能讀到私有 repo 的名稱。
`--report-git-repos=false` 可以關閉。

agent 要透過 `agentapi mcp` [查詢這些卡片](hub.zh-TW.md#讓-agent-查詢任務)，必須先由你在 hub 的設定裡開啟。這個功能預設關閉，
因為它會擴大能讀到卡片的範圍：開啟後，能讀到任何一台已加入主機金鑰的程序，都能讀到所有主機上的對話內容。hub 只回應
以主機自己的金鑰簽章的查詢，不接受共用 secret；撤銷金鑰或關掉開關就立刻失效。查詢不會變更任何東西，也不會回傳實例的位址或
token。查到的是使用者和其他 agent 寫的文字，所以卡片可能把一台主機上的提示注入帶給另一台的 agent；server 會標明這些是
資料，能降低風險，但無法完全排除。已加入的主機上有你不信任的工作時，請不要開啟。

hub 的登入也有自己的限制。同一個位址 10 分鐘內送錯 10 次 token（登入或 bearer token 都算），hub 就會拒絕那個位址（429），連正確的 token 也一樣，直到
最早的一次滿 10 分鐘；只有登入成功會清掉計數；在反向代理後面時，所有瀏覽器共用代理的位址。hub 設定裡的
**Sign out everywhere…** 會結束所有瀏覽器的 session，不必更換 token（見
[登出所有瀏覽器](hub.zh-TW.md#sign-out-everywhere)）；以 bearer token 帶 hub token 仍然有效。

## hub 的資料庫和它的備份含有機密

hub 的資料庫 `~/.agentapi/hub/hub.db` 保存手動加入的實例的 token、GitHub App 的私鑰、
模型供應商的 API 金鑰和推播金鑰（見[檔案](hub.zh-TW.md#檔案)），以及 agent 訂閱帳號的電子郵件地址
（見[用量上限](hub.zh-TW.md#用量上限)）和[任務卡片](hub.zh-TW.md#任務)裡的訊息與回覆，hub 只顯示給已登入的瀏覽器，從不寫進記錄。hub 建立它時權限是 0600、目錄是 0700。
`~/.agentapi/hub/backups/` 裡每天的快照含有相同的機密，所以 hub 也以 0600 寫入，並以 0700 建立目錄；
已經存在的 `--backup-dir` 會維持原本的權限（見[儲存、備份與降版](hub.zh-TW.md#儲存備份與降版)）。
還原時被取代的資料庫 `hub.db.before-restore-<UTC 時間>` 同樣是 0600。請像對待 hub secret 一樣對待這些
檔案的副本：存到別台機器時要加密，舊的要刪掉。拿到快照的人，在你更換那些金鑰之前，可以用裡面的 token
連到實例、呼叫供應商，並以 GitHub App 的身分操作。
