# hub

[English](hub.md) | [繁體中文](hub.zh-TW.md)

hub 把跨主機的 agent 監看、請求回覆與 GitHub issue 派工集中到同一個工作介面。
使用同一個執行檔的 `agentapi hub serve` 即可啟動。

- **連接主機：**每台工作主機加入一次，讓實例向 hub 回報。
- **監看工作：**清單顯示每個 agent 的狀態，需要你處理的排最前面；Usage 頁顯示用量上限、花費和工作時間。
- **就地處理：**收件匣集中所有主機上等你的事，可以直接回覆；輸入框可以把新任務交給閒置的 agent，依專案或 git repo 找到它。
- **介入處理：**從桌面或手機開啟實例的聊天介面，傳送訊息或回答請求。
- **交辦 issue：**Launcher 在工作主機啟動 issue job，Issues 頁追蹤進度。

![hub：所有實例、需要你處理的排最前面，以及在聊天介面中開啟的一個](screenshots/hub-desktop.png)

[HTTP API 說明](api.zh-TW.md#執行-hub)裡有精簡版。

## 目錄

- [hub 透過事件發現實例，再讀取各自的摘要](#運作方式)
- [先設定憑證與啟動 hub，再讓工作主機加入](#架設)
- [工作介面整合監看、人工處理與 issue 派工](#使用-hub)
- [Token 讓受信任主機共用存取權](#token-與安全性)
- [先依錯誤現象找原因，再調整設定](#疑難排解)
- [參考](#參考)
- [hub 的能力受實例連線與共用權限限制](#限制)

<a id="運作方式"></a>

## hub 透過事件發現實例，再讀取各自的摘要

```text
 手機／桌面瀏覽器 ──HTTPS──▶ hub（agentapi hub serve，放在常開的主機上）
                               ▲ 有簽章的 webhook 事件    │ 摘要串流和聊天介面，
                               │ （instance.*）           ▼ 帶著各實例的 token
          ┌────────────────────┴───────────┬────────────────────────────────┐
   workspace A 上的 Tendyard      workspace B 上的 Tendyard       你筆電上的 Tendyard
```

hub 和各個 Tendyard 透過你掌控的網路互連，例如你自己的 VPN。hub 完全不必放上公開網路。

1. Tendyard 用 webhook 加入。`agentapi hub join` 把 hub 的位址和這台主機自己的金鑰寫進
   `~/.agentapi/config.yaml`，這個使用者的每個 `agentapi server` 啟動時都會讀取。之後每個
   Tendyard 都送出有簽章的 `instance.started`、`instance.heartbeat`（每分鐘一次）和
   `instance.stopped`，hub 據此新增、更新或停止實例（手動加入的實例不會因 `instance.stopped`
   停止，hub 會持續嘗試連線）。hub 連不到、又錯過三次 heartbeat 的實例，例如 workspace 被強制
   關掉的，視為已停止；在它下一次送 heartbeat 之前，hub 不再嘗試連線。這些事件只用來新增實例、告訴
   hub 它在哪裡；每個實例在做什麼，以它的摘要為準。事件寫了另一個網址時，只有 hub 確定舊網址
   已經失效，才會改用新網址：在舊網址連線失敗超過 10 秒的寬限（Unreachable，或錯過 heartbeat 而視為
   已停止），或那裡回應的是另一個實例。hub 已連上或還在連線中（hub 剛重新啟動，或串流斷線
   未滿 10 秒）時一律不改，手動加入的實例也一律不改。因 `instance.stopped` 而停止的實例，hub 會先
   回舊網址試一次。主機換了位址的 Tendyard（`--public-url` 裡用 `{ip}`），會在舊位址變成
   Unreachable 後的第一次 heartbeat 搬到新位址，大約兩分鐘內（見[疑難排解](#疑難排解)）。實例檔案會記下
   hub 最後一次讀到每個實例摘要的網址，hub 重新啟動後先從那裡追蹤。
2. hub 追蹤每個實例的摘要（`GET /events?only=summary`），以它為實例狀況的依據：狀態、在等什麼、
   標題、最新任務、佇列和用量限制。每個實例一條連線；斷線時 1 秒後重連，之後間隔逐次拉長，最多
   30 秒。串流 45 秒沒有任何動靜就視為斷線。連線失敗的前 10 秒，實例仍顯示為連線中（剛啟動的實例
   送出第一個事件時，可能還沒開始接受連線）；超過 10 秒才算連不到。摘要會寫明回應的是哪個
   Tendyard：若是別的 Tendyard（位址換到了另一台主機），實例立刻顯示為連不到，hub 也不會把這個
   實例的請求轉給它。
3. 瀏覽器用 hub token 登入，從一條串流取得所有實例和每次變更。
4. 開啟實例時，聊天介面透過 hub 載入（`/i/<id>/…`）。hub 轉送每個請求時，用實例的 API token 取代
   瀏覽器的憑證。

<a id="架設"></a>

## 先設定憑證與啟動 hub，再讓工作主機加入

這一節設定監看。[架設 Tendyard](setup.zh-TW.md) 接著說明 issue 派工需要的 launcher、GitHub App、runner
與 workflow，每一步後面都附上檢查方式。

範例用三個虛構的名稱：hub 在 `hub.vpn`，Tendyard 在 `dev-1.vpn` 和 `dev-2.vpn`。請換成你主機的
VPN 名稱或位址。

<a id="1-產生-secret"></a>

### 1. 分開的憑證保護登入、事件與實例存取

最多需要兩個值。不要留在 shell 歷史紀錄或儲存庫裡，可以放進密碼管理工具：

```bash
openssl rand -hex 32   # HUB_TOKEN：登入用
```

第二個是 Tendyard 自己的 API token（`--api-token`），有設定才需要，hub 會把它送給各實例。所有
實例可以共用一個；手動加入的實例也可以各有各的。

每台主機加入時會用 hub 頁面上的加入碼取得自己的金鑰（步驟 3），所以 hub 不需要自己的 secret。
6.1 之前架設的 hub 在每台主機上都有同一個共用 secret（`HUB_SECRET`、`--secret`）；
[讓主機改用自己的金鑰](#讓主機改用自己的金鑰)說明怎麼淘汰它。

<a id="2-執行-hub"></a>

### 2. 在所有用戶端都能連到的主機執行 hub

挑一台會一直開著、而且 Tendyard 和你的手機都能透過 VPN 連到的主機：

```bash
agentapi hub serve --bind hub.vpn --token "$HUB_TOKEN" --instance-token "$AGENTAPI_TOKEN"
```

hub 監聽 port 3290，並把實例和其他狀態保存在一個 SQLite 資料庫 `~/.agentapi/hub/hub.db`，
重新啟動後仍然記得。有變動時，hub 會在一秒內寫入，停止時也會寫一次，並且每天把資料庫快照到 `~/.agentapi/hub/backups`（見[儲存、備份與降版](#儲存備份與降版)）。`--bind` 讓 hub 只聽 VPN 介面；不加的話
監聽所有介面。這些值也可以改用 `AGENTAPI_HUB_TOKEN` 和
`AGENTAPI_HUB_INSTANCE_TOKEN` 設定。

hub 開始監聽後，會把加入用的 `agentapi hub join` 指令寫進 log，主機可能連到它的每個位址各一行：
有 `--bind` 時是那個位址，否則是這台主機的各個位址，私有網路的排前面，接著是 Tailscale 這類 CGNAT
位址；容器和 bridge 的介面不列。指令還需要 hub 頁面上的加入碼，`join` 會從 `AGENTAPI_HUB_JOIN_CODE` 讀取。

```text
level=INFO msg="To join a machine, run this on it with AGENTAPI_HUB_JOIN_CODE set to a join code from the hub's page" interface=eth0 command="agentapi hub join http://192.168.1.20:3290/hooks --public-url 'http://{ip}:{port}'"
```

要讓 hub 持續執行，就用這台主機啟動其他服務的方式啟動它。例如 systemd 的使用者 unit：

```ini
# ~/.config/systemd/user/agentapi-hub.service
[Service]
EnvironmentFile=%h/.config/agentapi-hub.env
ExecStart=/usr/local/bin/agentapi hub serve --bind hub.vpn
Restart=on-failure

[Install]
WantedBy=default.target
```

`agentapi-hub.env` 放 `AGENTAPI_HUB_*` 變數；只讓擁有者能讀取。

更新之後，hub 也用同樣的方式重新啟動（`systemctl --user restart agentapi-hub`）。Tendyard 可以用
`agentapi update --restart` 或 [`agentapi restart`](cli.zh-TW.md#agentapi-restart) 原地重新
啟動，hub 不在其中。哪些 Tendyard 還停在舊版，Usage 頁的[版本](#版本)卡片會列出來；主機允許的話，
也能從那裡直接更新。

<a id="3-讓每台主機的-agentapi-加入"></a>

<a id="3-讓每台主機的-tendyard-加入"></a>

### 3. 每台主機加入一次，即可登記它的實例

在每台要讓 hub 監看的主機上，用 hub 頁面上的加入碼執行一次：

```bash
sudo agentapi update
read -rs AGENTAPI_HUB_JOIN_CODE && export AGENTAPI_HUB_JOIN_CODE
agentapi hub join http://hub.vpn:3290/hooks --public-url 'http://{ip}:{port}'
```

hub 的頁面已經備好這行指令，填好 hub 的位址和新的加入碼，另附一段給那台主機上 agent 的提示：
見[新增對話框會備好讓主機加入的指令](#從頁面讓主機加入)。

- `join` 用加入碼換取這台主機自己的金鑰，它的實例和 launcher 都用這把金鑰簽章。加入碼只能用一次，
  一小時內有效；金鑰不會在網路上傳送：兩端各自推導出來。
- `join` 接著送給 hub 一個有簽章的測試事件，hub 沒收下就停止（連不到、被登入頁擋住，或 hub 拒絕了
  加入碼），見[參考資料](#agentapi-hub-joinleavestatus)。
- `join` 把 hub 寫進 `~/.agentapi/config.yaml`。這個使用者的每個 `agentapi server` 啟動時都會讀
  這個檔案，所以由腳本以固定參數啟動的 Tendyard（例如 Coder workspace 的啟動腳本）不必改腳本也能
  加入。旗標和 `AGENTAPI_*` 環境變數仍然優先於這個檔案。
- `--public-url` 是 hub 連回各實例的網址。`{port}` 會換成各自的 port，所以同一行設定可以
  同時用在 3286 的 Claude Code 和 3285 的 Codex。`{ip}` 會換成這台主機通往 hub 那條路由上的 IPv4
  位址。每個實例執行期間會重新查詢（最多每 30 秒一次），所以 DHCP 給了主機新位址時（例如
  Coder workspace 重新啟動後），下一次 heartbeat 就會帶著新位址，hub 也會跟著改用
  （見[運作方式](#運作方式)）。固定能解析的名稱，例如
  `http://dev-1.vpn:{port}`，也可以用。
- 各實例重新啟動（更新、重新開機）後會保留對話，不必另外設定：預設就會保存狀態資料庫，見
  [持久保存的工作階段](agents.zh-TW.md#持久保存的工作階段)。已經有 `state-db: ~/.agentapi/state/{port}.db`
  的設定檔會繼續使用它。
- 想讓 hub 更新這台主機的 Tendyard，加入時再加上 `--allow-update`（見[從 hub 更新](#從-hub-更新)）。
- 正在執行的 Tendyard 會立刻套用，一秒內就出現在 hub 上。
- hub 轉送請求時，`Host` 標頭是實例網址裡的主機。Tendyard 預設接受 `localhost` 和任何 IP 位址，
  所以 `{ip}` 和固定位址都不必設定。用 VPN 名稱時要允許它：用 `--allowed-hosts '*'` 啟動
  （Coder module 就是這樣做），或把名稱加進設定檔：

  ```yaml
  allowed-hosts: [localhost, 127.0.0.1, "[::1]", dev-1.vpn]
  ```

用這兩個指令確認：

```bash
agentapi hub status   # 設定檔裡的 hub，以及每個執行中的實例回報到哪裡
agentapi list         # 這台主機上執行中的實例，以及各自的摘要
```

這一步也可以交給那台主機上的 agent。[agentapi-hub-join skill](../skills/agentapi-hub-join/SKILL.md)
會讓 Claude Code 檢查 hub 是否有回應，向你詢問 hub 的網址、加入碼、這台主機的位址，以及要不要
讓 hub 更新這台主機的 Tendyard，然後加入，並確認每個實例回報到哪裡。它不會重新啟動 Tendyard，
也不會印出加入碼或金鑰；要用 `sudo` 執行的指令，都會先問過你。在那台主機上安裝：

```bash
mkdir -p ~/.claude/skills/agentapi-hub-join
curl -fsSL https://raw.githubusercontent.com/k1dav-c/agentapi/main/skills/agentapi-hub-join/SKILL.md \
  -o ~/.claude/skills/agentapi-hub-join/SKILL.md
```

然後把 hub 頁面新增對話框裡的提示貼給它，裡面已經有這些值；或直接跟它說，例如：「把這台主機加入
http://hub.vpn:3290 的 hub」。

<a id="4-開啟-hub"></a>

### 4. 從瀏覽器登入即可開啟共用工作介面

在連上 VPN 的桌面或手機開啟 `http://hub.vpn:3290/`，用 `HUB_TOKEN` 登入。登入狀態維持 30 天。

<a id="使用-hub"></a>

## 工作介面整合監看、人工處理與 issue 派工

<a id="登入"></a>

### 使用 hub token 登入

![hub 的登入畫面](screenshots/hub-sign-in.png)

token 只送給 hub 一次，換回一個以 token 簽章的 HttpOnly cookie；頁面不會保存 token。cookie
從登入起有效 30 天，由 hub 自己檢查。token 錯誤時會當場拒絕，眼睛按鈕可以顯示你貼上的內容。同一個位址
10 分鐘內送錯 10 次 token（登入、以 bearer token 帶 token 的請求，以及在 `POST /api/dispatch` 送錯的
[dispatch token](#issues) 一起算），hub 就會拒絕那個位址，連正確的 token 也一樣，直到其中最早的一次滿
10 分鐘（429，附 `Retry-After`）；登入成功會清掉計數，正確的 bearer token 或 dispatch token 則不會。位址是連線的位址
（IPv6 則以它的 /64 計）：在反向代理後面時，所有瀏覽器共用代理的位址。

<a id="sign-out-everywhere"></a>

設定最下方的 **Sign out everywhere…** 會在確認後一次登出所有瀏覽器，包括這一個，例如弄丟的手機或
複製到別處的 cookie。別處開著的頁面會立刻失去 hub（事件串流，以及透過 hub 開著的對話和終端機），那些
session 續期的[推播](#推播)裝置也會停止，直到重新登入。hub token 不變：用它重新登入即可，以 bearer token
帶著它的腳本也照常運作。更換 `--token` 同樣會登出所有瀏覽器，但也會結束所有推播裝置。

如果 hub 本身就在另一層登入後面，例如 Coder workspace app 或私人 VPN，可以不設 token：用
`--no-token` 取代 `--token`，就不會出現這個頁面，連得到 hub 的人都能直接進入。兩個都沒給時，hub
不會啟動。

hub 沒有回應時（它停了，或它前面的 proxy 回了錯誤頁），頁面會說連不到 hub 並自動重試；只有 hub
回答登入已失效時，才會要求輸入 token。

<a id="總覽"></a>

### 四個頁面：收件匣、Tasks、Issues、Usage

![hub 的收件匣：需要你處理的數量、交辦任務的輸入框、一行接近上限的帳號提示，接著是待處理事項](screenshots/hub-desktop.png)

左側是 agent 清單，旁邊是 hub 的其中一個頁面，頁面上方那一列寫著各頁的名稱：

- **[Inbox](#收件匣)**：hub 的首頁，先是[交辦任務](#交辦任務)的輸入框，再來是等你處理的事。
- **[Tasks](#任務)**：agent 做過的任務。
- **[Issues](#issues)**：GitHub issue，以及處理它們的 agent。
- **[Usage](#用量頁)**：用量上限、花費、token 和工作時間。

名稱旁的數字是那一頁有幾件事需要你。開啟 agent 時，它會占用頁面的位置；按 **×** 回到收件匣。手機上，這些頁面在
畫面底部的一列（見[下方](#在手機上)）。

![深色主題的收件匣](screenshots/hub-desktop-dark.png)

<a id="收件匣"></a>

### 收件匣可以就地處理等你的事

收件匣涵蓋所有主機，分成兩部分：

- **Needs you：**沒有你就無法繼續的 agent，等最久的在前。核准、提問和計畫會完整顯示，可以直接在這裡回覆，和在聊天
  介面裡一樣；同一個 agent 的下一個請求會接著出現。需要登入、碰到用量上限或 agent 已結束時，會說明發生什麼事，按
  **Open** 到它的聊天介面處理。
- **Finished since you looked：**結束後你還沒看過的任務，最新的在前，各自列出你的要求、回覆的開頭（或錯誤）和花費。
  **Accept** 會把這個評價記在[任務卡片](#任務)上。**Needs redo** 會問你要改什麼，把內容當成下一則訊息送給 agent，
  同時寫進卡片的備註。**Mark seen** 只把它移出收件匣。三者都會把任務標成已讀，各處同步，和開啟它一樣。

沒有事情等你時，這一區不會出現；[靜音](#靜音)的 agent 也不會列入。回覆的開頭、花費和 **Accept** 都來自任務卡片，
所以實例要是 Tendyard 6.6 以上，任務卡片也要開著。

收件匣上方，有帳號用到用量上限的 80% 或已到上限時，會有一行提示，點一下就開啟 [Usage](#用量頁)；hub 的
[備份](#儲存備份與降版)失敗時，會有一行琥珀色文字說明，並附上原因。在手機上，hub 一開啟就是收件匣：

![手機上的收件匣：交辦任務的輸入框，接著是一個附有按鈕的核准請求](screenshots/hub-phone-inbox.png)

<a id="交辦任務"></a>

### 交辦任務不必先找 agent

![在輸入框打好的任務提到一個 git repo：有這個 repo 的 agent、它上次做的事、權限模式，以及 repo 的位置](screenshots/hub-assign.png)

在收件匣最上方的輸入框寫下要做的事。專案可以是[群組](#群組)、主機（沒有分組的 agent），或某台主機上的
[git repo](#git-repo)。輸入框依這個順序選擇：

1. 內容裡連同擁有者一起提到的 repo（`acme/api`）；
2. 內容裡提到的群組或主機；
3. 內容裡只提到名稱的 repo（`api`）；
4. 做過最相似任務的 agent 所屬的專案，依[任務卡片](#任務)的用詞比對，停止輸入片刻後才會查。你接受過的
   任務比重較高，標為需要重做或放棄的不列入；
5. 你上次選的專案。

也可以自己改選。接著從專案裡建議一個 agent：閒置的優先，再來是已完成未讀的，最後是工作中的；用量上限已用超過 90% 的
排在其他 agent 後面。條件相同時，有你提到的 repo 的優先，再來是做過類似任務的，最後是最近工作過的。正在等你、
已停止或連不到的 agent 不會列出。hub 只比對用詞和狀態；在 agent 收到之前，沒有任何模型會讀你的內容。

送出之前，輸入框會寫明交給哪個 agent、在哪台主機、閒置多久、做過哪個類似任務（沒有的話則是上次在做什麼），以及它的
[權限模式](chat-ui.zh-TW.md#權限模式)，也可以改選別的 agent。要等讀到權限模式，**Send** 才能按。
工作中的 agent 會把任務排進佇列（按鈕顯示 **Queue**）。勾選 **In a new conversation** 可以從新對話開始，原本的對話留在
[先前的工作階段](agents.zh-TW.md#先前的工作階段)。按 `Ctrl+Enter`（`⌘+Enter`）送出。你沒按送出，就不會送出任何內容。

送出後，任務會列在 [Tasks](#任務) 的 **Handed out**，從排進 agent 的佇列開始，直到你接受或放棄它。

<a id="git-repo"></a>

#### hub 知道哪台主機有哪個 git repo

每個實例會告訴 hub 它碰得到哪些 git repo：工作目錄所在的那一個，以及往下三層以內的。你提到某個 repo，而收到任務的
agent 不在裡面工作時，輸入框會在訊息後面加一行，寫明它在那台主機上的位置（`The repository acme/api is at
/home/dev/api.`）；取消勾選 **Tell it where … is** 就不會加。能[查詢任務](#讓-agent-查詢任務)的 agent，也可以問
哪個 agent 有某個 repo。

回報的內容有 `origin` 的擁有者和名稱、主機名稱、路徑、分支，以及 git 上次更動這份 checkout 的時間；絕不包含檔案內容，
也不含網址裡的帳號密碼。沒有 `origin` 的 repo 不列入，同一個 repo 的多個 worktree 算成一個。實例啟動幾秒後送出，之後每
10 分鐘再看一次，簽章和其他事件一樣，而且只送給 hub。加上 `--report-git-repos=false`，或在
[`~/.agentapi/config.yaml`](cli.zh-TW.md#agentapi-server) 寫 `report-git-repos: false`，就會關閉這台主機上實例的回報，
hub 也會忘掉它們說過的內容。hub 和實例都要是 Tendyard 6.8 以上。

<a id="用量頁"></a>

### Usage 統計 agent 用了多少

![Usage 頁：Limits 卡片，接著是 agent 的花費](screenshots/hub-usage.png)

按頁面上方那一列的 **Usage** 或按 `u` 開啟；手機上則按收件匣上方的按鈕。頁面上的卡片依序是[用量上限](#用量上限)、
[花費](#花費)、[Token 用量](#token-用量)、[供應商用量](#供應商用量)、[工作時間](#工作時間)、[活動](#活動)、
[趨勢](#趨勢)、[協定漂移](#協定漂移)和[使用情形](#使用情形)，最下方是[版本](#版本)。點卡片標題前的箭頭可以把卡片
收合成一行，只留 7 天的數字（活動卡片留一年的，趨勢卡片留所選區間的）；瀏覽器會記得你收合了哪些卡片。

這些卡片跟著 hub 的串流更新，不靠計時器：用量上限、用量或活動有變動時，hub 會通知頁面（分別最多每 10 秒、
30 秒和一分鐘一次，另外每小時一次，以便換日），顯示它們的卡片就會重新讀取。背景分頁中的頁面會在你回到
它時才讀取。6.2 之前的 hub 不會通知，卡片就和以前一樣定時讀取。

### 用量上限

![Limits 卡片：三個訂閱帳號，最接近上限的排前面；team@example.com 展開成它的 5 小時與每週上限最近 14 天的走勢線，另一個帳號兩天前最後出現，顯示為淡色](screenshots/hub-limits.png)

Usage 的第一張卡片 **Limits**，把 agent 使用的每個訂閱帳號並排列出：每個帳號一列，以電子郵件地址
（沒有的話用組織）命名，附上它的 agent、方案、哪些 agent 在用它（`3 agents on 2 machines`，以及它使用的
[Tendyard 帳號](agents.zh-TW.md#帳號)），並把每項用量上限畫成一條長條，顯示用了多少、何時重置
（`resets in 2h 10m`）。長條的顏色和聊天介面的用量圓環相同：達到 80% 或 agent 說快到上限時為琥珀色，
達到 95% 或已到上限時為紅色。重置時間已過的上限顯示 `reset`。和聊天介面一樣，
長條上有一條刻度標出現在在時段中的位置（`Now: day 5 of 7`）：用量超過刻度，表示用得比平均速度快。
實例要是 Tendyard 6.4 以上才會說明時段長度，也才有刻度。最接近上限的帳號排最前面，帳號內則是最滿的
上限在前。點一個帳號，就會看到每項上限最近 14 天的走勢線；把滑鼠移到線上可以看那個時間點的用量。一天內
沒有 agent 回報的帳號會變淡、排到最後，並顯示最後一次看到的時間。收合時，卡片顯示非過期帳號中最滿的上限。

帳號資料來自實例的摘要：Claude Code 和 Codex 會說明自己使用的帳號（`usage.account`，見
[用量回報](agents.zh-TW.md#context-與用量限制)），附上在每台機器上都相同的 ID，所以多台機器上共用
一個帳號的 agent 會合併成一列，同一台機器上的兩個帳號（`agentapi account`）則是兩列。Antigravity CLI
不會說明自己的帳號：同一台機器上的 agy 視為同一個帳號，名為 `Antigravity CLI on <machine>`。Tendyard
6.1 之前的 Claude Code 和 Codex 實例不列入，因為它們可能使用所在機器上的任何一個帳號。Pi 不回報用量上限。

好幾個 agent 會回報同一項上限，其中有些回報的是幾小時前的數字，所以 hub 只在某個 agent 的回報有變化、
而且是目前最好的資料時才採用：重置時間更晚的時段、同一個時段用得更多（同一個時段內用量只會增加），或是
同一個 agent 更新自己先前的回報。hub 保留每項上限目前的數值，並在每次變化時取樣，每項上限每 10 分鐘最多
一筆，保留 30 天。數值變動後 10 秒內，卡片就會重新讀取。

### 花費

![agent 的花費：最近 24 小時和 7 天、幾個 agent 回報花費、其中幾個這週有花費、花最多的 agent，以及各主機，其中一台計入它所有的工作階段](screenshots/hub-spend.png)

每個實例每分鐘從 agent 的工作階段紀錄算出工作目錄裡所有工作階段在最近 24 小時和最近
7 天花了多少，放進摘要（`spend`）。這是換算成 API 的金額：依模型供應商的牌價計算 token，訂閱方案
並不會實際收取。Claude Code、Codex 和 Pi 有這個數字；Antigravity CLI 和
`native-demo` 不會顯示。

每一列顯示它最近 24 小時的花費（`$110/24h`），群組標題顯示群組的合計，清單頂端顯示全部的合計；
滑鼠移上去還會看到 7 天的金額。Usage 有一張 **Spend** 卡片：所有回報花費的 agent 最近 24 小時
和 7 天的合計、這週花最多的五個，以及 agent 分散在不只一台主機時的 **By machine**（各主機的小計）。
卡片標題下方會寫出有幾個 agent 回報花費（包括 $0 的），以及其中幾個這週有花費；同一個目錄只算一次，
和表格列出的一致（`5 of 9 agents report spend; 3 spent this week`）。hub 目前沒在追蹤的 agent、
Antigravity CLI 和 `native-demo` 不會回報。

同一台主機上，同一個 agent 在同一個目錄的兩個 Tendyard 讀的是同一批工作階段，回報的金額也相同，
而且帶著相同的 `scope`（由主機、agent、目錄和 agent 存放 log 的位置算出的雜湊值）。合計時每個
scope 只算一次，取最新的數字（`updated_at`）。hub 目前沒在追蹤的 agent（已停止、連不到或連線中）
會以淡色顯示最後一次的數字，標示為最後已知的金額，不算進合計。一個 scope 只屬於一台主機，所以各主機的
小計加起來就是合計。

[launcher](#agentapi-host) 有回報用量的主機，在 **By machine** 會算得更多：launcher 會讀這台主機上
Claude Code、Codex 和 Pi 的所有工作階段紀錄檔，包括直接在終端機執行、或在沒有 Tendyard 實例的目錄執行的，
hub 再把沒有任何已計入的 agent 回報的 scope 加進這台主機的那一列，並標上 **all sessions**。agent 有回報的
scope 仍只算一次，用 agent 的數字。卡片的合計和其他表格仍只算 agent，所以有這種主機時，各列加起來可能
超過合計；卡片會在表格下方說明。hub 會把每個 launcher 最新的數字存在資料庫裡，在它們有效的期間（15 分鐘）
保留，所以 hub 重新啟動後，**all sessions** 那幾列會立刻出現，不必等下一次回報。

不同主機上的 agent 常常同名（都是家目錄的名稱），所以卡片的表格會在每個 agent 的名稱後面標出主機。
**By machine** 把這週最多的排前面，這週為零的主機不列出。超過八台時，只列出最多的七台，其餘的加總成
一列（**Other 9 machines**）。沒有回報主機的 agent 合計在 **Not reported**。

### Token 用量

![agent 用掉的 token：最近 24 小時和 7 天、幾個 agent 回報 token、其中幾個這週有用到、各類別、用最多的 agent、各群組和各主機，其中一台計入它所有的工作階段](screenshots/hub-tokens.png)

算花費的同一輪也會算出同一批呼叫的 token：`spend` 裡有最近 24 小時（`day_tokens`）和 7 天
（`week_tokens`）的 `input`、`output`、`cache_write`（Anthropic 五分鐘和一小時的快取合計）、
`cache_read`，以及四者的合計 `total`。每個呼叫只算一次，和它的金額算在同一個地方：副本（fork）
從先前工作階段複製來的呼叫，算在先前那個工作階段。沒有已知價格的模型只計 token、不計金額。Claude Code
自己算了、但沒有逐筆記在 log 裡的部分（壓縮 context 等），token 取自它自己的計數。

`spend.providers` 把同一批呼叫依[模型供應商](providers.zh-TW.md)分開：最近 7 天有呼叫的每個
供應商各一筆，有它的 `provider`（agent 自己的是 `default`）、`day_usd`、`week_usd`、`day_tokens` 和
`week_tokens`，這週花最多的排最前面。Codex 的呼叫算在 log 寫明的供應商；Claude Code 的呼叫算在 Tendyard
最後記錄該 session 所用的供應商（`~/.agentapi/provider-ledger.jsonl`）。

Spend 下方有一張 **Tokens** 卡片：所有回報 token 的 agent 最近 24 小時和 7 天的合計、各類別、
這週用最多的五個、有群組時各群組的小計，以及有多台主機時各主機的小計。
加總方式和花費相同：每個 scope 只算一次，也只算已連線的 agent。卡片會寫出有幾個 agent 回報，以及其中
幾個這週有用到 token。數字以簡短的
形式顯示（`950`、`12k`、`3.4M`、`1.2B`），滑鼠移到合計上可以看到確切的數字。每一列已經放不下另一個
數字：滑鼠移到那一列的花費上，就能看到它最近 24 小時的 token。

### 供應商用量

最近 7 天內有 agent 用過自己以外的[模型供應商](#模型供應商)時，Tokens 下方會有一張 **Providers**
卡片，依 `spend.providers` 列出每個供應商最近 24 小時和 7 天的數字：agent 自己的寫成 **Own provider**，
其他的用 hub 保存的名稱，找不到時（只定義在某台主機設定檔裡的供應商）用 ID。每格上面是金額、下面是
token；gateway 的模型常常沒有已知價格，所以呼叫沒有金額卻用了 token 的供應商會寫 **no price**，而不是
`$0`。這週花最多的排前面，其次是 token 最多的。卡片的合計是用在 agent 自己以外的供應商上的 token；
每個 scope 只算一次，也只算已連線的 agent，並寫出有幾個 agent 回報：最近 7 天沒有呼叫的
不會回報。

### 工作時間

![agent 的工作時間：最近 24 小時和 7 天、工作最久的 agent、各群組和各主機](screenshots/hub-work.png)

agent 那一列顯示工作中（`working`）時，hub 就替它計時：從開始一輪的摘要算到結束這一輪、或開始問你
事情的那份摘要。等你處理、閒置、連線中、連不到和已停止都不算。hub 只算它看到的時間，所以 hub 還沒有
這項功能之前、hub 停機的期間，以及連不到 agent 的期間都不在裡面。摘要串流斷線時，計時停在串流最後
一個事件；hub 停止時，計時停在那一刻。agent 從下一份摘要起重新計時。

每一列在花費後面以計時器圖示顯示最近 24 小時的工作時間（`2.3h`），顯示用量限制時則不顯示；滑鼠移上去
還會看到 7 天的數字。Tokens 和 Providers 下方有一張 **Work time** 卡片：所有 agent 最近 24 小時和 7 天的合計、
這週工作最久的五個、有群組時各群組的小計，以及有多台主機時各主機的小計。
數字一律無條件捨去：不到一小時以分鐘表示（`45m`），不到十小時以
0.1 小時表示（`2.3h`），再長就以小時表示（`31h`）。和花費不同，每個 agent 都算，已停止的也算：
這是 hub 自己對每個實例的紀錄。

hub 把最近 7 天的工作區段存在檔案裡，送出的是它們的合計（`work`）；正在進行的那一段由頁面自己加上。

### 活動

![最近一年每一天依工作時間上色，某一天的提示顯示它的工作時間、token 和花費](screenshots/hub-activity.png)

Work time 下方有一張 **Activity** 卡片，像 GitHub 的貢獻圖一樣畫出最近一年：一週一欄，
星期日在最上面，今天在最後一欄，月份名稱標在該月第一週的上方。每天一格，依卡片上方選的
**Work time**、**Tokens** 或 **Spend** 上色（瀏覽器會記得你選的）：共五種深淺，沒有任何數字的一天
最淡，其餘的日子依數字大小分成四等份，各一種顏色，所以某一天特別忙也不會讓其他天看不出差別。
滑鼠移到格子上，或把焦點移進格子後用方向鍵移動，就會看到那一天的三個數字。日期依瀏覽器的時區劃分；
hub 通知活動有變動時，頁面就會重新讀取，最多每分鐘一次。

卡片讀的是 hub 的[用量紀錄](#趨勢)，也就是 agent 花費和工作時間唯一的一份紀錄，趨勢卡片讀的也是它：
Activity 卡片的某一天就是趨勢的同一天。hub 開始記錄之前的日子是空白的，卡片會寫出從哪天開始記錄。
工作時間把每個 agent 的區段加起來，算法和 Work time 卡片相同；第一次啟動時，hub 會補上它已有的實例
7 天內的工作區段。花費和 token 的算法和趨勢相同，每個 scope 只算一次：包括 agent 摘要裡的小時、hub
開始記錄之前或漏掉期間從紀錄檔讀到的日子，以及主機的 [launcher](#agentapi-host) 回報的 Tendyard 之外
的工作階段。用量紀錄把小時資料保留一年又一天，所以每一小時都會算在你所在時區的那一天。

6.2 之前，活動是另一份獨立的帳：每小時的合計，沒有 scope。6.2 第一次啟動時，會把這份帳併進用量紀錄；
其中的某一小時，只計入用量紀錄本身在同一小時、或同一個 UTC 日期從紀錄檔讀到的日子裡沒有的部分：已經
在用量紀錄裡記到某一天的 hub 會保留自己的數字，只有那份帳的 hub 會保留帳上的數字，所以不會重複計算，
也不會少掉哪一天。在趨勢裡，這些小時算在 **Not reported**（依群組分段時是 **No group**），因為那份帳沒有 agent、主機或模型。

年度回顧（`GET /api/wrapped`）的 agent 和專案也來自同一份紀錄：每種 agent（`claude`、`codex`、`pi`、
`agy`、`custom`，或 `other`）和每個專案（同名的實例；沒有名稱的用它的 ID）的工作時間與花費，從紀錄的
第一天開始（`breakdown_since`），每一小時和合計一樣算在它所在的那一天。scope 的花費算給最後回報它的
實例所屬的 agent 和專案，用它目前的名稱。6.2 之前那份帳依 UTC 日期記錄的細目，只在用量紀錄比較少時
補上差額。hub 也依 UTC 日期記錄[issue 派工](#issues)的三個數字，保留一年又一天：開始的 job、它們開的
pull request，以及帶著 pull request 結束為 done 的 job。一個 job 的每一輪在每項只算一次。

#### 年度回顧

![年度回顧：883 小時的工作與每月長條圖、連續 12 天、November 與星期四、$1,985 和 2.5B token、各 agent 的占比、前幾名專案、117 個 issue 到 88 個 pull request，以及這一年的熱度圖](screenshots/hub-wrapped.png)

Activity 卡片的上色選項旁有 **Your <year>** 按鈕，會把這一年整理成一張可以分享的卡片：深色直式卡片，
用彩色區塊呈現 hub 看到的所有 agent 和機器。卡片上有這一年的工作時數和每月長條圖、連續有工作的最長
天數、最忙的月份和星期幾、花費和 token、各 agent 的工作占比、前三名的專案、派工接下的 GitHub issue
和開出的 pull request、隨工作時數升級的等級（從 Seedling 到 Forest Maker），以及這一年每天的熱度圖。
**Download PNG** 會以兩倍大小存成 `tendyard-wrapped-<year>.png`；瀏覽器允許的話，**Copy image** 會把它
複製到剪貼簿。卡片預設是今年，一月時則是剛過完的那一年；前一年有工作的話，會多一個切換年份的按鈕。

卡片只算 hub 記錄到的部分：hub 在 1 月 1 日之後才開始記錄活動時，卡片會標出 **Since** 那一天；agent 和
專案是另外記錄的，開始得比較晚時也會寫出從哪天開始。這一年沒有任何工作的 hub 會直接說明，而不是
顯示一張全是零的卡片。

### 趨勢

![Trends 卡片：最近 30 天 agent 每天的花費，依 agent 分段堆疊，其中兩個系列是在 Tendyard 之外執行的工作階段；某一天的提示、圖例，以及最近一年的熱度圖](screenshots/hub-trends.png)

Activity 下方有一張 **Trends** 卡片，顯示一段區間內 agent 每天的花費或 token 用量：最近
**7 d**、**30 d**、**90 d**，本月（**Month**）或今年（**Year**），旁邊可選 **Cost** 或 **Tokens**。
每天一根長條，依 **Agent**、**Machine**、**Provider**、**Model** 或 **Group** 分段堆疊（瀏覽器會記得
這三個選擇）。區間內花費最多的七個系列各有一種顏色，不論選哪種量測順序都一樣；其餘的加總成灰色的
**Other**。滑鼠移到長條上，或把焦點移進長條後用方向鍵移動，就會看到那一天的數字和各系列的數字。
長條上方是這段區間的花費、token、**Cache hit rate**（輸入 token 中從提示快取讀取的比例：`cache_read`
除以 `input`、`cache_read` 和 `cache_write` 的和）和工作時間；下方是列出各系列數字的圖例，以及最近
一年的熱度圖，上色方式和[活動](#活動)卡片相同。**Export CSV** 會下載這段區間：每天的每個系列一列，
包含花費、各類 token 和工作時間。

和其他卡片不同，趨勢可以往回看兩年。hub 在資料庫裡保存一份用量紀錄：每個 scope 每小時的花費，
依[模型供應商](#模型供應商)和模型分開，來自摘要的 `spend.hours`，設成最新的數字，所以同一個 scope
不論有幾個 Tendyard 回報都只算一次，還在進行中的那一小時也會跟著增加；以及每個 agent 的工作時間，
來自[工作時間](#工作時間)卡片計算的區段。6.1 之前的 Tendyard 實例不會依模型分開它的小時，這些小時會算在
**Not reported**。小時資料保留一年又一天，之後加總成 UTC 日期，hub 保留兩年（731 天）。

hub 第一次記錄某個 scope 時，還會向它的一個 Tendyard 實例詢問這個 scope 之前每天的花費
（`GET /spend/history`），一直回溯到 agent 的紀錄檔所及之處，並保存這些日子。它們在 hub 自己記錄的
小時開始處結束，所以不會重複計算。Claude Code 預設 30 天後刪除工作階段紀錄檔：hub 讀到的日子在紀錄檔
刪除後仍會保留。6.1 之前的實例無法回答；hub 會在實例重新啟動或更新後再問一次，這件事只記在 debug
層級的 log，並只說一次有幾個這樣的實例。

摘要列出 25 小時，launcher 的回報列出 48 小時，所以 hub 停機比這更久，或更久連不到某個實例時，就會漏掉
一些小時。hub 會記住每個 scope 最後一次收到回報的那一小時；回報隔了更久才再來時，hub 會要那段漏掉的
小時的每日數字，從那一小時到新回報列出的第一小時為止（`GET /spend/history?from=&before=`，或 launcher
的下一次回報），以日期的形式保存。最後收到回報的那一小時，hub 只記到當時為止，改用紀錄檔的數字。6.2
之前的實例不接受 `from`：它每一天的數字包含當天所有呼叫，所以 hub 只保留完全落在漏掉期間內的日子。

主機的 [launcher](#agentapi-host) 會補上沒有 Tendyard 實例在讀的工作階段。它每五分鐘回報這台主機的每個
scope（和在該目錄執行的 Tendyard 實例回報的是同一個 scope），附上最近 48 小時依供應商和模型分開的數字。
有已連線的 Tendyard 實例回報的 scope，以實例的小時為準；否則 launcher 的數字會取代同樣的資料列，所以
不論是誰回報，一個 scope 的一個小時只有一列。從沒有實例回報過的 scope，依 agent 分時顯示為
**<目錄> (<agent>, outside Tendyard)**，依主機分時算在它的主機底下。hub 第一次從 launcher 得知某個
scope、又沒有它之前的日子時，會像詢問實例一樣向 launcher 要那些日子：它們在 hub 自己記錄的小時開始處結束。

日期依瀏覽器的時區劃分：每一小時算在它在該時區開始的那一天，已加總的 UTC 日期則算在它中午所在的
那一天。和其他地方一樣，每個 scope 的花費只算一次；工作時間則把每個 agent 的加起來。工作時間沒有
供應商或模型之分：依它們分段時，工作時間只算進每天和整段區間的合計。依 agent 分段時，系列是 scope 的
agent 在它主機上的名稱；依群組分段時，是它的 agent 目前所在的群組。

### 協定漂移

![Protocol drift 卡片：依 agent 和 CLI 版本列出 CLI 送出、這個 Tendyard 看不懂的鍵，以及看到它的 agent 和次數](screenshots/hub-drift.png)

agent 的 CLI 送出它的 Tendyard 看不懂的內容，或工作階段紀錄檔中有這類內容時
（[協定漂移](agents.zh-TW.md#協定漂移)），Usage 會在「趨勢」下方顯示 **Protocol drift** 卡片。
它把各實例摘要回報的漂移依 agent 和 CLI 版本分組，新版本在前。每個 key 會列出類型
（**Unknown type**、**Changed field**、**Log record** 等）、看到它的 agent（前三個可以直接開啟），
以及最近 30 天內總共出現的次數。agent 有漂移的那一列，會在 CLI 版本後面加上一個小插頭圖示，滑鼠移上去可以
看到有幾個 key。這張卡片和其他卡片一樣可以收合，沒有任何 agent 有漂移時不會出現。

CLI 更新後，很多 agent 同時出現漂移，通常表示這個 CLI 改了協定：請檢查有沒有較新的 Tendyard，
或回報這個問題。實例重新啟動後會清掉它的漂移紀錄，但 hub 會把每個實例回報過的內容存在資料庫裡：
加總每次執行的次數，記下每個 key 第一次和最後一次出現的時間，在最後一次出現後保留 30 天。所以 hub 或
agent 重新啟動後，卡片內容仍在；hub 忘記某個 agent 時，它的漂移紀錄也一起刪除。6.2 之前的 hub 只顯示
實例目前回報的內容。

### 使用情形

![Insights 卡片的 30 天資料：事件數、手機和桌機的比例、聊天頁在 hub 裡開啟的比例、依手機和桌機區分的最常用功能、沒人用過的功能、各對話框的結束方式、核准、提問和計畫等待回覆的時間、最常見的錯誤，以及妨礙 agent 工作的狀況](screenshots/hub-insights.png)

**Insights** 卡片在「協定漂移」下方，顯示最近 7、30 或 90 天裡，聊天頁和 hub 頁面的哪些功能有人用、
使用者在哪裡卡住。它不知道是誰：頁面和實例只計數事件，hub 只保留計數。卡片會顯示：

- 依使用次數排列的功能，以及其中多少來自手機；還有這段期間沒人用過的功能（取自下方的事件清單）；
- 每個對話框的漏斗：開了幾次，結束時完成、取消或失敗各幾次；
- 核准、提問和計畫等了多久才得到回覆（p50 和 p90），分成全部和依回覆的聊天頁裝置，並列出怎麼回覆；
- 頁面顯示過的錯誤和失敗的呼叫，以簡短代碼表示；
- 實例看到的 agent 狀況：用量上限停止、失敗的回合、錯誤、重新啟動、需要登入和更新失敗；
- 手機和桌機的比例，以及聊天頁在 hub 的框架裡或單獨開啟的比例。

**CSV** 會下載這段期間的每一列：日期、事件和它的屬性、次數，等待時間另有總和以及 p50、p90。

記錄的內容是固定的事件清單，每個事件只有名稱和幾個小值：頁面的裝置（依寬度和指標判斷為
`phone` 或 `desktop`）、聊天頁是否在 hub 的框架裡、agent 類型、結果（`done`、`cancel`、`error`、
`approve`、`deny`、`answer`）、事件自己的短清單裡的變體（例如訊息送進佇列時是 `queued`，預覽是
`pdf`）、固定清單裡的錯誤代碼（`network`、`refused`、`server`、`conflict`、`busy`、`download`⋯），
以及請求等待的時間。完整清單和每個事件的意思，請見
[`lib/insights/vocab.go`](../lib/insights/vocab.go) 的 `Vocabulary`；hub 和實例會拒絕其他事件、屬性或值。
絕不記錄：是誰做的（沒有使用者、帳號、瀏覽器或裝置的 ID）、提示詞、訊息、回答、檔名或路徑、
repository、工作階段標題、網址、位址、token 或錯誤訊息的文字。

聊天頁每 30 秒和頁面被隱藏時，把事件送到自己的實例（`POST /insights`，在 hub 的框架裡時經過 hub
的代理）；實例加上它看到的 agent 狀況，按日期計數，每 5 分鐘用和其他事件一樣的簽章送到它的 hub
（`insights.batch`）。沒有 hub 的實例什麼都不保留，並告訴聊天頁停止傳送。hub 頁面把自己的事件直接送到
hub。hub 在資料庫裡依 UTC 日期保留計數 90 天。除非你開啟[向組織回報](#向組織回報)（送出每天的計數），否則不會送到其他地方。

![hub 設定的 Insights 分頁：會保留什麼、絕不保留什麼、存在哪裡，以及開啟中的 Keep insights 開關](screenshots/hub-settings-insights.png)

hub 設定裡的 **Insights** 可以關閉它（預設開啟）。關閉時，hub 會丟掉頁面和實例送來的內容並告訴它們：
頁面停止傳送，每個實例也會丟掉它記錄的內容，直到 hub 重新接收（實例每次送批次時都會再問一次）。
已保留的計數會留到滿 90 天。6.5 之前的 hub 沒有這個功能，它的實例什麼都不保留。

<a id="向組織回報"></a>

### 向組織回報

組織想了解大家怎麼使用 Tendyard 時，會執行一個[收集服務](stats.zh-TW.md)，並給每個人一個連結。把連結貼到 hub 設定的
**Organization** 分頁，會先顯示誰會收到、記在哪個名字下，以及實際送出的格式；你開啟之前不會送出任何東西。開啟後，hub 在每一天（UTC）
結束後回報那天的數字：花費、token、工作時間、任務數和功能使用次數，絕不包含提問、回答、專案、檔案、主機名稱、帳號或金鑰。
**Stop** 會停止回報，**Stop and erase what was sent** 還會請收集服務清除你的數字。詳細說明請見[開啟回報](stats.zh-TW.md#開啟回報)。

### 版本

![agent 執行的 Tendyard 版本、所在的主機，以及怎麼更新較舊的](screenshots/hub-versions.png)

滑鼠或焦點移到一列上，名稱旁會顯示實例執行的 Tendyard 版本（`v2.0.0`）；桌面上開啟的 agent 上方那一列則一直顯示。
比 hub 舊的版本會一直顯示在列上，並標上 **older**：hub 對所有實例都提供它自己版本的聊天介面（見[限制](#限制)），
所以這些就是該更新的實例。滑鼠移上去可以看到兩邊的版本。比 hub 支援的最舊版本 5.20.0 還舊的，不論 hub
是哪個版本，都改標 **unsupported**：hub、它的 launcher 和 `join` 已經不再處理這種實例需要的東西，請先更新它。開發版本（`0.0.0-dev`，或 release 之後用
`make build` 建置出的版本，例如 `2.0.0-21-g61be34f`）無從比較：不會標上 older；hub 本身是開發版本
時，也不會標記任何實例。hub 目前沒在追蹤的 agent（已停止、連不到或連線中）以淡色顯示它最後一次
執行的版本，不加標記。更新並重新啟動之後，Tendyard 一回來，那一列就會顯示新版本。

Usage 最下方的 **Versions** 卡片依版本統計 hub 正在追蹤的 agent 和它們所在的主機，並寫出有幾個比
hub 舊。下方再依 agent 類型和版本統計各 agent 的 CLI（見[更新 agent 的 CLI](#更新-agent-的-cli)）。

#### 從 hub 更新

主機允許的話，Tendyard 會在 hub 要求時自行更新。在那一列的 **⋯** 選單選 **Update Tendyard…**，
會先請你確認。預設會等 agent 閒置才更新：手上的任務做完，也沒有核准、提問或計畫在等回覆。
**Update now** 不等，會直接中斷正在跑的任務。Tendyard 下載符合主機作業系統和架構的最新正式版，用
該版的 `checksums.txt` 驗證後安裝，依指定的方式等待，再像
[`agentapi restart`](cli.zh-TW.md#agentapi-restart) 一樣原地重新啟動。同一台主機上的 Tendyard
共用一個 binary：第一個負責替換，其他的只要重新啟動。

重新啟動之前，Tendyard 會用自己的設定以 `agentapi server --validate` 執行新程式。新程式用這些設定
無法啟動時（有它不接受的旗標或 agent），Tendyard 會繼續服務，更新則以失敗結束並說明原因。

更新期間，那一列會顯示進度：檢查中、下載中、等任務結束、重新啟動中。還在等任務結束時，可以用
**⋯** 選單的 **Cancel the update**，或開啟的 agent 上方那一列的 **Cancel** 取消。更新失敗時會標示
出來；滑鼠移上去可以看到錯誤，或再開一次 **Update Tendyard…** 查看並重試。Tendyard 回來之後，那一列
就會顯示新版本。

**Versions** 卡片上的 **Update the older ones**，會一次替所有比 hub 舊、又能這樣更新的已連線 agent
送出更新；同一台主機上的 Tendyard 會自己輪流。送出前會先確認，並寫出有幾個會開始新的工作階段。之後
卡片會寫出送出了幾個，以及哪些 agent 無法更新、原因是什麼。

每台主機需要：

- **允許更新。** 預設不接受 hub 的更新，每台主機要開啟一次：在 `~/.agentapi/config.yaml` 加上
  `allow-update: true`，或加入 hub 時用 `agentapi hub join … --allow-update`。Tendyard 啟動時才會讀
  這個設定，所以要重新啟動一次（`agentapi restart --all`）。在那之前，選單項目會註明這台主機關閉了
  更新，點開的對話框附有要加的那一行。
- **binary 所在目錄的寫入權限。** Tendyard 替換的是自己的 binary（會先解析 symlink），而且從不執行
  `sudo`。binary 放在 root 擁有的目錄（例如 `/usr/local/bin`）時就無法替換，選單項目會註明需要一次性
  設定，點開的對話框附有指令：把 binary 搬到你的 `~/.local/bin`，原處改放 symlink。binary 在
  `/usr/local/bin` 時：

  ```bash
  mkdir -p ~/.local/bin && cp /usr/local/bin/agentapi ~/.local/bin/agentapi \
    && sudo ln -sf ~/.local/bin/agentapi /usr/local/bin/agentapi
  ```

- **狀態資料庫，才能保留完整的對話。** 使用狀態資料庫的 Tendyard 重新啟動後會保留對話和 agent 的
  工作階段，並接著送出佇列中的訊息。每個實例預設都有狀態資料庫（見[步驟 3](#3-讓每台主機的-agentapi-加入)）。
  關閉狀態資料庫（`--state-db off`）時，agent 會接續自己的工作階段（Claude Code、Codex 和 Pi），
  對話從工作階段的紀錄讀回，但佇列中的訊息和在聊天介面選擇的設定會重新開始，對話框會說明。

#### 手動更新

在那台主機上：

- 執行 `sudo agentapi update --restart`，更新 binary 後，這台主機的 Tendyard 會原地重新啟動到
  新版（binary 屬於你自己時不必加 `sudo`）。
- 想讓之後都能從 hub 更新，就加上 `--allow-update`，它會先把 `allow-update: true` 寫進設定檔。

#### 更新 agent 的 CLI

開啟的 agent 上方那一列會在 agent 旁顯示它 CLI 的版本（`Claude Code 2.1.302`），以它的 Tendyard 回報的為準；
清單的一列和 agent 卡片則在滑鼠移上去時顯示。有更新指令的 CLI（Tendyard 直接啟動的 Claude Code、Codex、Pi 和 Antigravity CLI），
Tendyard 會在允許更新的主機上（也就是上面的 `allow-update: true`）更新。

那一列 **⋯** 選單的 **Update <agent>…** 會先請你確認，就像 **Update Tendyard…**。Tendyard 會立刻
執行 CLI 自己的更新，再於同一個工作階段把 agent 重新啟動到新版：預設等 agent 閒置，**Update now**
則立刻重新啟動並中斷任務。CLI 原本就是最新版時，agent 不會重新啟動。那一列會顯示進度（更新中、等
任務結束、重新啟動中）；等待期間，選單的 **Cancel the <agent> update** 可以取消重新啟動（已安裝的
新版會留著，agent 下次啟動時就會用它）。更新失敗時會標示出來，並附上安裝程式的錯誤。

**Versions** 卡片上的 **Update the older agents**，會更新所有已連線、CLI 比 hub 看到的同類型
最新版舊、又能這樣更新的 agent。送出前會先確認，接著一次只更新一個：前一個安裝完，再隔 2 秒才
換下一個，因為安裝程式從 npm 和 GitHub 下載，那裡會限制頻率。**Stop after this one** 會在目前這個
之後停止。最後卡片會寫出更新了幾個、哪些失敗以及原因，還有哪些無法更新（主機關閉了更新，或
Tendyard 無法更新那個 CLI）。

<a id="清單"></a>

### 清單提供各 agent 的狀態與操作

![清單會顯示的每種狀態，最上方是釘選的主機](screenshots/hub-list.png)

每一列顯示 agent 的名稱（`--name`，預設為工作目錄名稱）、它在等
什麼或在做什麼、多久以前、agent 和主機；也會顯示不是空的佇列、最近 24 小時的花費和工作時間（見
[花費](#花費)、[工作時間](#工作時間)），以及超過 60% 的用量限制。Tendyard 正在更新或更新失敗時，
會另起一行顯示（見[從 hub 更新](#從-hub-更新)）。[釘選](#釘選)的主機排在最前面，順序由你決定。同一個
[群組](#群組)內，各列依下表的狀態順序排列，同狀態再依名稱排序；改用[最近變動](#最近變動)時，
則先排有過任務的，再依各列最近一次變動排序；打開[依主機](#依主機)時，兩種排序都會把同一台主機的 agent 放在一起。
每種狀態是一隻小芽，表情或標記各不相同，不靠顏色也看得出來。牠平常不動，狀態改變時跳一下；裝置設定為減少動態
效果時則不跳：

| 小生物 | 第二行開頭 | 意思 |
| --- | --- | --- |
| 橘色、驚訝、帶 ! | Approval、Question、Plan | 有請求在等你回覆；這一行會顯示內容 |
| 橘色、驚訝、帶 ! | Login | 要先在它的主機上登入，agent 才能工作 |
| 橘色、驚訝、帶 ! | Usage limit | 用量限制停下了回合；佇列中的訊息等重置後才送出 |
| 藍色、微笑、帶星光 | Working | agent 正在處理顯示的任務 |
| 藍色、微笑、帶星光 | Retrying | 回合因 API 錯誤（例如 502）失敗，Tendyard 會自己再試；這行顯示狀態碼和第幾次 |
| 綠色、瞇眼笑、帶勾勾 | Finished | 上次有人查看這個 agent 之後，有任務結束了 |
| 淺綠色、瞇眼笑 | （它的標題） | 閒置，30 分鐘內剛完成（已看過） |
| 米色、睡著、帶 z | （它的標題） | 閒置 |
| 米色、睡著、帶劃線標記 | Muted | 它需要你處理，但你把這件事靜音到它改變為止（見[靜音會隱藏提醒，直到 agent 等待的事改變](#靜音)） |
| 虛線輪廓、嘴巴是三個點 | Connecting | hub 正在開啟或重新開啟它的摘要串流 |
| 灰色、葉子垂下、叉叉眼、帶紅色 × | Unreachable | hub 已經 10 秒連不到它；這一行會說明原因 |
| 灰色、葉子垂下、叉叉眼、帶方塊 | Stopped、Exited | Tendyard 已停止（或連不到時錯過三次 heartbeat），或它的 agent 已結束、Tendyard 也已放棄重新啟動 |

搜尋（**/**）會比對名稱、群組、標題、主機、agent 或版本中的任何字詞。搜尋框下方的標籤可以顯示
全部，或只顯示需要你、工作中、已完成未讀、離線的 agent。hub 監看的 agent 不只一種時，下面會多一排
標籤用來挑 agent：Claude Code、Codex、Pi、Antigravity CLI，其他的歸在 **Other**（`native-demo`，或還沒回報是哪種 agent 的實例），hub 有監看的種類才會出現。可以同時選好幾個，
符合任一個就顯示；再點一次取消，或點 **Any agent** 全部清掉。agent 要同時符合搜尋、狀態和其中一個
選取的 agent 才會顯示。每個標籤
的數量是另一排篩選後的結果，也就是點下去會看到的筆數；搜尋不影響這些數量。清單篩到沒東西時，
**Show all** 會把三者一起清除。每個瀏覽器會記住選了哪些 agent。一排標籤比清單寬時，可以用手指滑、在上面轉滑鼠滾輪，
或按那一端的箭頭。

![清單篩選成需要你處理的 Claude Code 和 Codex agent](screenshots/hub-agent-filter.png)

頁首顯示 hub 的串流是否連線中，以及共有幾個 agent；分頁的標題和圖示會顯示需要你處理的數量，釘選的
分頁也看得到。這條串流和聊天介面一樣會重新連線，45 秒沒有動靜就視為斷線（hub 每 15 秒送一次 heartbeat）。

「Finished」依據 agent 的未讀標記，這個標記由該 Tendyard 的所有用戶端共用：在 hub 或它自己的聊天
介面開啟，各處都會變成已讀。

每一列的狀態由 hub 判斷。hub 更新後仍開著的舊頁面，遇到不認得的狀態會顯示 Unknown 和帶問號的灰色小芽；重新整理
頁面即可。

<a id="閒置與已停止"></a>

### 久沒動靜的 agent 會收起來

一段時間沒有新動靜的 agent 會移到清單最後的 **Idle and stopped** 區，這一區預設收合：停止滿一天的，以及閒置或
[靜音](#靜音)滿三天的。點標題可以展開，瀏覽器會記住。只要有任何變動，agent 就會回到原本的位置。打開
[依主機](#依主機)時，主機上的 agent 全都沒動靜，才會整台移過去。[釘選](#釘選)的主機不會移過去；篩選或搜尋時，
符合的 agent 不論在哪一區都會顯示。

### 群組

![手機上一列的選單：Pin to top、群組、新群組和 Forget](screenshots/hub-phone-menu.png)

可以依客戶、專案或主機，把實例分成自己的群組。每一列最後的 **⋯** 可以把實例移到某個群組、
**New group…**（新群組）或 **No group**（不分組）。同一個選單也能釘選（見[釘選的主機會留在清單最上方](#釘選)）、靜音
（見[靜音會隱藏提醒，直到 agent 等待的事改變](#靜音)）、更新 Tendyard（見[從 hub 更新](#從-hub-更新)），以及移除已停止的實例
（見[用網址加入實例，移除不再需要的項目](#加入與移除實例)）。群組保存在 hub 上，所以手機和桌面看到的一樣；實例自己的
事件不會改動它所屬的群組。hub 拒絕或沒收到的變更（群組、釘選、靜音、移除）不會生效，並以通知
說明原因。

有了群組之後，清單會依名稱為每個群組加上標題，沒有分組的實例排在最後的 **Ungrouped** 底下，
打開[依主機](#依主機)時也一樣；[最近變動](#最近變動)的排序不顯示群組標題。
標題會顯示群組裡的實例數，並以琥珀色顯示需要你處理的數量，所以收合的群組仍然看得到。點標題可以收合或展開；每個瀏覽器各自記住收合了哪些群組。
鉛筆圖示可以為群組改名，裡面的實例會一起移過去。群組名稱最多 40 個字元；群組裡沒有實例時就會消失。

### 最近變動

![依 agent 最近一次變動排序的清單：釘選的在最上方，其他的沒有群組標題，最近的排最前面](screenshots/hub-recent.png)

搜尋框旁的切換鈕決定清單的排序。**Groups** 是預設的排序，也就是上面說的：在每個群組內，需要你處理的
排最前面。切換鈕旁的[依主機](#依主機)開關會把同一台主機的 agent 放在一起，兩種排序都能用。
**Recent changes** 則把[釘選](#釘選)以外的實例排成一個清單，不分群組：先排有過任務的（正在執行、
已完成或以前跑過），再排還沒有任務的和靜音的，兩部分各自依最近一次變動排序。所以沒在用的 agent 剛重新
連上，也不會把其他的擠下去。這時每一列顯示的是它多久以前變動，有空間時也會標出所屬的群組。篩選和
搜尋在每種排序下都有效，`j`、`k` 也依畫面上的順序移動。agent 有變動時，各列會跟著換位置，開啟中的那一個仍保持選取。每個瀏覽器
各自記住排序。

下列情況算是變動：狀態改變（需要你、開始工作、完成、閒置、停止，或 hub 連不到、又連上它）、新的任務、
開始等新的事（請求、登入、用量限制）、標題改變，以及佇列、Tendyard 或 agent CLI 的更新和版本的變化。下列則不算：heartbeat、
有人做的操作（群組、釘選、靜音、讀過已完成的任務）、花費、工作時間和用量數字、agent 工作中送出的
訊息，以及斷線後 10 秒內又接回的摘要串流。

hub 會記錄每個實例最近一次變動的時間（`changed_at`）並保存在檔案中，所以重新啟動 hub 不會打亂清單的
順序。新實例的這個時間，就是 hub 第一次看到它的時候。

### 依主機

![依主機、依群組：釘選的在最上方，接著每個群組裡每台主機一張卡片，每個 agent 一個分頁，下方是選取的那一個](screenshots/hub-machines.png)

一台主機常在同一個目錄跑兩三個 agent（Claude Code、Codex、Pi），各列看起來幾乎一樣。排序切換鈕旁的
**By machine** 開關會把同一台主機的 agent 收進一張卡片，兩種排序都能用；每個瀏覽器各自記住開關。卡片
第一行只放主機名稱，太長時會換行，不會截掉；多數主機名稱共同的開頭（例如 `coder-<user>-`）會淡化，
讓後面能分辨主機的部分比較醒目。

主機名稱下方，每個 agent 有一個分頁，上面是它的圖示和表示狀態的圓點：需要你處理是琥珀色、工作中是
藍色、完成未讀是綠色、靜音、已停止或閒置是灰色、連不到是紅色。閒置的 agent 完成後 30 分鐘內（不論看過沒有），圓點是綠色空心圈，剛跑完的 agent 一眼就看得出來；還沒執行過（沒有任務，這週 hub 也沒看到它工作）時，圓點是灰色空心圈，所以不看名稱也知道狀態。選取的分頁會另外寫出簡短
名稱（Claude、Codex、Pi），其他分頁把滑鼠移上去就會顯示。分頁固定依 agent 種類排列，不隨狀態移動。
分頁旁邊是這些 agent 共通的資訊：Tendyard 版本和最近 24 小時的花費合計。卡片只顯示一個 agent 時
（主機上只有一個，或篩選後只剩一個），分頁會改成單純的標籤，花費也只在下方顯示一次。分頁下方只顯示
一個 agent：它在等什麼或在做什麼、多久以前，以及花費、工作時間、佇列或用量限制；主機名稱沒有包含
目錄名稱時會顯示目錄名稱，卡片裡各 agent 版本不同時也會顯示版本。點這一塊就會開啟
那個 agent，它的 **⋯** 選單和清單裡的一列相同：釘選、靜音、群組、更新、移除。點分頁會直接開啟那個
agent，和點一列一樣。

在 **Groups** 排序下，群組照舊，同一個群組內最需要你處理的 agent 所在的主機排前面，同狀態再依名稱排序。
同一台主機的 agent 分在不同群組時，每個群組各有一張卡片，只放那個群組的 agent。清單旁開啟的 agent 在
這台主機上時，卡片就顯示它；否則顯示這張卡片上次選的分頁（瀏覽器會記住，重新整理後也在），都沒有就
顯示最需要你處理的那一個。

![依主機、依最近變動：每台主機一張卡片，最近有變動的主機排最前面](screenshots/hub-machines-recent.png)

在 **Recent changes** 排序下，沒有群組標題：每台主機一張卡片，依[最近變動](#最近變動)各列的順序，
agent 最近有變動的主機排最前面，卡片標題會寫出那次變動是多久以前。清單旁開啟的 agent 在這台主機上時，
卡片就顯示它；否則只要你是在卡片最近一次變動之後選的分頁，就顯示那個分頁；都不是就顯示最近變動的
agent。所以選的分頁會一直保留，直到這台主機上有新的變動，卡片才改顯示變動的那一個。下方那一塊會標出
agent 所屬的群組和它最近一次變動的時間，和最近變動的各列一樣。這個排序下選的分頁和 **Groups** 下的分開記。

`j`、`k` 在卡片之間移動，停在卡片顯示的 agent 上；按 ← 和 → 可以在原處換成同一張卡片的其他 agent，
但不會開啟，按 `Enter` 才開啟。焦點在分頁上時，← 和 →（以及 `Home`、`End`）在分頁之間移動，按 `Enter`
開啟。

兩種排序下，[釘選](#釘選)的主機都以卡片排在最上方，沒有回報主機的 agent 則自己占一列。篩選和搜尋
套用在每個 agent 上：卡片只為符合的 agent 顯示分頁，一個都不符合時整張卡片就不顯示；搜尋也會比對主機
名稱。只有一個 agent 的主機就只有一個分頁。區段標題算的是 agent 數量，不是主機數量。關掉
**By machine** 時，釘選的主機以下，兩種排序都是每個 agent 一列。

<a id="釘選"></a>

### 釘選的主機會留在清單最上方

在 agent 的 **⋯** 選單選 **Pin machine to top**，就會把它的主機連同上面所有的 agent 固定在清單最上方的
**Pinned** 區，每種排序都一樣；[主機卡片](#依主機)上的圖釘按鈕也有同樣的作用。之後在這台主機上啟動的 agent
會一起釘選。新釘選的排在最後。同一個選單的 **Move up**、**Move down** 會讓主機越過清單上顯示的上一台或
下一台釘選主機，**Unpin machine** 則取消釘選。按 `p` 可以釘選或取消釘選焦點所在那一列的主機。沒有回報
主機的 agent 則單獨釘選。

釘選的主機只出現在這一區，不會在 agent 的群組或下方最近變動的清單裡重複出現。有好幾個 agent 的主機會顯示成
一張卡片，每個 agent 一個分頁，[依主機](#依主機)關掉時也一樣；只有一個 agent 的主機這時是一列，名稱後面有圖釘圖示。
兩者都會標出 agent 所屬的群組。這一區的標題顯示 agent 數量和需要你處理的數量，也能像群組一樣收合。下方其餘的部分也會加上標題：
各個群組和 **Ungrouped**，或是 **Recent changes**。篩選和搜尋對釘選的主機同樣有效：不符合的 agent 會隱藏，一個都不剩時，這一區就會消失。

釘選和群組一樣保存在 hub 上，所以每個瀏覽器看到的釘選和順序都相同。釘選、取消釘選和調整順序都不算
[最近變動](#最近變動)。移除主機上最後一個 agent 時，釘選會一起刪除。6.7 之前的 hub 是逐一釘選 agent：更新後，
原本釘選的 agent 所在的主機會變成釘選。

<a id="靜音"></a>

### 靜音會隱藏提醒，直到 agent 等待的事改變

![靜音的一列：它在等什麼，但不再打擾你](screenshots/hub-muted.png)

agent 可能在等一件你短期內不會處理的事，例如在一台你不會用它的主機上等登入。在它的 **⋯** 選單選
**Mute until it changes**，就會把它移出需要你處理的項目：不再計入 **Need you**、群組徽章、分頁標題
和收件匣，也不發通知。這一列仍然保留，以灰色和劃掉的鈴鐺顯示它在等什麼。靜音只維持到這件事改變為止：
agent 登入了，或改為等別的事（另一個請求、用量限制），就會重新計入。同一個選單的 **Unmute** 可以
提早結束靜音。和群組一樣，靜音保存在 hub 上。

<a id="開啟實例"></a>

### 透過 hub 的聊天代理開啟實例

![在清單旁開啟的 agent，核准正等著回覆，上方的列有同一台主機的 agent](screenshots/hub-instance.png)

點選一列或一張卡片，就會在清單旁開啟這個 agent 的聊天介面：聊天介面的功能在這裡都能用，包括回覆
請求。上方的列顯示 agent 的狀態、agent、主機和 Tendyard 版本，也放著聊天介面自己的搜尋、終端機和
Explorer 按鈕。這台主機上還有 hub 監看的其他 agent 時，不論清單用哪種排序，這一列都會為每個 agent
放一個按鈕：圖示和[依主機](#依主機)的分頁一樣帶著狀態圓點，開啟中的那個會標出來。點另一個就在原處開啟它，
不必回到清單，就能在同一台主機的 Claude Code 和 Codex 之間切換。
hub 會讓最近開啟的幾個 agent 保持載入（四個，手機上兩個），所以回到其中一個會立刻顯示，不必重新載入聊天介面。
收在後面的聊天介面不占用連線：切走幾秒後，它會關閉事件串流和終端機，切回來時再取得這段期間變更的部分
（見[連線與快取](chat-ui.zh-TW.md#連線與快取)）。清單的狀態、標記和提醒來自 hub 自己的串流，所以仍會跟著每個 agent。
頁面開著時 hub 若以另一個版本重新啟動，會跳出提示，讓你重新載入頁面（**Reload**）。之後頁面若用到還沒載入、
新版本也已經沒有的部分，就會自己重新載入；如果會弄丟你打到一半的文字，則先問你。在重新載入之前，先前保留的
每個聊天介面會在你下次開啟時載入新版本，正在看的那個則維持原樣（草稿也還在），等你切走再切回來才重新載入。

**New tab** 會單獨開啟聊天介面，**×** 會回到收件匣，從 Issues 開啟的 agent 也會越過 Issues 直接回到收件匣；
**Esc** 則是往回一層（從 Issues 開啟的 agent 會先回到 Issues）。清單最上方的 hub 標誌在任何地方都能回到收件匣。每開啟一個 agent 都會在
瀏覽紀錄新增一頁，所以「上一頁」會回到前一個 agent，從第一個再往前則回到你開啟它的頁面；**×** 會越過這些頁面，直接回到收件匣。網址會記住目前的 agent（`#<id>`），重新整理或從書籤開啟都會回到同一個。
Tendyard 正在更新時，上方那一列也會顯示進度，還在等任務結束時附有 **Cancel**（見[從 hub 更新](#從-hub-更新)）。

### 我的最愛

![Hub settings：我的最愛，每一項都有自己的按鈕](screenshots/hub-settings-favorites.png)

我的最愛是你常送出的提示，保存在 hub 上。標題列的齒輪按鈕會開啟 **Hub settings** 的
**Favorites** 分頁（其他分頁是 [Providers](#模型供應商)、[Accounts](#登入憑證)、[GitHub](#github-設定)、[Machines](#主機)、[Push](#推播)、[Insights](#使用情形)、[Tasks](#任務) 和 [Organization](#向組織回報)），列出所有項目，可以新增、編輯、刪除和上下移動。每一項有一段最多 20,000 字的提示，
以及最多 100 字、可省略的標題；沒有標題時，以提示的第一行當名稱。hub 最多保存 100 項。每次修改都
會立即儲存，登入這個 hub 的每個頁面也會跟著更新，所以手機和桌機看到的我的最愛都一樣。**Undo** 可以
救回最後刪除的那一項。在編輯區裡，⌘/Ctrl+Enter 儲存，**Esc** 取消。

![從 hub 開啟的 agent，輸入框的 ☆ 選單](screenshots/composer-favorites.png)

在 hub 開啟的 agent 聊天介面裡，輸入框的 **☆** 會列出我的最愛，每一項附上一行提示內容。選一項就會
把它插入訊息，但不會送出：訊息是空的，就直接換成這一項；訊息已有內容，就接在最後成為獨立的一段，
游標停在它後面。按 Ctrl/⌘+Z 可以把它拿掉。超過七項時會出現搜尋框，在清單上直接打字也會輸入到搜尋框。
**Manage favorites…** 會開啟 hub 設定的我的最愛區。還沒有任何一項時選單照樣出現，裡面只有這個連結。
單獨開啟的聊天介面（新分頁，或 Tendyard 自己的網址）沒有 ☆。

### 模型供應商

![Hub settings：Providers 分頁，列出兩個供應商的端點、模型、金鑰狀態、用量和健康度，以及其中一個的模型價格](screenshots/hub-settings-providers.png)

hub 會替每台向它回報的主機保存[模型供應商](providers.zh-TW.md)：Claude Code 和 Codex
的工作階段可以換用的端點，例如 LiteLLM gateway。**Hub settings** 的 **Providers** 分頁列出所有
供應商，可以新增、編輯和刪除。每個供應商有 ID（小寫英文字母、數字、`-` 和 `_`）、可省略的名稱、
base URL、可省略的 Anthropic base URL、API 金鑰，以及它提供的模型；沒有填模型時，各實例會向
供應商的 `<base_url>/models` 查詢。hub 最多保存 50 個。金鑰只能寫入：頁面只顯示供應商有沒有金鑰，
只有在供應商 ID 與端點都不變時，編輯器金鑰欄留空才會保留原本的金鑰；更改任一端點後都要重新輸入金鑰，
勾選 **Remove the key** 則移除。ID 新增後就不能更改。保存時會帶上清單的 revision，如果另一個分頁在你開啟
這個分頁後已經保存，你保存時會回報衝突，而不是覆蓋那個分頁的變更。

![按下 Check connection 之後的編輯器：供應商回了六個模型，其中兩個已選取](screenshots/hub-settings-provider-check.png)

編輯器裡的 **Check connection** 會由 hub 向供應商查詢模型，用你輸入的金鑰；沒輸入時，只有端點未變才會用
hub 保存的金鑰。結果會顯示花了多久、列出幾個模型，失敗時則說明原因（金鑰被拒、更改端點後沒有輸入金鑰、
網址底下沒有 API、hub 連不到供應商）。結果只適用於送檢查時的欄位，不會套用在等待期間所做的修改上。
點選模型就只提供選取的那些；一個都沒選時提供全部。

每個向 hub 回報的實例會在啟動時和之後每分鐘向 hub 取得供應商，請求以所在主機的金鑰簽章；
回應含有金鑰，以從那台主機的金鑰衍生的金鑰加密（AES-256-GCM），所以即使透過一般 HTTP 連線，金鑰也不會以
明文在網路上傳送，別台主機的金鑰也打不開。另有證明會把回應綁定到這次請求的 nonce，避免觀察者重播舊的供應商清單。變更會在
一分鐘內出現在聊天介面。在主機上，自己設定檔裡的供應商和 hub 的 ID 相同時，以設定檔的為準。

有 agent 回報供應商之後，分頁裡每個供應商都會多一行，寫出 agent 用了它多少：最近 24 小時和 7 天的
token 與金額（或 **no price**），算法和 [Providers 卡片](#供應商用量)相同；沒有用到時寫
**No calls in the last 7 days**。過去一小時有 agent 呼叫過的供應商，會再多一行，寫出它透過各實例的
[供應商代理](providers.zh-TW.md)回應得如何：呼叫次數、失敗的比例、收到第一個 byte 的時間中位數，以及最後
一次錯誤和發生時間，加總 hub 追蹤的所有實例（摘要裡的 `provider_health`）。供應商呼叫失敗時（最近一次呼叫
失敗，或這一小時有一半失敗），這一行會變成琥珀色；滑鼠移上去可以看到完整的數字。

hub 用 OpenRouter 的牌價替供應商的模型定價（[價格](providers.zh-TW.md#價格)），各實例就用這些
價格計算送往供應商的呼叫。有供應商時，hub 每天取得一次 OpenRouter 公開的清單（不需要金鑰），按下分頁上方的
**Refresh prices** 也會重新取得；最後拿到的清單存在資料庫裡，離線時照樣能定價。更新時，
沒有定義模型的供應商也會用自己的金鑰列出模型。每個供應商底下的 **Prices** 可以展開模型：每個模型
每百萬 token 的價格（輸入 / 輸出；滑過可看快取的價格），以及價格來自哪個 OpenRouter 模型，依名稱對應的
標 **auto**，手動選的標 **picked**。**Change** 會開啟選擇器，從模型名稱開始搜尋 hub 保存的清單，另有
**No price** 和 **Automatic**（回到依名稱對應）。選了就跟編輯器一樣帶著 revision 保存整份清單。清單下方
有一行說明價格是什麼時候的，上次更新失敗時也會寫出原因；這時 hub 會沿用原本的價格。

每台加入 hub 的主機都拿得到這些金鑰：有任何一台主機金鑰的人都能取得。存到 hub 的金鑰，必須是你願意交給
每一台這類主機、也願意交給每個用這個供應商的 agent 的金鑰。

### 登入憑證

![Hub settings 的 Accounts 分頁：一個 Claude Code token，兩台主機已取得；一個 Codex token，41 天後到期](screenshots/hub-settings-accounts.png)

沒有瀏覽器的主機要一台一台開終端機登入，很麻煩。**Hub settings** 的 **Accounts** 分頁讓你只做一次：
在自己的電腦產生登入 token，輸入到這裡，再選擇哪些主機可以拿到。預設一台都不選。一分鐘內，那些主機上
正在等待登入的 agent 就會自己啟動。

- **Claude Code：**`claude setup-token` 會印出有效一年的 token，需要 Pro、Max、Team 或 Enterprise 方案。
  用這種 token 時，Claude Code 沒有 claude.ai 連接器和 Remote Control，也可能不會回報帳號的
  [用量上限](#用量上限)。
- **Codex：**在 ChatGPT 的 [Access tokens](https://chatgpt.com/admin/access-tokens) 頁面建立 access token，如果要選
  scope，只選 **Codex**；表單裡列有步驟。只有 ChatGPT Business 和 Enterprise 工作區才有，有效多久由你決定。頁面打不開時，
  要先請工作區擁有者在 [Permissions & roles](https://chatgpt.com/admin/permissions) 允許 access token 和在本機使用 Codex
  （見 [OpenAI 的說明](https://learn.chatgpt.com/docs/enterprise/access-tokens)）。

agent 自己的登入永遠優先：Tendyard 會先問 CLI，只有 CLI 說尚未登入時才用這個 token。只有 `default`
[帳號](agents.zh-TW.md#帳號)會用；你另外新增的帳號仍然等待自己的登入。一台主機上，每種 agent 只能拿一個 token。

hub 無法從 token 看出期限，所以要填入它有效的最後一天。到期前五天起，收件匣會提醒你；過了那一天，hub 就不再派送。
要更換 token，編輯那一項並輸入新的。Anthropic 或 OpenAI 拒絕 token 時，agent 上會顯示
**didn't accept the login token**，5 分鐘後或你換了 token 之後會再試。

取消選取主機或刪除這一項，hub 就停止派送。已經在用它的 agent 會用到重新啟動為止，token 本身也仍然有效：
如果外洩了，請到 Anthropic 或 OpenAI 撤銷。

只有[擁有自己金鑰](#主機)的主機可以選，因為任何一台有共用密鑰的主機都能冒用別台的名義來要。撤銷主機的金鑰時，
也會收回它的 token。token 和[供應商](#模型供應商)一樣，以主機的金鑰加密後才在網路上傳送，hub 的頁面和 API 也不會
再顯示它。和供應商的金鑰不同，使用它的 agent 讀得到它：只選你放心把帳號交給那上面 agent 的主機。

### 主機

![Hub settings 的 Machines 分頁：hub 仍接受共用密鑰，有一台主機在用；兩台主機有自己的金鑰，其中一台有回報用量，一台仍用共用密鑰，有 Give own key 按鈕，一台已撤銷](screenshots/hub-settings-machines.png)

hub 設定裡的 **Machines** 列出每台加入的主機：**Own key**（附金鑰的指紋、核發時間，以及主機最後一次用它
簽章的時間）、**Shared secret**（過去一天內用 6.1 之前架設的 hub 的共用 secret 送來請求的主機）或
**Revoked**。最上面一行說明 hub 是否仍接受共用 secret，以及有幾台主機還在用。

- **Give own key** 讓主機從共用 secret 改用自己的金鑰，不必登入那台主機；**Give N machines their own key**
  一次處理所有可以換的主機。上面的實例和 launcher 不會中斷，幾秒內就改用新金鑰簽章。不能這樣換的主機會顯示原因
  （見[讓主機改用自己的金鑰](#讓主機改用自己的金鑰)）。
- **New join code** 產生一組加入碼，給還沒加入的主機，或還在用共用 secret 的主機。加入碼只能用一次，
  一小時內有效。主機那一列的 **Join code** 產生只限那台主機使用的加入碼，例如主機重新架設後要給它新的金鑰。
- **Revoke…** 會再確認一次，然後立刻拒絕那台主機的金鑰：它的事件、供應商同步和 launcher 的請求。
  hub 會繼續追蹤已經在讀的實例；要停止就把它們移除。替那台主機產生的加入碼可以讓它換一把新金鑰重新加入。

在主機上，`agentapi hub rotate` 會用目前的金鑰簽章，換一把新的金鑰，舊的立刻失效。它和 `join`
一樣把新金鑰套用到執行中的 Tendyard，launcher 則從設定檔讀取。

launcher 有回報用量的主機，會顯示最後一次回報的時間（**usage reported**）。hub 只接受用這台主機自己的
金鑰簽章的回報，不接受共用密鑰。

### GitHub 設定

![Hub settings：hub 的 GitHub App、安裝在哪些帳號、可存取哪些 repo](screenshots/hub-settings-github.png)

**Hub settings** 的 **GitHub** 分頁顯示 hub 的 GitHub App：[Issues](#issues) 靠它列出 issue，job 也以它
的身分推分支、開 PR。在 Issues 頁上，**Issues** 旁的 App 名稱，以及 repo 選單最下面的
**GitHub settings…**，也會開到這裡。分頁上有 App 的名稱（連到它在 GitHub 的頁面）和擁有它的帳號或組織；
下面列出安裝了 App 的每個帳號，附上大頭貼、**All repositories** 或選了幾個 repo，以及前幾個 repo 的名稱。
hub 的頁面重新顯示時，這個分頁和 Issues 頁都會再讀一次，所以從 GitHub 切回來就看得到改動。

App 要求 Contents、Pull requests、Issues 和 Workflows 的讀寫權限。GitHub App 沒有 Workflows 時，
GitHub 會拒絕它推送修改 `.github/workflows/` 的提交，所以 job 也能修改 CI：合併前請先檢查這類修改，
因為從 repo 自己的分支開的 PR，會帶著 repo 的 secret 執行 workflow。App 沒有 Workflows 時，
它的 job 拿到的 token 也沒有，hub 會在 log 裡為每個 repo 提醒一次，GitHub 也會拒絕這類推送。
請在 **App settings on GitHub**（Permissions & events、Repository permissions）加上
**Workflows: Read and write**，再到每個安裝處接受新的權限；hub 一小時內會再次要求這項權限。

- **Choose repositories** 在新分頁開啟 GitHub，可以把 App 裝到其他帳號，或改選已安裝帳號的 repo。帳號旁的
  **Change** 直接開到那個帳號的安裝設定。
- **App settings on GitHub** 開啟 App 的設定：名稱、權限，以及 **Delete GitHub App**。
- **Reconnect…** 從 hub 的 `/github/connect` 建立新的 App，可以建在你的帳號或組織底下（目前的 App
  屬於組織時，預設就是那個組織）。GitHub 把新 App 交回來之前，hub 照常使用目前的 App，所以在 GitHub
  上取消不會有任何改變。接著要安裝新 App；裝好之前，job 拿不到 repo 的 token，Issues 也列不出 issue。
  舊的 App 會留在 GitHub 上，請到它的設定頁刪除。
- **Disconnect…** 會先確認，然後 hub 忘掉它的 App（`DELETE /api/github`）：金鑰和安裝在哪裡都不留。
  正在跑的 job 拿不到新的 repo token，手上的 token 到期後（一小時內）推送和開 PR 都會失敗；Issues 要
  重新連接 GitHub 才能用。App 本身留在 GitHub 上，仍裝在原來的地方，要到 GitHub 刪除。

還沒有 App 時，這個分頁顯示和 Issues 一樣的 **Connect GitHub**，可以建在你的帳號或組織底下。

### Issues

![Issues：依階段排列的看板，需要你處理的排最前面](screenshots/dispatch-issues.png)

**Issues** 把 GitHub issue 交給你各台主機上的 agent，背後是 hub 的
[issue 派工](specs/issue-dispatch.zh-TW.md)（[流程圖解](specs/issue-dispatch-flow.zh-TW.md)）。按頁面上方那一列
（手機上是畫面底部那一列）的 **Issues** 或按 `i` 開啟；名稱旁的數字是需要你處理的 issue 數：失敗的 job、等你 review 的
PR，以及在等你回應的 agent。按 `Esc` 回到收件匣。

這一頁把目前範圍內各 repo 的 issue 放在同一個看板上。大標題說明有多少需要你處理，下一行是各階段的
數量。再下面的長條依比例顯示 To do、In progress、In review、Done 各有幾個 issue；In progress 另外標出
其中有幾個在等你、幾個失敗。接著是有 launcher 回報的主機：是否在線、job 數與上限（●●●○）、能跑的
agent。離線的主機有 **×**，確認後 hub 會移除這台主機，以及為它的名稱記下的 launcher token，讓重新安裝、
換了 token 的 launcher 能以同一個名稱加入。它還有進行中的 job（done、stopped、failed 以外）時按鈕無法
使用，請先停掉 job。主機本身不受影響，launcher 再次回報時它就會重新出現。最後依區塊列出 issue：

- **Needs you**：失敗的 job，接著是在等你回應（核准、問題）的 agent，再來是等你 review 的 PR。
- **Working**：正在工作的 agent，做最久的排前面，各自附上正在做的事。
- **To do**：還沒有 agent 處理的 open issue。
- **Done**：已完成或已停止的，最新的在前；超過三個時按 **Show all** 展開。hub 會保留結束的 job 30 天；
  按標題旁的 **Clear** 並確認後，會移除這一區目前列出的 job：它們的 run 和花費紀錄一併移除，GitHub 上的花費
  留言保留，還開著的 issue 會回到 To do。主機離線時停止的 job，要等主機放掉它才能清除。

![Clear 會先確認，並列出要移除的已結束 job](screenshots/dispatch-clear.png)

每張卡片顯示 issue 編號、狀態和標題，負責的 agent 與主機、PR、各次 run 的花費與次數，以及這個狀態
下該做的那件事：**Assign**、**Answer**、**Review #21**、**Retry**。卡片換狀態時，會移到新的區塊。主機
和 job 有變動時，hub 會透過串流推給頁面。你在頁面上做的操作，hub 一回應就會顯示，之後再以串流為準。

上方的 repo 選單決定看板的範圍。**Recent repositories** 從 hub 的 GitHub App 看得到的 repo 中，取最近
有 push 或變動的 20 個，顯示它們的 open issue，以及所有 repo 的 job。選一個 repo 就只看它的 issue；超過八個時
有搜尋框可以找。頁面會記住你的選擇。

#### 交辦 issue

![issue 可以交給哪些 agent 和主機](screenshots/dispatch-assign.png)

**Assign** 把 issue 交給按鈕上標示的 agent 和主機：也就是 hub 自己會挑的主機（先挑有這個 repo 的，
再挑最不忙的）和它的預設 agent；如果你上次手動選過某個 agent，就改用能跑它的主機。旁邊的箭頭會列出
每個 agent 和能接這個 issue 的主機，接不了的主機以灰色列出並附上原因：離線、已滿、沒有這個 agent，
或沒有這個 repo 也不允許 clone。從這裡選的主機就會接到 issue。焦點所在的卡片按 `a` 即可交辦。沒有
主機能接時，按鈕會說明原因。

交辦後 issue 立刻在那台主機上顯示 **Starting**：hub 先替它保留主機上的名額，主機再 clone 或 fetch
repo、啟動 agent，大的 repo 可能要幾分鐘。完成後卡片會顯示 agent 在工作，或 job 失敗與原因。主機實際
上已滿時，issue 會改交給 hub 會挑的另一台主機；手動選的主機則不會換。

#### issue 的詳細資料

| 等 review 的 issue | 失敗的 job |
| --- | --- |
| ![等 review 的 issue 的詳細資料，以及送給它的訊息](screenshots/dispatch-review.png) | ![失敗的 job：原因、log 與 Retry](screenshots/dispatch-failed.png) |

點卡片會開啟 issue 的詳細資料：寬螢幕上出現在看板旁邊，窄螢幕上蓋在看板上面。最上面的區塊用一句話
說明 issue 的狀態，附上 agent 正在做什麼或問了什麼，以及可以做的事：**Retry with …**、**Answer in the
chat**、**Review #…**、**Open chat**；再下面是 **Switch agent**（保留分支、worktree 和 PR）與
**Stop**（會刪除分支）。兩者都會先確認：

| Switch agent | Stop |
| --- | --- |
| ![換 agent 前先確認](screenshots/dispatch-confirm-switch.png) | ![Stop 前先確認](screenshots/dispatch-confirm-stop.png) |

接著是這個 job 的花費、run 數、agent 工作時間、總經歷時間和 token 數、issue 的說明，以及由新到舊的時間軸：每次 run（agent 與
主機、執行時間、花費、怎麼結束），和每則送給 agent 的訊息，不論來自這一頁，還是 GitHub 上的 review 或
`/agent` 留言。hub 為每個 job 保留最近 50 則訊息。**On the machine** 列出分支和 worktree，可以複製。
agent 還在工作時，可以從最下面的輸入框傳訊息給它（⌘/Ctrl+Enter 送出）。

每次 run 只採計自己那個實例程序的任務事件（launcher 回報的 `server_id`），所以前一次 run
晚到的事件不會改變目前 run 的狀態或花費。

hub 也要自己讀得到那個實例：只有在 hub 正從 job 所在主機的位址（launcher 網址的主機，或解析到
同一個位址的名稱）讀到事件所指的實例、而且是同一次執行時，才採計它的任務事件。在 hub 連上實例之前
送到的事件（例如剛啟動時）會丟掉。hub 在別台主機上讀到的實例，
事件不會改變任何東西，hub 會記下 "Refused a task event of an instance the hub doesn't reach on
its job's machine"。同一台主機上的 launcher 和 Tendyard 在各自的 `public-url` 裡用不同方式指名主機時
（一個寫位址、一個寫解析到別的位址的名稱），也會這樣。事件以它所聲稱主機的金鑰簽章，所以別台主機無法冒用 job 的 Tendyard
送出事件；但讀得到金鑰的 job 所在主機上的 agent 仍然可以（[Token 讓受信任主機共用存取權](#token-與安全性)）。

run 的花費和 agent 工作時間不靠這些事件。hub 在同樣的檢查下，從它讀到的 run 的 Tendyard 取得：摘要裡
每個小時的花費（job worktree 裡 agent 的工作階段，含 subagent；摘要列出最近 25 小時，所以 hub 重新啟動
或一段時間連不上實例之後都補得回來），以及 hub 看到它在工作的時間。任務數仍然來自任務事件；事件加總
比 hub 讀到的多時（hub 連上實例時，有些小時已經不在摘要裡），run 顯示事件的金額，這時花費留言才會註明
hub 可能漏算。詳細資料的 **Elapsed** 和留言的「總經歷時間」是從第一次 run 開始到最後一次結束。

#### 清單上的列

![清單上處理 issue 的 agent，各自標出它的 issue](screenshots/dispatch-list.png)

處理 issue 的 agent，在清單上那一列下方會有一個標籤：issue 目前的階段和 PR；如果這一列不是以 issue
命名，就直接顯示 issue。點標籤會在 Issues 開啟這個 issue。

#### 開新 issue，以及沒有 GitHub 的 hub

**New issue**（或 `n`）會以 hub 的 App 身分，在選定的 repo 開一個 issue；打開 **Assign to** 時，會立刻
交給 agent（⌘/Ctrl+Enter 送出）。

![還沒接上 GitHub 時的 Issues](screenshots/dispatch-no-github.png)

hub 還沒有 GitHub App 時，Issues 會顯示 **Connect GitHub**，從 manifest 為你的帳號或組織建立一個 App。
[GitHub 設定](#github-設定)可以改 App 的 repo、換一個新的 App，或中斷連接。
沒有 App 也能用 issue 的代號（`owner/repo#12` 或 issue 網址）開工，這時主機用自己的 GitHub 登入。
上方會列出主機，離線的同樣有 **×**。沒有任何主機裝了 launcher 時，頁面會顯示安裝指令。
加入 hub 的主機不裝 launcher，主機上的 Tendyard 也會出現在清單上；只有要接 issue 才需要 launcher（見
[`agentapi host`](cli.zh-TW.md#agentapi-host)，也說明沒有 systemd 的主機怎麼辦）。

| 手機上的看板 | 手機上的 issue |
| --- | --- |
| ![手機上的 Issues](screenshots/dispatch-phone.png) | ![手機上 issue 的詳細資料](screenshots/dispatch-phone-detail.png) |

#### 在 GitHub 上

以下是一個 issue 的工作在 GitHub 上的樣子，取自專為這些截圖保留的公開 repo
[k1dav-c/agentapi-demo](https://github.com/k1dav-c/agentapi-demo)。agent 開始工作時，hub 以它的
GitHub App 在 issue 上留言，並附上在 hub 開啟的實例：

![hub 在 issue 上的留言：Claude Code 已在某台主機上開始，以及要開啟的實例](screenshots/github-issue.png)

agent 開的 PR 會關閉這個 issue。要求修改的 review，或以 `/agent` 開頭的留言，會經過
[workflow](../examples/issue-dispatch/README.md) 交給同一個 agent；它 push 到同一個分支，並在 PR
上說明改了什麼：

![PR 上的 review 和 /agent 留言，agent 各自 push 並回覆摘要](screenshots/github-pr-review.png)

PR 合併或關閉時，hub 留言列出這個 job 的花費：各次 run、任務數、工作時間、tokens 和總經歷時間，並刪除
分支：

![hub 在已合併的 PR 上留的花費彙總，以及它刪除的分支](screenshots/github-pr-cost.png)

<a id="任務"></a>

### 任務

![Tasks 頁面：今天的總覽，每個 agent 最新的任務下面收著先前的任務，其中一疊已展開；清單旁打開的一張卡片有 Show in chat](screenshots/hub-tasks.png)

頁面上方那一列的 **Tasks**（或按 `t`）會列出 agent 做過的每個任務，一個任務一張卡片，最新的在前。
同一個 agent 的任務會像手機通知一樣疊在一起：最新的在最上面，下面一行寫著先前還有幾個、其中哪些該看一下，
例如 **9 earlier · 2 to review · 1 failed**，按一下就在原地展開。排隊中和執行中的任務不會被收起來。搜尋或按上方的按鈕時，
找到的任務會一個一個列出。

清單上方的總覽列出正在執行的任務數、你[交辦](#追蹤交辦的任務)後還沒接受也沒放棄的任務數（**To review**），以及今天完成和
失敗（含因用量上限停下）的任務數、工作時間和依定價計算的花費。按 **Running** 或 **To review** 就會列出那些任務。長條圖是最近 7 天
每天結束的任務數，寬度不夠時（例如手機）不顯示。

agent、工作階段或主機不在了，卡片仍然留著。搜尋範圍包括你的訊息、回覆、agent、工作階段、目錄、主機和你的備註：每個詞都要出現，
順序和大小寫不拘，中文兩個字就能找。上方的按鈕可以只看你[交辦的](#追蹤交辦的任務)，或執行中、完成、失敗、因用量上限停下的任務。
任務還在執行，它的實例卻已停止或被移除時，卡片會顯示 **Cut off**；agent 有事問你時，會顯示 **Waits for your answer**。

卡片會在清單旁打開（窄螢幕上蓋住清單），內容有你的訊息、agent 的最後一則回覆、錯誤、花費、用時，以及各個時間點：

- **Show in chat** 開啟 agent 並跳到那個任務，需要時會先讀取更早的任務。如果 agent 之後換了另一段對話，
  聊天介面會說明，請到[先前的工作階段](agents.zh-TW.md#先前的工作階段)找。
- **Accept**、**Needs redo**、**Abandon** 是你的評價，可以加上備註；再按一次就取消。清單的卡片上也有前兩個按鈕，寫著名稱。
  **Needs redo** 和[收件匣](#收件匣)一樣會問你要改什麼，把內容當成下一則訊息送給 agent，同時寫進備註。agent 已不在、
  連不到，或開著另一段對話時，不會送出任何內容，只記下評價，頁面會說明原因。**Accept** 和 **Abandon** 不會送出任何內容。
- **Delete…** 會清空卡片，連資料庫檔案裡的內容也清掉，只留下刪除時間。刪除前的[備份](#儲存備份與降版)仍有內容，
  要等它們輪替掉（約一個月）；升級時留下的副本則要自己刪除。

<a id="追蹤交辦的任務"></a>

#### 追蹤交辦的任務

**Handed out** 列出你從 hub 送出、還沒接受也沒放棄的任務，包括用收件匣的[輸入框](#交辦任務)交辦的，和按 **Needs redo**
送回去的。直接在 agent 的聊天介面提出的要求也有卡片，但不列在這裡。

- 任務一送出就有卡片。還在 agent 的佇列裡等候時，卡片會註明；**Withdraw…** 會把任務從佇列撤回，卡片也一併移除。
  agent 開始做之後，就和其他卡片一樣。
- **Not started** 表示 agent 閒置或已不在，卻從沒告訴 hub 它做過這個任務：可能有人把它從佇列刪掉、改了內容，或 agent
  重新啟動過。請重新送出，或撤回卡片。這個狀態要一分鐘後才會顯示。
- 送回去重做的任務，各輪合成一張卡片：列出你最初的要求、最近一次的要求、現在是第幾輪，以及全部花費。打開卡片可以看
  每一輪的回覆和你的評價；搜尋則會逐輪列出。接受最後一輪之後，任務就會離開 **Handed out**。

hub 依 agent 和內容認出自己送出的任務，所以實例只要 6.6 以上。hub 升級到 6.9 之前交辦的任務不會列入。

每個實例會在任務開始和結束時送給 hub，簽章和其他事件一樣（`tasks.batch`），不受 `--webhook-events` 影響，
所以先前已加入的主機不必重新設定。hub 沒收下的任務會留在實例的狀態資料庫，最多 500 個任務或 16 MiB 的回覆，
等 hub 恢復回應再送，實例重新啟動過也一樣。實例停止時做到一半的任務會以失敗送出，附上當時已有的回覆。
實例升級到 6.6 之前的任務，以及你恢復的舊工作階段裡的任務，都不會送出。

![hub 設定的 Tasks 分頁：卡片會保留什麼、存在哪裡、刪除後留下什麼，開啟中的 Keep task cards，以及關閉中的 Let agents look tasks up](screenshots/hub-settings-tasks.png)

卡片保留你的訊息的前 1 KiB 和回覆的前 64 KiB，所以 hub 的資料庫和備份裡會有你和 agent 寫的內容。登入 hub 的人
都看得到；除非你[讓 agent 查詢任務](#讓-agent-查詢任務)，內容不會送到其他地方。這個功能預設開啟；在 hub 設定的 **Tasks** 可以關閉：hub 不再收新的卡片，實例也停止
傳送，已有的卡片會留到你刪除為止。hub 和實例都要是 Tendyard 6.6 以上。

<a id="讓-agent-查詢任務"></a>

### agent 可以查詢過去的任務

agent 可以自己搜尋任務卡片，所以你可以直接說「照上週在 billing-service 的做法」，不必複製任何內容。查詢透過
[`agentapi mcp`](cli.zh-TW.md#agentapi-mcp) 這個唯讀的 MCP server：

| 工具 | agent 會拿到 |
| --- | --- |
| `search_tasks` | 符合關鍵字或狀態的任務，一次 20 個：要求、回覆的開頭、agent、主機、花費和你的評價 |
| `get_task` | 一個任務，含回覆的前 16 KiB、錯誤和經過 |
| `list_agents` | 所有 agent：名稱、主機、目錄、群組、狀態和上次在做的事，以及各主機的 [git repo](#git-repo)；帶 `repo` 時只列出有它的 agent，並附上位置 |

這個功能預設關閉，因為開啟後，每台已加入的主機都能讀到其他主機的卡片。開啟方式：

1. 在 hub 設定的 **Tasks** 打開 **Let agents look tasks up**。
2. 在要使用的每台主機上，替你用的 agent 加入這個 server，做一次就好：

   ```bash
   claude mcp add --scope user tendyard -- agentapi mcp
   codex mcp add tendyard -- agentapi mcp
   ```

3. 重新啟動 agent。

主機以[自己的金鑰](#主機)查詢：仍以共用 secret 簽章的主機會被拒絕，要[重新加入](#讓主機改用自己的金鑰)才行。刪除的卡片
查不到；關掉開關，所有主機會立刻停用。查到的內容是使用者和 agent 寫的文字，server 會告訴 agent 把它當成資料，不要當成
指令；但和 agent 讀到的任何文字一樣，仍有可能誤導它。

<a id="快捷鍵與通知"></a>

### 快捷鍵切換工作位置，提醒標示待處理事項

| 按鍵 | 作用 |
| --- | --- |
| `/` | 搜尋 |
| `i` | 開啟 [Issues](#issues) |
| `t` | 開啟[任務](#任務) |
| `u` | 開啟 [Usage](#用量頁) |
| `j`、`k`（或方向鍵） | 在各列之間移動（[依主機](#依主機)時是在卡片之間） |
| ←、→ | [依主機](#依主機)時：換成卡片的其他 agent |
| `Enter` | 開啟該列 |
| `p` | 釘選或取消釘選該列的主機（見[釘選的主機會留在清單最上方](#釘選)） |
| `Esc` | 清除搜尋，或往回一層：從 Issues 開啟的 agent 回到 Issues，再回到收件匣 |

在桌面上，拖曳清單的邊緣，或把焦點移到邊緣再按 ← 或 →，可以調整清單的寬度；每個瀏覽器各自記住
調整後的寬度，在邊緣按兩下則恢復預設。清單窄於預設寬度時，標題列只留下 hub 標誌，把空間讓給按鈕。

`/`、`i`、`t`、`u` 和 `Esc` 在 hub 頁面上輸入框以外的任何地方都有效；`j`、`k`、方向鍵和 `p` 只在焦點位於清單或沒有焦點時有效，
所以在其他地方，方向鍵照常捲動頁面。在 Issues 裡，`j`、`k` 在卡片之間移動，`Enter` 開啟，`a` 交辦，
`c` 開啟它的聊天介面，`n` 開新 issue，`r` 重新讀取 issue。在 Tasks 裡，`j`、`k`（或方向鍵）在卡片之間移動，`Enter` 開啟。在開啟的聊天介面裡，按鍵會交給聊天介面。

鈴鐺的選單決定有 agent 開始需要你時怎麼提醒你：
**Notifications** 在 hub 分頁位於背景時由瀏覽器顯示通知（只限 https 頁面）；**Sound** 在你沒在看這個頁面時
（分頁在背景，或前面是別的視窗）發出短短的提示音，純 http 也能用。兩個選擇都由瀏覽器記住。螢幕閱讀器也會即時讀出
同樣的訊息。頁面關著時，只有[推播](#推播)能通知你。

<a id="在手機上"></a>

### 手機上的頁面在畫面底部

| Agents | 實例 |
| --- | --- |
| ![手機上的 hub 清單](screenshots/hub-phone.png) | ![在手機上開啟的實例](screenshots/hub-phone-chat.png) |

在窄螢幕上，hub 一開啟就是[收件匣](#收件匣)，畫面底部那一列可以切換 **Inbox**、**Tasks**、**Issues** 和 **Agents**
（agent 清單）；[Usage](#用量頁) 在收件匣最上方。開啟的 agent 會占滿整個畫面，上方的返回箭頭或手機的「上一頁」手勢
會回到你開啟它的地方。聊天介面
把螢幕留給對話：上方只有一列，同一台主機的其他 agent 只顯示圖示，輸入框也只占一行，[我的最愛](#我的最愛)的 ☆ 就在 ⋯ 旁邊。在手機上回覆核准：

![在手機上透過 hub 回覆核准](screenshots/demo-hub.gif)

<a id="推播"></a>

### 頁面關著時，推播仍會送到手機

鈴鐺選單裡的 **Push to this device** 開啟後，agent 開始需要你時，hub 會送通知到這台裝置，即使 hub 的
頁面關著、手機已鎖定也一樣。點通知會打開 hub 並開啟那個 agent。**Send a test** 確認推播送得到，
**Push settings…** 則開啟每台裝置要收哪些推播的設定。推播由每台裝置各自開啟，和 **Notifications** 互不相干：
兩個都開時，背景的分頁可能在推播之外再跳一則自己的通知。在主畫面上，hub 的圖示會顯示有幾個 agent 需要你。

![鈴鐺選單開啟這台裝置的推播：Notifications 和 Sound 下方是 Push to this device、Send a test 和 Push settings…](screenshots/hub-push.png)

推播需要以 https 開啟 hub 的頁面，例如透過你的 Coder workspace 或反向代理；`http://<address>:3290` 的頁面
無法訂閱。接著在每台裝置上：

- **Android 或桌面瀏覽器**：打開 hub、登入，再開啟 **Push to this device** 並允許通知。
- **iPhone 或 iPad（iOS 16.4 以上）**：在 Safari 選「分享」→ **Add to Home Screen**，從主畫面打開 hub，
  重新登入（主畫面的 app 有自己的 cookie，所以 Coder 也會再要求登入一次），再開啟 **Push to this device**。
  Safari 分頁收不到推播。

agent 開始需要你 5 秒後，hub 才推播，而且那時它還在等才送：馬上回覆的核准、已靜音的 agent 都不會送。
重新連線後再讀到同一個請求，不會再推播一次。問題、核准或計畫若一直沒有回覆，會在第一則之後 15 分鐘和
1 小時各再推播一次，取代前一則。完成的任務只在未讀時推播，所以你看著它完成的就不會送。hub 的頁面
開著且在最前面時，改由頁面自己的提醒通知你；Safari 仍會顯示推播。

**Hub settings** 的 **Push** 分頁列出 hub 推播的裝置，這台排在最前面，並顯示每台最近一次收到推播的時間，
以及上一次失敗的原因。每台裝置有自己的設定，保存在 hub 上，所以在筆電上也能改手機的設定：

- **Finished tasks**：除了需要你的事，每個完成的任務也送一則。
- **Issues**：[issue](#issues) 的 PR 開出時，以及它的 job 失敗或完成時，各送一則。點通知會在 Issues
  開啟那個 issue。
- **Agents**：要收哪些群組的 agent，**Pinned** 是釘選主機上的 agent，**Ungrouped** 是沒有群組的；都沒選時，
  收所有 agent。已經沒有 agent 的群組（改了名或清空了）不算數，所以只剩這種群組的裝置，又會收所有
  agent。Issues 的推播不受它影響。
- **Quiet hours**：一天中的一段時間，這段時間不推播到這台裝置，時區是開啟時瀏覽器的時區。落在這段時間的
  推播會直接捨棄，不會留到之後再送。

垃圾桶按鈕停止推播到某台裝置。從別台裝置移除的裝置會一直保持移除：它的頁面下次打開時，會在那台裝置上關掉
推播，只有在那台裝置上重新開啟推播才會恢復。裝置的登入結束時，推播也會停止：設定最下方的
**Sign out of this browser** 會在登出時讓 hub 停止推播到這台裝置；session 到期（登入起 30 天）或因
[**Sign out everywhere…**](#sign-out-everywhere) 結束、或在另一個 hub token 下訂閱的裝置，hub 會忘掉它。
session 到期時，裝置會收到最後一則推播告訴你這件事；若正好在 Quiet hours，就等時段結束再送。重新登入並
打開 hub，就會續期。

![Hub settings 的 Push 分頁：這台裝置收完成的任務，只收釘選的 agent 和 Client work 群組，並設了 Quiet hours](screenshots/hub-settings-push.png)

hub 透過裝置的推播服務送出每則推播（Android 上的 Chrome 用 Google 的，Safari 用 Apple 的，Firefox 用
Mozilla 的，Edge 用 Microsoft 的），不會送到其他主機，也不跟隨重新導向：頁面沒辦法讓 hub 把請求送到別處。
`--push-service-hosts` 可以加入其他主機。hub 必須連得到網際網路，有設定 `HTTPS_PROXY` 時經由它；手機不需要連得到 hub。推播內容是
agent 的名稱和它在等什麼，針對這台裝置加密，推播服務讀不到。hub 把金鑰和裝置保存在資料庫裡（見
[檔案](#檔案)）；裝置的推播服務結束訂閱時（移除了 app、清除了瀏覽器資料），hub 就忘掉這台裝置；在那台裝置上
重新開啟推播，就會重新訂閱。

<a id="接上第一批-agent"></a>

### 空的 hub 會顯示第一批 agent 的連接步驟

![空的 hub 顯示的步驟](screenshots/hub-empty.png)

還沒有 agent 加入的 hub，會顯示怎麼讓主機加入，內容和[新增對話框](#從頁面讓主機加入)相同，接著提醒
agent 要重新啟動一次。Tendyard 自己的聊天介面也有針對它所在主機的步驟：標頭狀態選單裡的
**Add to a Tendyard hub…**（見[工作階段詳細資訊](chat-ui.zh-TW.md#工作階段詳細資訊與提醒)）。

<a id="從頁面讓主機加入"></a>

### 新增對話框會備好讓主機加入的指令

![新增對話框：hub 的位址、加入指令和給 agent 的提示，加入碼已遮住](screenshots/hub-add.png)

**+** 會開啟新增對話框，其中 **Join a machine** 一節備好了[第 3 步](#3-讓每台主機的-agentapi-加入)，
可以直接複製：

- **Hub address** 列出主機連到 hub 的位址：有 `--bind` 時是那個位址，否則是 hub 所在主機的各個位址
  和所屬的網路介面，順序和啟動時的 log 相同。請選那台主機和 hub 共同所在網路上的位址。hub 一個位址都
  找不到時，會改用頁面本身的位址；前面若有登入頁（例如 Coder 的 port 網址），這個位址就不能用。
- **Allow updates from the hub** 會加上 `--allow-update`（見[從 hub 更新](#從-hub-更新)）。
- **Run on the machine** 是 `agentapi hub join` 指令，新的加入碼透過 `AGENTAPI_HUB_JOIN_CODE` 傳入，
  並帶 `--public-url 'http://{ip}:{port}'`：`{ip}` 會跟著主機的位址走，不必另外填。
- **Prompt for an agent on that machine** 讓那台主機上的 agent 替你加入：hub 的網址和連不到時可以改試的
  其他網址、加入碼、`--public-url`（`{ip}` 原樣保留），以及各個步驟：確認 hub 有回應、`join`
  和 `agentapi hub status`。agent 不會重新啟動任何 Tendyard，也不會顯示加入碼或金鑰。勾選允許更新時，
  它還會說明 `join` 可能印出的一次性設定，執行前會先問過你。
  裝了 [agentapi-hub-join skill](../skills/agentapi-hub-join/SKILL.md) 的 agent 照 skill 做，沒裝的
  照提示裡的步驟做。

對話框每次開啟都會向 hub 要一組加入碼，一小時內可以用一次（見[主機](#主機)）。加入碼預設遮住，按
**Show the code** 才會顯示；複製按鈕複製的是真正的值。用它加入的主機會拿到自己的金鑰，只有它和 hub 知道。

<a id="加入與移除實例"></a>

### 用網址加入實例，移除不再需要的項目

新增對話框最下方的 **Add one by its URL** 可以用網址加入 Tendyard，適用於無法執行
`agentapi hub join` 的實例（你不會登入的主機）。hub 會先向它要摘要，所以它必須連得到。在這裡輸入的 token 會為這個實例保存，取代 `--instance-token` 送出。這樣加入的實例
不會回報啟動或停止；hub 只會發現它連得到或連不到。

已停止或連不到的那一列，**⋯** 選單裡有 **Forget**，可以把它從 hub 移除。用 webhook 加入的實例，
下次啟動時會再出現。

要一次移除所有已停止的 agent（例如測試跑完留下的 Tendyard），請選 Offline 篩選，
清單最上方會寫出目前顯示的 agent 中有幾個已停止，並有
**Forget all**。hub 移除前會先開對話框，列出每個 agent 的名稱和主機。只會移除已停止的 agent；連不到的
可能自己恢復，所以會留著，這段期間又啟動的也會保留。右側開著的 agent 若移除了，也會一併關閉。

<a id="token-與安全性"></a>

## Token 讓受信任主機共用存取權

| 值 | 誰持有 | 用途 |
| --- | --- | --- |
| hub token（`--token`） | 你和 hub | 讓瀏覽器登入 hub |
| 主機金鑰（`agentapi hub join --code`） | hub 和那台主機的設定檔 | 為這台主機的事件、供應商同步和 launcher 的請求簽章，只有你的主機能新增實例，而且只能以自己的名義；可取得[模型供應商](#模型供應商)和它們的金鑰，以及選給它的[登入憑證](#登入憑證) |
| 共用 secret（`--secret`，已淘汰） | hub，以及加入 6.1 之前架設的 hub 的每台主機的設定檔 | 替沒有自己金鑰的主機簽章，直到 hub 以 `--refuse-shared-secret` 執行（見[讓主機改用自己的金鑰](#讓主機改用自己的金鑰)） |
| 實例 token（`--instance-token`，或手動加入時各自的） | hub 和各實例 | 讓 hub 呼叫 Tendyard；瀏覽器永遠拿不到 |

- hub 只接受具備有效 `X-AgentAPI-Signature-256`（`<timestamp>.<body>` 的 HMAC-SHA256）、
  timestamp 誤差不超過 10 分鐘、而且 delivery ID（`id`）沒處理過的事件。Tendyard 一定會送
  delivery ID；沒有的事件一律拒絕，否則同一份事件在這 10 分鐘內重送也會生效。這很重要：事件裡的
  網址，就是 hub 送出實例 token 的地方。hub 會把 delivery ID 保存在
  資料庫裡，直到事件的簽章失效，所以重新啟動後也照樣拒絕重送的事件；launcher 的 token
  請求、用量回報，以及更換金鑰的請求也一樣，以簽章辨認。hub 讀一個
  事件最多花 10 秒、最多讀 1 MiB。其他以主機金鑰簽章、不需要 session 的請求（Tendyard 同步供應商、
  launcher 換 token）也一樣要在 10 秒內送完 body。
- 有簽章的事件可以新增 hub 還沒有的實例，也可以把 hub 確定舊網址已失效的實例（超過 10 秒寬限仍
  Unreachable、錯過 heartbeat 而視為已停止，或那裡回應的是另一個實例）改到事件裡的網址。hub
  已連上或還在連線中的實例，不論事件寫的是哪一次執行，事件都改不了它的網址；手動加入的實例也一樣。
  `instance.stopped` 不代表網址已失效：hub 會先回舊網址試一次。`instance.*` 事件必須寫明是哪一次
  執行（`server_id`）。實例換了網址後，hub 不再送出為舊網址設定的
  token；`--instance-token` 照常適用。
- 每台主機用自己的金鑰簽章，hub 只接受以請求所聲稱主機的金鑰簽章的請求：實例的事件寫明它的主機
  （`hostname`，或 launcher 的 `host~<name>` ID），供應商同步和 launcher 換 token 的請求也寫明自己的
  主機，hub 也會把已知的每個實例綁定到它的主機。一台主機的金鑰不能新增、搬動或停止別台主機的實例，
  不能替別台主機的 job 拿 token，也打不開替別台主機加密的供應商。但金鑰存在那台主機上任何 agent
  都讀得到的檔案裡（bypass 權限模式的 agent 讀檔不會先問）：這樣的 agent 若受到讀到的內容誘導，
  仍然可以用它這台主機的新實例 ID，或這台主機上位址已經不回應的實例 ID（例如主機正在重新開機），
  宣告一個它自己的位址；hub 就會把 `--instance-token` 送到那個位址，等它以那個實例的身分回應後，
  再把你送給那個實例的訊息和核准也送過去。只讓你願意交出實例 token 的主機加入；網址絕不能變的實例，
  請手動加入。被人拿走的金鑰可以撤銷（見[主機](#主機)）；讓 agent 以獨立的使用者或在沙箱裡執行，
  就拿不到金鑰（見[設計的限制](specs/machine-credentials.md#6-limits)）。
- hub 仍接受共用 secret 時，沒有自己金鑰的主機仍然可以冒充任何同樣沒有金鑰的主機。請讓每台主機都改用
  自己的金鑰，再拒絕共用 secret。
- job 的任務事件會改變它的狀態、累加它的花費。hub 只採計它在 job 所在主機上讀到的那個實例
  送來的事件（[issue 的詳細資料](#issue-的詳細資料)），所以在自己的位址宣告某個 job 實例 ID 的主機，
  改不了那個 job 的狀態或花費。但送出的事件若帶著 job 的 Tendyard 的實例 ID 和執行（`server_id`，兩者都在
  摘要裡），hub 仍然會採計，但必須有 job 所在主機的金鑰：這裡的界線同樣是那把金鑰。
- launcher 的事件寫明 hub 要以那個 launcher 的 token 呼叫它的網址，而 hub 會主動呼叫這個網址，停掉沒人
  要求啟動的 job。所以 hub 只呼叫其他主機的位址，每次連線都檢查，直接連線、不跟隨重新導向：絕不連到
  自己的 loopback（除非設了 `--allow-loopback-launchers`）、雲端 metadata 這類 link-local 位址或
  `0.0.0.0`（見 [`agentapi host`](#agentapi-host)）。內網位址都還連得到，所以持有金鑰的機器仍然
  可以讓 hub 對網路上的其他機器送出請求（`POST /jobs`、`DELETE /jobs/<key>`）。
- 實例的事件寫明 hub 要把它的 token 送去的網址，已登入的使用者手動加入的網址也是。所以 hub 只連到其他
  主機的位址，每次請求前和每次連線都檢查，也不跟隨重新導向：絕不連到雲端 metadata 這類 link-local
  位址、`0.0.0.0`，也不連自己的 loopback，除非設了 `--allow-loopback-instances`（見[實例位址](#instance-addresses)）。
  和 launcher 一樣，內網位址都還連得到。
- 只有在已連上時，也就是 hub 正從那個網址讀到這個實例的摘要時，hub 才會轉送這個實例的請求
  （對話、核准、更新）。hub 重新啟動、串流斷線或事件把實例搬走後，連線中的期間 proxy 一律回 503，
  什麼都不送出。
- session cookie 是 HttpOnly、SameSite=Lax，裡面是簽發時間和以 hub token 算出的簽章（HMAC），
  沒有 token 本身。超過 30 天的 cookie，不論瀏覽器還留著與否，hub 都會拒絕。登出只會清掉瀏覽器
  裡的那一份：複製到別處的 cookie 在過期、[**Sign out everywhere…**](#sign-out-everywhere) 結束所有 session
（它把 session 的 epoch 往前推，cookie 的簽章涵蓋 epoch，epoch 存在 hub 的資料庫裡），或 `--token` 更換前
仍然有效。同一個位址 10 分鐘內送錯 10 次 token，剩下的時間 hub 都會拒絕它，所以 token 無法以網路的速度猜出；
但仍請用 32 個隨機位元組。proxy 會
  移除瀏覽器的 cookie 以及 `Authorization`、`Origin`、`Referer`、`Sec-Fetch-*` 標頭，也會移除實例的
  `Set-Cookie`，雙方的憑證都不會傳到另一邊。
- 不論有沒有 token，其他網站的網頁都無法讓 hub 做任何改動，也無法替實例送任務：除非瀏覽器表明請求
  來自 hub 自己的網頁，否則會造成改動的請求一律拒絕。
- 實例回應的內容不會以 hub 的網頁身分執行（`Content-Security-Policy: sandbox`），所以就算某個
  workspace 被人控制，也無法透過你的瀏覽器碰到其他 workspace。經由 hub 只能讀取實例的 webhook，
  不能修改：webhook 決定 hub 把 token 送到哪裡。
- 以網址加入不會搬動 hub 已有的實例；要先把它移除。
- `~/.agentapi/hub/hub.db` 保存手動加入的實例的 token、launcher 的 token、供應商的金鑰、主機的金鑰和 GitHub App
  的私鑰；它和所在的目錄建立時都只有擁有者能讀取，`~/.agentapi/hub/backups` 裡的快照也是
  （見[安全性](security.zh-TW.md#hub-的資料庫和它的備份含有機密)）。`~/.agentapi/config.yaml` 保存主機的金鑰，`agentapi hub join` 也以同樣的權限寫入。
- 登入時會送出 hub token。hub 請只開在 VPN 上，或放在 HTTPS 後面。
- 登入 hub 的人能做的事，等同各實例允許的事：送任務、回覆核准、使用終端機，以及更新主機允許
  更新的 Tendyard。hub token 只給你也願意給實例 token 的人。
- 登入的人可以產生讓主機加入的加入碼（見[主機](#主機)和[新增對話框](#從頁面讓主機加入)），也可以
  撤銷主機。用 `--no-token` 時，連得到 hub 的人都可以。仍接受共用 secret 的 hub 也會把它送給登入的人
  （`GET /api/join`），用 `--no-token` 時例外。
- hub 要求更新時，Tendyard 只會安裝最新的正式版，並用該版的 `checksums.txt` 驗證：hub 無法指定版本
  或網址。Tendyard 從不執行 `sudo`，主機沒有允許（`allow-update: true`）時也不會更新。
- 用 `--no-token` 時，連得到 hub port 的人都算已登入：hub 一定要放在另一層登入後面，不能開在公開
  位址上。請用 `--allowed-hosts` 列出你開啟 hub 用的名稱（Coder port 網址的主機名、VPN 名稱）：
  否則網站可以把自己的名稱指向 hub 的位址，讓它的網頁連到 hub（DNS rebinding）。IP 位址和
  `localhost` 一律可用。

  ```bash
  agentapi hub serve --no-token \
    --allowed-hosts 3290--app--dev--me.coder.example.com
  ```

### 讓主機改用自己的金鑰

6.1 之前架設的 hub 有一個每台主機都用來簽章的 secret（`--secret`）。沒有自己金鑰的主機送來時，hub
仍然接受，並對每台主機最多每小時記一次 "A machine signs with the hub's shared secret"；不會有東西停擺。
要讓主機改用自己的金鑰：

1. 先更新 hub，再更新每台主機的 Tendyard（`agentapi update`，或[從 hub 更新](#從-hub-更新)）和
   launcher（`agentapi host install --now`）。6.1 之前的 Tendyard 在主機金鑰改變後，到重新啟動前都拿不到
   hub 的供應商；6.1 之前的 launcher 只在啟動時讀取金鑰。
2. 在 hub 設定的 [**Machines**](#主機) 按 **Give N machines their own key**，或先在其中一台按
   **Give own key** 試試。hub 會請那台主機上的一個實例取得金鑰並寫進設定檔，其他實例和 launcher 再從設定檔讀取。
   金鑰不會在網路上傳送。

   遇到以下情況，hub 會拒絕並說明原因：主機沒有連線中的實例、有實例早於 6.11、launcher 早於 6.1、
   實例讀取不同的設定檔、有實例的 secret 來自 `--webhook-secret` 或 `AGENTAPI_WEBHOOK_SECRET`，或實例位在
   不同的位址，因為任何有共用 secret 的人都能以別台主機的名義回報。換金鑰前，先確認清單上的每台主機你都認得。
3. 無法從 hub 換金鑰的主機，在上面用當初加入時的旗標再執行一次 `agentapi hub join`，但用加入碼取代 `--secret`：

   ```bash
   read -rs AGENTAPI_HUB_JOIN_CODE && export AGENTAPI_HUB_JOIN_CODE
   agentapi hub join http://<hub>:3290/hooks --public-url 'http://{ip}:{port}'
   ```

   `join` 會把金鑰套用到執行中的 Tendyard。改不了的那些會繼續用共用 secret，直到重新啟動；
   `agentapi hub status` 會列出它們。
4. 觀察 **Machines** 一天：每台主機都顯示 **Own key**，沒有 **Shared secret**。
5. 以 `--refuse-shared-secret`（或 `AGENTAPI_HUB_REFUSE_SHARED_SECRET=1`）啟動 hub，並把
   `AGENTAPI_HUB_SECRET` 從它的環境移除。之後還在用 secret 的主機會停止回報，直到用加入碼加入。

<a id="疑難排解"></a>

## 先依錯誤現象找原因，再調整設定

| 看到的狀況 | 原因 | 處理方式 |
| --- | --- | --- |
| 實例一直沒出現 | Tendyard 在 `join` 之前就啟動了 | 重新啟動它，或重開它的 workspace |
| job 推送時出現「refusing to allow a GitHub App to create or update workflow … without `workflows` permission」 | hub 的 GitHub App 沒有 Workflows 權限 | 在 GitHub 上替 App 加上 Workflows（讀寫），並在安裝處接受（[GitHub 設定](#github-設定)） |
| `join` 說 hub 前面有登入頁 | hub 的網址是 Coder 的 port 網址（或其他需要登入的網址） | 改用 hub 在你的網路或 VPN 上的位址；事件是由 Tendyard 自己送出的 |
| `join` 說 hub 在另一台主機上 | `--public-url` 寫的是 `localhost` | 改成 hub 連得到這台主機的位址 |
| `join` 說加入碼不存在、已用過或已過期 | 加入碼只能用一次、一小時內有效，替某台主機產生的只能在那台用 | 重新產生一組：新增對話框，或[主機](#主機)裡的 **New join code** |
| 某台主機停止回報；hub 的 log 有「Refused a request with an invalid or missing signature …」，原因是 `the machine <name> is revoked on the hub` | 它的金鑰已被撤銷 | 用替它產生的加入碼重新加入 |
| 實例一直沒出現；hub 的 log 有「Refused a request with an invalid or missing signature …」，原因是 `… which refuses its shared secret` | 主機仍以共用 secret 簽章，而 hub 以 `--refuse-shared-secret` 執行 | 用加入碼讓它加入（見[讓主機改用自己的金鑰](#讓主機改用自己的金鑰)） |
| hub 的 log 有「Refused a request with an invalid or missing signature …」，原因是 `an event for the instance … of the machine … came from the machine …` | 事件寫的實例，hub 知道它在別台主機上，例如實例移到名稱不同的主機之後 | 移除那個實例，讓它下一次 heartbeat 重新加入 |
| 新增對話框沒有列出主機所在網路的位址 | hub 只綁一個位址（`--bind`），或主機透過 hub 那台主機本身沒有的位址連到它（NAT、port forwarding） | 改用主機連到 hub 的位址，加上 `/hooks` |
| 實例一直沒出現；hub 的 log 有「Refused a request with an invalid or missing signature …」（每分鐘最多記一次，附 `reason`，`refused_since_last_logged` 是中間拒絕的次數） | 主機的金鑰不是 hub 為它保存的那把（另一個 hub 的，或 Tendyard 啟動後才輪替過），共用 secret 不同，或兩邊時鐘差超過 10 分鐘 | 用加入碼重新執行 `agentapi hub join`；檢查時鐘 |
| 實例一直沒出現；`agentapi hub status` 顯示沒有 hub | `join` 寫入的設定檔，不是 Tendyard 讀的那個 | 用同一個使用者，或兩邊傳同一個 `--config` |
| Unreachable：`400 Bad Request` | Tendyard 拒絕以 VPN 名稱作為 `Host` | 在 `--allowed-hosts` 允許它（步驟 3） |
| Unreachable：`needs an API token` | Tendyard 以 `--api-token` 執行，hub 給的 token 不同 | 給 hub `--instance-token`，或加入時輸入 token |
| Unreachable：connection refused 或逾時 | `--public-url` 錯誤，或 hub 連不上 VPN | 在 hub 的主機上用 `curl <url>/summary` 檢查網址 |
| 主機換了 IP 位址後，實例顯示 Unreachable（`no route to host` 或逾時） | 加入時 `--public-url` 寫的是固定 IP，DHCP 換掉了它，例如 Coder workspace 重新啟動後 | 用 `--public-url 'http://{ip}:{port}'` 重新執行 `agentapi hub join`；hub 會在下一次 heartbeat 跟上，之後每次換位址也一樣 |
| Unreachable：`another AgentAPI answers at this URL` | 實例的位址現在屬於另一台主機（DHCP 換了位址），或 `--public-url` 指向別台主機 | 檢查 `--public-url`；搬走的實例會在下一次 heartbeat（一分鐘內）送出新位址 |
| hub 的 log 有「Two AgentAPIs report the same instance ID」 | 兩台主機名稱相同，同一個 port 上的 Tendyard 就有相同的 ID；hub 保留它正在追蹤的那個 | 把其中一台改名，或給它的 Tendyard 設定 `--instance-id` |
| hub 的 log 有「An instance's event names another URL」（或「… while the hub connects to its URL」） | hub 還在用舊網址追蹤它或連線時，它的 `--public-url` 改了 | 不用處理：hub 繼續用連得上的網址，等舊網址變成 Unreachable 才改用新的 |
| 主機換了位址後，實例要顯示 Unreachable 一兩分鐘才搬過去 | 舊位址連線失敗滿 10 秒後，hub 才會在實例下一次 heartbeat（每分鐘一次）時搬動它；舊位址完全沒回應時更久：每次嘗試最多花 30 秒，串流沒有動靜 45 秒後才算斷線 | 不用處理：它會在那次 heartbeat 搬過去 |
| hub 的 log 有「A stopped instance's event names another URL」 | 送過 `instance.stopped` 的實例在另一個網址啟動 | 不用處理：hub 先回舊網址試一次，失敗後在下一次 heartbeat 搬動它 |
| 開啟實例時回應 `the hub isn't connected to the instance yet`（503） | hub 啟動、串流斷線或實例搬走後，還沒在它的網址讀到摘要 | 等它那一列顯示已連上 |
| hub 的 log 有「An instance added by hand keeps its URL」 | 它是用某個網址手動加入的，它的 webhook 卻寫了另一個網址 | 把 `--public-url` 改成加入時用的網址，或在 hub 移除它，讓它的 webhook 重新加入 |
| hub 的 log 有「Refused an instance event that names no server ID」 | 送出事件的不是 Tendyard，卻有某台主機的金鑰簽章 | 找出那台主機上是什麼送的，或撤銷它的金鑰（見[主機](#主機)） |
| Unreachable：`127.0.0.1 is the hub's own machine (loopback): start the hub with --allow-loopback-instances to reach it`；hub 啟動時 log 有「The hub doesn't reach instances on its own machine」 | 實例在 hub 這台主機上，以 `localhost` 加入（見[實例位址](#instance-addresses)） | 以 `--allow-loopback-instances`（或 `AGENTAPI_HUB_ALLOW_LOOPBACK_INSTANCES=1`）啟動 hub，或改用 hub 的內網位址讓這台主機加入 |
| 實例一直沒出現；hub 的 log 有「Refused an instance event with a URL the hub doesn't reach」 | 它的 `--public-url` 是 link-local、`0.0.0.0`、不是 http 或 https，或含有帳號密碼、查詢字串或片段 | 修正 `--public-url` 後重新執行 `agentapi hub join` |
| Unreachable，而且 hub 的 VPN 用戶端以 userspace 模式執行 | hub 的連線沒有經過 VPN | 為 hub 設定 `HTTP_PROXY`（`https://` 的實例還要 `HTTPS_PROXY`），指向 VPN 用戶端的 SOCKS5 proxy，例如 `socks5://127.0.0.1:1055` |
| 加入時出現「is it AgentAPI 1.1 or later?」 | 這個網址回應的不是 Tendyard 的摘要 | 確認網址是那個實例的 |
| 頁面說 hub 沒有回應 | 位址錯誤，或 hub 沒有執行 | 開啟 `http://<hub>:3290/api/session`；hub 執行中會回傳 JSON |
| 透過 Coder 的 port 網址開啟時，先要求登入 Coder | Coder 的 port 網址需要登入 Coder | 在那個瀏覽器先登入 Coder，再登入 hub |
| `the hub doesn't answer to <name>; add it to --allowed-hosts` | hub 設了 `--allowed-hosts`，而你用了別的名稱開啟 | 把這個名稱加進 `--allowed-hosts` |
| **Update Tendyard…** 說更新已關閉 | 這台主機不接受 hub 的更新 | 在那台主機的 `~/.agentapi/config.yaml` 加上 `allow-update: true`，再執行 `agentapi restart --all` |
| **Update Tendyard…** 要求一次性設定 | Tendyard 無法寫入 binary 所在的目錄，例如 root 擁有的 `/usr/local/bin` | 在那台主機上執行一次畫面上的指令 |
| 那一列顯示 **Update failed** | 檢查或下載新版時出錯，或新版無法以這個實例的設定啟動 | 滑鼠移上去，或開啟 **Update Tendyard…** 查看錯誤，再試一次。實例會保留原本的程式（見[從 hub 更新](#從-hub-更新)） |
| hub 無法啟動：`instances.json was written by Tendyard 5.16 or older`（或它的其他檔案，或 `hub.db … written by Tendyard 5.17`） | 目錄裡有資料庫之前的 hub 的檔案，這個 hub 不匯入它們 | 先用 Tendyard 5.24 在那裡啟動一次讓它匯入，再換成這個 hub（見[儲存、備份與降版](#儲存備份與降版)）；或把檔案移到一旁，從空的狀態開始 |
| hub 無法啟動：`hub.db … of a newer hub` | 資料庫是較新的 hub 寫的 | 改用較新的 hub（見[儲存、備份與降版](#儲存備份與降版)） |
| 收件匣顯示 hub 的資料庫沒有備份 | 快照失敗：錯誤訊息會說明原因，例如磁碟滿了，或 hub 無法寫入 `--backup-dir` | 清出空間或修正目錄；hub 會在一小時內重試，快照成功後這行就會消失 |
| hub 無法啟動：`needs a migration from schema … its copy before it failed, so it isn't migrated` | 新版本會變更 schema，但遷移前的資料庫副本無法寫入備份目錄 | 修正目錄（空間、權限、`--backup-dir`）後再啟動；`--backup-interval 0` 則不留副本直接遷移 |
| `agentapi hub restore` 顯示資料庫 `is in use by another hub: stop the hub first` | hub 正在執行 | 停掉 hub（`systemctl --user stop agentapi-hub`），還原後再啟動 |
| hub 無法啟動：`hub.db is in use by another hub`（或 `<name>.db`） | 另一個 hub 正在用同一個 `--state` | 停掉另一個 hub，或給這個 hub 自己的 `--state`，例如 `--state ~/.agentapi/hub/test.json` |
| Issues 裡某台主機一直離線，hub 的 log 有 "Refused a host event with another launcher's token than the machine's" | hub 會把主機名稱綁定到它第一次帶來的 launcher token。launcher 換了 token（刪掉了 `~/.agentapi/host.token`，或主機重新安裝），或是這台主機上有別的程式用它的金鑰簽章 | 是你自己的 launcher 時：先停掉它的 job，等它顯示離線後在 [Issues](#issues) 按它的 **×** 移除，下一次 heartbeat 就會重新加入。不是時，撤銷這台主機的金鑰（見[主機](#主機)），再讓它重新加入 |
| 主機沒出現在 Issues，或一直離線；hub 的 log 有 "Refused a host event with a URL the hub doesn't call" | launcher 回報的網址是 hub 不會呼叫的：loopback（在 hub 這台主機上以 `localhost` 加入）、link-local，或含有帳號密碼（見 [`agentapi host`](#agentapi-host)） | 用 hub 的內網位址讓主機加入（`agentapi hub join http://<hub 的內網位址>:3290/hooks …`）再重新啟動 launcher，或設定 `host` 區段的 `public-url`；hub 這台主機上的 launcher，也可以改用 `--allow-loopback-launchers` 啟動 hub |
| issue 停在 **Starting** 好幾分鐘 | 主機正在 clone 或 fetch 大的 repo（最多 10 分鐘），之後再等 agent 最多 1 分鐘 | 稍候；主機上的 `~/.agentapi/jobs/<owner>~<repo>~<issue>/agentapi.log` 有 agent 這端的紀錄。hub 沒收到回應的啟動，會在主機下一次 heartbeat 時改為工作中或失敗 |

在實例所在的主機上執行 `agentapi hub status`，可以看到設定檔指向哪個 hub，以及每個執行中的
Tendyard 回報到哪裡。hub 的 log 會記下開始追蹤、已停止和連不到的實例（附上錯誤），以及拒絕的事件；
Tendyard 的 log 會記下傳送失敗的 webhook。

## 參考

### `agentapi hub serve`

| 旗標 | 預設值 | 說明 |
| --- | --- | --- |
| `--token` | `AGENTAPI_HUB_TOKEN` | 瀏覽器登入用的 token；除非用 `--no-token`，否則必填 |
| `--no-token` | `false` | 不需登入：連得到 hub 的人都能進入（只用在另一層登入後面） |
| `--secret` | `AGENTAPI_HUB_SECRET` | 已淘汰：6.1 之前架設的 hub 的共用 secret，沒有自己金鑰的主機用它簽章；主機現在改用加入碼加入（見[讓主機改用自己的金鑰](#讓主機改用自己的金鑰)） |
| `--refuse-shared-secret` | `AGENTAPI_HUB_REFUSE_SHARED_SECRET`，否則 `false` | 拒絕所有主機的共用 secret：只有擁有自己金鑰的主機能回報 |
| `--instance-token` | `AGENTAPI_HUB_INSTANCE_TOKEN`，否則 `AGENTAPI_API_TOKEN` | 送給 Tendyard 的 API token |
| `--state` | `~/.agentapi/hub/instances.json` | hub 的狀態：資料庫在它旁邊、以它命名（`instances.json` 是 `hub.db`，`<name>.json` 是 `<name>.db`）（見[儲存、備份與降版](#儲存備份與降版)） |
| `--port` | `3290` | 監聽的 port |
| `--bind` | 所有介面 | 監聽的位址，例如 VPN 位址 |
| `--allowed-hosts` | 任何名稱 | 瀏覽器開啟 hub 用的名稱，IP 位址和 `localhost` 以外（以逗號分隔，`*` 表示任何名稱）；實例的事件不受限制 |
| `--log-level` | `AGENTAPI_HUB_LOG_LEVEL`，否則 `info` | 記錄的最低層級：`debug`、`info`、`warn` 或 `error` |
| `--dispatch-token` | `AGENTAPI_HUB_DISPATCH_TOKEN` | 用戶端（GitHub workflow 的 runner）呼叫 `POST /api/dispatch` 用的 token，不能做別的事（見 [Issues](#issues)） |
| `--github-app-file` | `--state` 旁的 `github-app.json` | 已棄用：5.17 之前的 hub 的 GitHub App 檔案，還沒有資料庫的 hub 看到它就不啟動；`/github/connect` 註冊的 app 存在資料庫裡 |
| `--push-service-hosts` | 瀏覽器的推播服務 | 除了 Google、Apple、Mozilla 和 Microsoft 的推播服務，hub 還會送[推播](#推播)到的主機：主機名稱，或以 `.domain` 表示它的子網域（以逗號分隔） |
| `--allow-loopback-launchers` | `false` | 允許呼叫 loopback 位址上的 launcher，例如在 hub 這台主機上、以 `localhost` 加入的 launcher（[`agentapi host`](#agentapi-host)） |
| `--backup-interval` | `24h` | hub 除了啟動時和 schema 遷移前之外，多久做一次資料庫快照；`0` 表示不做（見[儲存、備份與降版](#儲存備份與降版)） |
| `--backup-dir` | 資料庫旁的 `backups` | 快照存放的位置 |
| `--backup-keep-days` | `7` | 保留的快照：最近這幾天（UTC）每天最新的一份 |
| `--backup-keep-weeks` | `4` | 另外保留：最近這幾個 ISO 週每週最新的一份；`0` 表示不依週保留 |
| `--allow-loopback-instances` | `AGENTAPI_HUB_ALLOW_LOOPBACK_INSTANCES`，否則 `false` | 允許連到 loopback 位址上的 Tendyard 實例，例如在 hub 這台主機上、以 `localhost` 加入、位於 `http://127.0.0.1:3284` 的實例；沒設時這種實例會顯示無法連線（見[實例位址](#instance-addresses)） |

hub 透過環境變數中的 proxy 連到實例和瀏覽器的推播服務：`http://` 位址用 `HTTP_PROXY`，`https://` 位址用 `HTTPS_PROXY`，
值可以是 `http://`、`https://` 或 `socks5://` 網址，`NO_PROXY` 列出直接連線的主機（小寫的名稱也可以；不讀 `ALL_PROXY`，
loopback 位址一律不經 proxy）。連線 30 秒內沒建立（TLS
交握 10 秒）、回應的標頭 15 秒內沒來，就放棄；摘要串流和經 proxy 開啟的頁面則一直保持連線。hub 不跟隨
實例的重新導向。hub 連 launcher 則不經 proxy、直接連線，也不跟隨 launcher 的重新導向。

<a id="instance-addresses"></a>

#### 實例位址

hub 會在實例事件寫明的網址（`agentapi hub join` 的 `--public-url`）或手動加入時的網址讀取它的摘要、
把對話轉送過去，並把實例的 token 送到那裡。所以 hub 只接受 http 或 https、不含帳號密碼、查詢字串或
片段（`#`）的網址，而且只連到其他主機的位址：內網和 VPN 位址都可以；link-local 位址
（`169.254.0.0/16`、`fe80::/10`，例如雲端的 metadata `169.254.169.254`）、`0.0.0.0` 和 multicast 位址
一律不行；hub 自己這台主機的 loopback（`127.0.0.1`、`::1`、`localhost`）要設了
`--allow-loopback-instances` 才行。每次送出請求前都會檢查網址，每次連線也會檢查名稱解析出的位址。
經過 proxy（`HTTP_PROXY`）時由 proxy 解析名稱，所以 hub 只檢查網址裡的位址或 `localhost`。

- 事件裡的網址是 hub 一律不連的，就拒絕（400），並在 log 記下「Refused an instance event with a URL
  the hub doesn't reach」。
- 沒設這個旗標時，loopback 上的實例仍會加入，但會立刻顯示無法連線，錯誤是 `127.0.0.1 is the hub's
  own machine (loopback): start the hub with --allow-loopback-instances to reach it`，hub 不會送任何
  請求過去。用網址手動加入這種實例，則以同樣的錯誤拒絕（400）。
- hub 這台主機上的實例若用 hub 的內網位址加入（就是啟動 log 裡的那個位址），不需要這個旗標：
  `--public-url` 裡的 `{ip}` 會是這台主機的內網位址。以 `localhost` 加入的
  （`agentapi hub join http://127.0.0.1:3290/hooks …`）則會回報 `127.0.0.1`。

**從 5.17 或更早的版本升級：** 這些版本不需要旗標就會連 loopback 上的實例。升級後，hub 記得的
loopback 網址實例會顯示無法連線並附上那個錯誤，hub 啟動時也會在 log 記下「The hub doesn't reach
instances on its own machine (loopback) without --allow-loopback-instances」，列出這些實例。請在 hub 的
`ExecStart` 加上 `--allow-loopback-instances`（或在它的環境變數檔加上
`AGENTAPI_HUB_ALLOW_LOOPBACK_INSTANCES=1`）後重新啟動，或改用 hub 的內網位址讓那些主機重新加入。

### `agentapi host`

[Issues](#issues) 透過每台主機上的 launcher（`agentapi host`）啟動 job：它用主機的 webhook 設定
（`agentapi hub join`）向 hub 回報，hub 派一個 issue 到這台主機，它就啟動一個實例。在每台主機上：

```sh
agentapi hub join http://<hub>:3290/hooks --code "$JOIN_CODE" --public-url 'http://{ip}:{port}'
agentapi host install --now  # 裝成 systemd user service；agentapi host serve 則在前景執行
agentapi host status
```

launcher 的設定（`~/.agentapi/config.yaml` 的 `host` 區段）、它的檔案和 `agentapi host uninstall`
見 [CLI 參考](cli.zh-TW.md#agentapi-host)；[examples/issue-dispatch](../examples/issue-dispatch/README.md)
另外說明 hub 的 dispatch token、GitHub App 和 workflow 的架設。launcher 用主機的金鑰簽章，`join` 或
`rotate` 改了金鑰時會重新從設定檔讀取；hub 只接受以那台主機的金鑰簽章、屬於那台主機的 launcher 事件和
token 請求。hub 會把主機名稱綁定到它第一次帶來的
launcher token（`~/.agentapi/host.token`）：重灌過、或刪掉了 token 檔的主機，要先
在 hub 上移除它，才能以原名稱加入：在 [Issues](#issues) 按主機的 **×**，或呼叫 `DELETE /api/hosts/{name}`
（見[先依錯誤現象找原因，再調整設定](#疑難排解)）。

hub 依 launcher 事件裡的網址呼叫它（`host` 區段的 `public-url`，預設 `http://{ip}:3291`），所以只接受
http 或 https、不含帳號密碼的網址，而且只連到其他主機的位址：內網和 VPN 位址都可以；hub 自己這台主機的
loopback（`127.0.0.1`、`::1`）、link-local 位址（`169.254.0.0/16`、`fe80::/10`，例如雲端的 metadata
`169.254.169.254`）和 `0.0.0.0` 則不行。名稱解析出的位址，每次連線都會檢查。hub 這台主機上的 launcher
請用 hub 的內網位址加入（啟動 log 列出的那個），它回報的就是那個位址。以 `localhost` 加入的 launcher 會
回報 `127.0.0.1`，除非 hub 以 `--allow-loopback-launchers` 啟動，否則 hub 會拒絕。

launcher 也會每五分鐘回報這台主機的用量，除非以 `--no-usage-report`、`host` 區段的
`usage-report: false` 或 `AGENTAPI_HOST_NO_USAGE_REPORT=1` 關掉：主機上 Claude Code、Codex 和 Pi
所有工作階段的花費，涵蓋每個 agent 自己的目錄（`~/.claude`、`~/.codex`、`~/.pi/agent`，或改變它們的
環境變數）和每個[帳號](cli.zh-TW.md#agentapi-account)的目錄，依 scope 分開（見[趨勢](#趨勢)、[花費](#花費)）。
它只送數字和每個目錄的名稱，絕不送提示、標題、檔案或路徑
（見[安全性](security.zh-TW.md#hub-限制-token-送往哪裡誰能保持登入)）。第一次回報會讀完所有紀錄檔，歷史
很長的主機要花一點時間；之後只讀新寫入的部分。Pi 放在別處的紀錄檔（`--session-dir`、它的 `sessionDir`
設定）不會被找到。

### `agentapi hub join`、`leave`、`status`

| 旗標 | 預設值 | 說明 |
| --- | --- | --- |
| `--code` | `AGENTAPI_HUB_JOIN_CODE` | hub 頁面上的加入碼，`join` 用它換取這台主機自己的金鑰（見[主機](#主機)） |
| `--secret` | `AGENTAPI_HUB_SECRET` | 已淘汰：6.1 之前架設的 hub 的共用 secret，用來取代 `--code` |
| `--public-url` | | hub 連回 Tendyard 的網址，例如 `http://{ip}:{port}`；`{port}` 和 `{hostname}` 會填入，`{ip}` 則是這台主機通往 hub 那條路由上的 IPv4 位址，每個實例執行期間會重新查詢 |
| `--events` | `instance.*` | 送給 hub 的事件；hub 只需要這些 |
| `--api-token` | `AGENTAPI_API_TOKEN` | 給需要 token 的執行中 Tendyard |
| `--config` | `~/.agentapi/config.yaml` | 要寫入的設定檔 |
| `--registry-dir` | `~/.agentapi/instances` | 執行中 Tendyard 的登記目錄 |
| `--no-check` | `false` | 不檢查 hub 是否收得到事件就加入（用於還沒啟動的 hub） |
| `--allow-update` | `false` | 讓 hub 可以更新這台主機的 Tendyard（在設定檔寫入 `allow-update: true`）；見[從 hub 更新](#從-hub-更新) |

有 `--code` 時，`join` 先和 hub 協議出一把金鑰（X25519）：兩端各自用自己的私鑰和對方的公鑰推導出來，
金鑰不會在網路上傳送，hub 也以主機名稱（`hostname`）讓這台主機加入。`join` 在寫入任何東西之前，會先確認
hub 收得到這台主機的事件：它送給 hub 一個有簽章的 `webhook.test` 事件。hub 連不到、前面有登入頁（Coder 的
port 網址會導向 Coder 登入），或 hub 拒絕了金鑰或 secret 時，它會停下來並說明原因。`--code` 需要這項
檢查，所以不能和 `--no-check` 一起用。hub 在另一台主機上、`--public-url` 卻寫 `localhost`（hub 連不到）
時，它也會停下來。做這些檢查時，它會以通往 hub 的路由填入 `{ip}`，並印出這個位址。

`join` 把 `webhook-url`、`webhook-secret`（主機的金鑰）、`hub-machine`、`webhook-events` 和 `public-url` 寫進設定檔，並用
`PUT /webhook` 套用到執行中的實例，保留各自的逾時和重試次數。設定檔保留 `{ip}`，執行中的
Tendyard 也拿到原樣的 `{ip}`，由它們自己填入。`join` 透過登記的網址連到各個 Tendyard，連不到
時改用 localhost 上它的 port。`leave` 移除這些設定，並關掉執行中 Tendyard 的 webhook。當下無法
修改的 Tendyard，會在重新啟動時套用設定檔。加上 `--allow-update` 時，
`join` 還會寫入 `allow-update: true`，Tendyard 啟動時才會讀取。執行中的 Tendyard 從 `join` 和 `leave`
寫入的設定檔取得 hub 的模型供應商，而不是從 webhook，因為 API 的任何用戶端都能修改 webhook；換了 hub
時，會移除前一個 hub 的供應商（見[模型供應商](providers.zh-TW.md#在本機定義供應商或從-hub-共用)）。

用較早版本加入的主機，還會另外送出 `task.*`、`request.*`、`login.*`、`limit.*` 和 `agent.error`，
每個最多 64 KiB；hub 只把它們當成實例還在的跡象。再執行一次同樣的 `agentapi hub join`，就只會送
`instance.*`：它會改寫設定檔，也會套用到執行中的實例，它們從此不必為 webhook 追蹤對話。

`agentapi hub rotate` 替主機換一把新金鑰：它以目前的金鑰簽章，向設定檔裡的 hub 要新的金鑰，寫入後像
`join` 一樣套用到執行中的 Tendyard。舊的金鑰立刻失效。`agentapi hub status` 會說明主機是用自己的金鑰
還是共用 secret 簽章。

### hub 的 HTTP API

| 端點 | 說明 |
| --- | --- |
| `POST /hooks` | Tendyard 的 webhook 事件；以主機的金鑰簽章（hub 仍接受時，也可以用共用 secret），不需要登入。`insights.batch` 的回應是 `{"enabled"}`，表示 hub 有沒有收下它的[使用情形](#使用情形)；`tasks.batch` 也一樣，表示有沒有收下[任務卡片](#任務)。`git.repos` 會取代這個實例之前回報的 [git repo](#git-repo)；hub 還不認識這個實例時回 404 |
| `POST /api/machines/enroll` | `{"code", "machine", "public_key"}` 用加入碼換取主機金鑰：hub 回應自己的 `public_key` 和金鑰的 `fingerprint`，兩端各自推導出金鑰（`agentapi hub join --code`）。不需要登入；加入碼不存在、已用過、已過期或屬於別台主機時回 403 |
| `POST /api/machines/rotate` | `{"machine", "public_key"}`，以主機目前的金鑰簽章，換一把新的，回應和 `enroll` 相同（`agentapi hub rotate`） |
| `GET /api/machines` | [主機](#主機)：`{"machines": [{"name", "state", "fingerprint", "issued_at", "revoked_at", "last_used", "usage_reported_at", "can_get_key", "own_key_blocked"}], "shared_secret"}`，`state` 是 `own_key`、`shared_secret` 或 `revoked`；`shared_secret` 是 `accepted`、`refused` 或 `none`（沒有 `--secret` 的 hub）。還在用共用 secret 的主機，`can_get_key` 表示 hub 現在就能給它自己的金鑰，否則 `own_key_blocked` 說明原因 |
| `POST /api/machines/join-codes` | `{"machine"}`（或 `{}`，給任何新主機）產生加入碼：`{"code", "machine", "expires_at"}`，201。最多 100 組等待使用 |
| `POST /api/machines/{name}/own-key` | 透過主機上的一個實例，讓還在用共用 secret 的主機換成自己的金鑰，回應 `{"machine", "fingerprint"}`；不能換時回 409 並附原因，實例沒拿到或沒確認金鑰時回 502 |
| `POST /api/machines/{name}/revoke` | 從此拒絕這台主機的金鑰；204，hub 沒有這台主機時 404 |
| `GET /api/session` | 請求帶有 session 或 hub token 時回傳 `{"authenticated": true}` |
| `POST /api/session` | `{"token": …}` 登入並設定 session cookie |
| `DELETE /api/session` | 登出；帶著 `{"endpoint"}`（瀏覽器的推播 endpoint）時，hub 也會停止[推播](#推播)到它 |
| `POST /api/session/revoke-all` | [登出所有瀏覽器](#sign-out-everywhere)，包括呼叫者，並停止推播到這些 session 續期的裝置：`{"authenticated", "ended_devices"}`（只有以 bearer token 帶 hub token 的呼叫者 `authenticated` 仍是 true，bearer token 照常有效）。`--no-token` 的 hub 回 409 |
| `GET /api/instances` | 所有實例：各自是誰、摘要、連線、列表上顯示的狀態（`state`：`needs-you`、`working`、`unread`、`idle`、`muted`、`connecting`、`unreachable` 或 `stopped`）、這一列顯示的內容最近一次變動的時間（`changed_at`，RFC 3339；見[最近變動](#最近變動)），它的主機在釘選的主機中排第幾（`pin`，從 1 開始，同一台主機的實例都相同；沒有釘選就沒有這個欄位），以及 hub 看到它工作了多久（`work`：已結束區段在回應當下的 `last_24h_seconds` 和 `last_7d_seconds`，工作中時另有 `working_since`；見[工作時間](#工作時間)）；另外附上 hub 自己的版本（`hub_version`） |
| `POST /api/instances` | `{"url": …, "token": …}` 以網址加入實例 |
| `PATCH /api/instances/{id}` | `{"group": …}` 把實例放進群組，`""` 為不分組；`{"muted": true}` 把它目前在等的事靜音到改變為止（沒有在等時回 409），`false` 結束靜音；`{"pinned": true}` 把它的主機連同所有實例釘選在已釘選的主機後面，`false` 取消釘選 |
| `DELETE /api/instances/{id}` | 移除實例；釘選主機的最後一個實例移除時，釘選也一併刪除 |
| `POST /api/instances/forget` | `{"ids": […]}` 一次移除清單中此刻 `state` 為 `stopped` 的實例；回應列出實際移除的實例（`{"ids": […]}`）。沒有停止或 hub 沒有的實例維持原狀。每移除一個就送出一次 `removed` 事件 |
| `PUT /api/pins` | `{"ids": […]}` 由上而下排定釘選主機的順序，每台主機以它的一個或多個實例表示。必須列出每台釘選的主機，不能有其他主機；不符合時回 409，並在 `ids` 附上目前釘選實例的順序，例如這段期間有人釘選、取消釘選或移除了實例；hub 沒有的實例回 404 |
| `GET /api/favorites` | [我的最愛](#我的最愛)，依排列順序：`{"favorites": [{"id", "title", "text"}, …]}`；沒有標題的項目沒有 `title` |
| `PUT /api/favorites` | `{"favorites": […]}` 依這個順序整份取代。最多 100 項；標題最多 100 字、只能一行；內容不能空白，最多 20,000 字；ID 為 1 到 64 個英文字母、數字、`-` 或 `_`，不能重複。沒有 ID 的項目由 hub 指定一個；回應是 hub 保存後的清單。hub 不接受的清單回 400，什麼都不改 |
| `GET /api/providers` | [模型供應商](#模型供應商)，不含金鑰，以及清單的 revision：`{"revision", "providers": [{"id", "name", "base_url", "anthropic_base_url", "models": [{"id", "name"}], "has_key", "openrouter", "model_prices"}, …], "prices"}`。revision 是不透明的 token。`openrouter` 是替各模型選的價格，以模型 ID 為鍵：OpenRouter 模型 ID，或 `none`。`model_prices` 列出每個模型（有定義的模型，否則是供應商在上次更新時列出的，再加上有選價格的）：`{"model", "name", "choice", "openrouter", "openrouter_name", "price"}`，`choice` 是 `auto`、`chosen` 或 `none`，`price` 是 `{"input", "output", "cache_read", "cache_write", "source"}`，單位是每百萬 token 的美元，沒有價格時省略。`prices` 是 `{"enabled", "fetched_at", "models", "error"}`：hub 是否查價格、上次取得 OpenRouter 清單的時間、清單有幾個模型，以及上次失敗的原因 |
| `PUT /api/providers` | `{"revision", "providers": […]}` 整份取代，revision 帶最後一次 `GET` 或 `PUT` 拿到的值。供應商的 `api_key` 設定它的金鑰；沒有這個欄位時，只有在 `base_url` 和 `anthropic_base_url` 都沒變時才保留同一 ID 的供應商原本的金鑰，`""` 則移除金鑰。供應商的 `openrouter` 取代它選的價格；沒有這個欄位時保留，`{}` 則全部移除。最多 50 個；ID 不能重複，也不能是 `default`；網址必須是 http 或 https。回應是 `GET` 格式的清單與新的 revision。清單在那個 revision 之後已經改過時回 409，什麼都不改，請重新讀取；hub 不接受的清單、缺少 revision，或網址改了卻沒給金鑰時回 400，什麼都不改 |
| `POST /api/providers/check` | `{"id", "base_url", "anthropic_base_url", "api_key"}` 由 hub 向 `base_url` 的供應商查詢模型（`GET <base_url>/models`）：`{"models": [{"id", "name"}], "latency_ms"}`。沒有 `api_key` 時，網址沒變才用 ID 為 `id` 的供應商保存的金鑰；網址改了則不發出查詢，直接回 400。供應商沒有回傳模型時回 502，並附上原因 |
| `POST /api/providers/prices` | 重新取得 OpenRouter 的清單，並讓沒有定義模型的供應商列出模型，再以 `GET /api/providers` 的格式回應；OpenRouter 失敗時寫在 `prices.error`。不查價格的 hub 回 409 |
| `GET /api/providers/openrouter?q=` | hub 保存的清單裡，ID 或名稱含有 `q` 每個字的 OpenRouter 模型，最多 50 個：`{"models": [{"id", "name", "price"}], "fetched_at"}` |
| `POST /api/providers/sync` | Tendyard 取得含金鑰和模型價格的供應商，以所在主機的金鑰加密：`{"sealed", "nonce", "proof"}`，`proof` 把 `sealed` 綁定到請求的 `nonce`。請求寫明它的 `machine`，和事件一樣以那台主機的金鑰簽章，不需要 session |
| `GET /api/logins` | [登入憑證](#登入憑證)，不含 token：`{"logins": [{"id", "name", "agent", "expires_on", "machines": [{"name", "taken_at"}], "updated_at"}]}`。`taken_at` 是 hub 啟動後，那台主機上的 Tendyard 最後一次取得的時間 |
| `POST /api/logins` | `{"name", "agent", "token", "expires_on", "machines"}` 保存一個給 `claude` 或 `codex` 的 token；`expires_on`（`YYYY-MM-DD`）可以省略。送來的是 API 金鑰、登入檔，或主機沒有自己的金鑰時回 400；主機已有同一種 agent 的另一個 token 時回 409 |
| `PUT /api/logins/{id}`、`DELETE /api/logins/{id}` | 修改它，欄位同 `POST`（省略 `token` 時保留原本的；agent 不能改），或刪除它 |
| `POST /api/logins/sync` | Tendyard 取得所在主機的登入憑證，加密方式和供應商同步相同。只回應以主機自己的金鑰簽章的請求，用共用密鑰的拿不到 |
| `GET /api/events` | Server-sent events：先送 `instances`（全部實例和 `hub_version`，格式同 `GET /api/instances`）和 `favorites`（格式同 `GET /api/favorites`），再送 `instance`（某個實例有頁面看得到的變動，或工作時間變動滿一分鐘；最後聯絡時間只在它離線時才算）、`removed`（`{"id"}`）、`favorites`（有變動時送出全部）、`dispatch`（[issue 派工](#issues)的主機和 job，格式同 `GET /api/hosts` 和 `GET /api/jobs`，一開始和每次變動時送出）、`backup`（[資料庫快照](#儲存備份與降版)的狀況：`last`，失敗時還有 `failing_since` 和 `error`；一開始和每次快照後送出；`--backup-interval 0` 時不送）、`limits`、`usage` 和 `activity`（`{"time"}`：[用量上限](#用量上限)、用量歷史或 launcher 的數字，以及[活動](#活動)有變動，請重新讀取；一開始送出，之後分別最多每 10 秒、30 秒和一分鐘一次，另外每小時一次）、`insights`（`{"enabled", "time"}`：hub 是否接收[使用情形](#使用情形)；一開始、開關切換後，以及有新計數時最多每 30 秒一次）、`tasks`（`{"enabled", "time"}`：hub 是否保留[任務卡片](#任務)；一開始、開關切換後，以及卡片有變動時最多每 2 秒一次）、`logins`（`{"expiring": [{"id", "name", "agent", "expires_on"}]}`：有填期限的[登入憑證](#登入憑證)，一開始和每次變動後送出）、`drift`（hub 保留的[協定漂移](#協定漂移)：`entries`，每筆有 `instance_id`、`kind`、`agent`、`version`、`key`、`count`、`first_seen` 和 `last_seen`；一開始送出，有變動時最多每 30 秒一次），以及每 15 秒一次的 `heartbeat`。瀏覽器 30 秒沒有讀取串流，就會失去串流 |
| `GET /api/hosts` | 有 launcher 回報的主機：能跑的 agent、有的 repo、job 與上限，以及是否在線（`online`） |
| `DELETE /api/hosts/{name}` | 移除主機，以及 hub 為這個主機名稱記下的 launcher token，讓換了 token 的 launcher 能以同一個名稱重新加入。主機在線（`host_online`）或還有進行中的 job（`host_busy`）時回 409，請先停掉它的 job；hub 沒有這台主機時回 404 |
| `POST /api/jobs/clear` | 移除 `{"keys": [...]}`（最多 1,000 個）中已結束的 job：已完成，或已停止且主機上已經沒有它的；其他的保留。回應 `{"cleared": [...]}`，即實際移除的 key |
| `GET /api/jobs` | 各 job（一個 issue 的工作）：狀態、agent 與主機、PR、各次 run 與花費，以及最近 50 則送給 agent 的訊息（`messages`：`at`；`source` 為 `hub`、`review` 或 `comment`；`author`、`agent`；`text`，最多 2,000 字；review 另有 `review_state` 和 `comments`，即 review 的狀態和其中有幾則是針對程式碼行的留言） |
| `GET /api/github` | hub 的 GitHub App（若有：`slug`、`owner`、hub 知道時的 `owner_type`（`User` 或 `Organization`）、`html_url`、`settings_url`、`install_url`）及安裝在哪些帳號（`installations`：`account`、`account_type`、`repository_selection`（`all` 或 `selected`）、`avatar_url`、`settings_url`）；`DELETE` 讓 hub 忘掉 App，GitHub 上的 App 不受影響 |
| `GET /api/github/repos` | App 看得到的 repo，最近有 push 或變動的在前（`pushed_at`、`updated_at`） |
| `GET /api/github/issues?repo=` | repo 的 open issue；`POST` 開新 issue，帶 `assign` 時直接開工 |
| `POST /api/dispatch` | 開工、傳訊息、連結 PR、停止（`action`：`start`、`send`、`link_pr`、`stop`；`link_pr` 的 `pr_url` 必須是該 issue 所屬 repository 的 `https://github.com/<owner>/<repo>/pull/<n>`，否則回 400）；也接受 `--dispatch-token`。`start` 在 job 於主機上進入 `starting` 時就回應，之後的狀態由串流和 `GET /api/jobs` 得知 |
| `GET /api/activity?tz=&days=` | 最近 `days` 天（1 到 371，預設 371，即 53 週）每天的[活動](#活動)（來自用量紀錄），由舊到新，依 `tz` 指定的時區（IANA 名稱，例如 `Asia/Taipei`；預設 UTC）劃分：`{"days": [{"date": "2026-11-10", "work_seconds", "usd", "tokens": {"input", "output", "cache_write", "cache_read", "total"}}, …], "since", "time_zone"}`。`since` 是 hub 開始記錄的那一天（同一時區）；每一小時算在它開始的那一天。不接受的時區或天數回 400 |
| `GET /api/accounts/limits` | 訂閱帳號的[用量上限](#用量上限)：`{"accounts": [{"id", "agent", "label", "email", "organization", "plan", "inferred", "names", "instances": [{"id", "name", "hostname", "account", "connected", "last_seen"}], "machines", "last_seen", "observed_at", "stale", "windows": [{"id", "label", "used_percent", "resets_at", "window_seconds", "status", "reset", "observed_at"}]}]}`，最接近上限的在前，過期的（一天內沒有取樣）在後；每個帳號的時段以最滿的在前。`id` 和摘要中的相同（`usage.account.id`）；`names` 是它使用的 Tendyard 帳號；`reset` 表示時段的重置時間已過；`inferred` 標示不說明自己帳號的 agent（Antigravity CLI），每台機器一個 |
| `GET /api/accounts/limits/{id}?days=` | 一個帳號最近 `days` 天（1 到 30，預設 14）的取樣：`{"id", "days", "windows": [{"id", "label", "samples": [{"observed_at", "used_percent", "resets_at", "status"}]}]}`，由舊到新，從那段期間之前的最後一筆開始。時段的數值維持到下一筆取樣，或在它的 `resets_at` 先到時歸零。不接受的天數回 400，hub 沒有的帳號回 404 |
| `GET /api/wrapped?year=&tz=` | 年度回顧：`year`（預設是 `tz` 時區的今年；1970 到今年）在 `tz` 指定時區的[活動](#活動)，算法和 `GET /api/activity` 相同，從 1 月 1 日或 `since` 中較晚的一天（`from`）到 12 月 31 日或今天（`to`；`since` 之前的年份兩者都是空字串）：`{"year", "time_zone", "from", "to", "since", "breakdown_since", "work_seconds", "usd", "tokens", "active_days", "longest_streak": {"days", "from", "to"}, "current_streak", "best_month": {"month", "work_seconds"}, "best_weekday": {"weekday", "work_seconds"}, "busiest_day": {"date", "work_seconds"}, "months": [{"work_seconds", "usd"}, …12], "weekdays": [{"work_seconds"}, …7，星期日在前], "days": [{"date", "work_seconds"}, …], "agents": [{"agent", "work_seconds", "usd"}, …], "projects": [{"name", "work_seconds", "usd"}, …5], "instances", "dispatch": {"issues", "pull_requests", "merged"}}`。有工作的一天算活躍；`current_streak` 連續到今天，今天還沒有工作時連續到昨天（過去的年份為 0）；同分取最早的；沒有工作時 `best_month`、`best_weekday` 和 `busiest_day` 為 `null`。`agents`、`projects`（工作最多的五個）和 `instances`（有工作的專案數）來自用量紀錄，從 `breakdown_since` 開始（沒有任何資料時是空字串），每一小時算在它所在的當地日期；`dispatch` 來自派工的數字，UTC 日期算在它中午所在的當地日期。`merged` 計算帶著 pull request 結束為 done 的 job：hub 分不出 pull request 是合併還是關閉。不接受的年份或時區回 400 |
| `GET /api/usage/history?range=&by=&tz=&format=` | `range`（`7d`、`30d`、`90d` 或 `365d`，即含今天的最近幾天；`month` 或 `year`，即本月或今年；預設 `30d`）每天的[用量紀錄](#趨勢)，依 `tz` 指定的時區（預設 UTC）劃分，並依 `by`（`agent`、`type`、`machine`、`provider`、`model` 或 `group`；預設不分）分成系列：`{"range", "by", "time_zone", "from", "to", "since", "totals", "series": [{"key", "label", "machine", "usd", "tokens", "work_seconds"}, …], "days": [{"date", "usd", "tokens", "work_seconds", "series": [{"key", "usd", "tokens", "work_seconds"}, …]}, …]}`，`tokens` 和 `GET /api/activity` 的相同。`series` 花費最多的在前；`since` 是 hub 有用量資料的第一天。`work_seconds` 不依 `provider` 或 `model` 分開。`format=csv` 以 CSV 回傳相同內容（`text/csv`，附件）：`date`、`by` 的鍵和它的 `label`、`usd`、`input_tokens`、`output_tokens`、`cache_write_tokens`、`cache_read_tokens`、`total_tokens`、`work_seconds`，每天每個有數字的系列一列（沒有 `by` 時每天一列）。不接受的區間、分段、時區或格式回 400；沒有資料庫的 hub 回 404 |
| `GET /api/insights?range=&format=` | `range`（`7d`、`30d` 或 `90d`，含今天在內的最近幾天，UTC；預設 `30d`）的[使用情形](#使用情形)：`{"enabled", "range", "from", "to", "total", "devices", "framing", "features": [{"name", "surface", "count", "phone", "desktop"}], "unused": [{"name", "surface"}], "funnels": [{"dialog", "opened", "done", "cancelled", "failed"}], "waits": [{"kind", "by", "count", "p50_ms", "p90_ms", "approve", "deny", "answer", "cancel"}], "errors": [{"name", "surface", "variant", "error", "count"}], "friction": [{"name", "variant", "error", "count"}]}`。`format=csv` 以 CSV 回傳這段期間的每一列：`date`、`event`、`surface`、`device`、`framed`、`agent`、`result`、`variant`、`error`、`count`、`sum_ms`、`p50_ms`、`p90_ms`。不接受的期間或格式回 400 |
| `POST /api/insights` | hub 頁面的事件：`{"events": [{"name", "device", "variant", "result", "error", "agent"}, …]}`，最多 200 筆，每筆都必須是清單裡的事件，且只帶它允許的內容；回應 `{"enabled"}`，關閉時為 false（事件已丟棄）。清單以外的事件、屬性或值，或不認得的欄位，回 400 |
| `PUT /api/insights/settings` | `{"enabled"}` 開啟或關閉使用情形；回應 `{"enabled", "time"}` |
| `GET /api/org-report` | hub 是否[向組織回報](#向組織回報)：`{"enabled"}`，開啟時另有 `organization`、`person`、`address`、`since`、`sent_through`、`sent_at` 和最近一次的 `error`；絕不包含連結裡的金鑰 |
| `GET /api/org-report/day?day=` | 某個 UTC 日期（預設昨天）的數字，格式和回報時相同 |
| `POST /api/org-report/look-up` | `{"link"}`：這是誰的連結，並以昨天的數字作為 `example`；不會開啟任何東西。不是連結時回 400，收集服務拒絕或沒有回應時回 502 |
| `PUT /api/org-report` | `{"link"}`：從今天起向那裡回報 |
| `DELETE /api/org-report?erase=` | 停止回報；加上 `erase=true` 時先請收集服務清除回報過的數字，清除失敗（502）就維持回報 |
| `GET /api/tasks?q=&status=&instance=&handed=&latest=&stacked=&limit=&offset=` | [任務卡片](#任務)，最近開始的在前：`{"enabled", "agents", "tasks", "has_more"}`，`agents` 表示 [agent 能不能查詢](#讓-agent-查詢任務)。`q` 是要找的詞，每個都要符合（最多 200 個字元）；`status` 是 `running`、`completed`、`failed` 或 `limited`；`instance` 是實例的 ID；`handed=open` 只列[交辦的](#追蹤交辦的任務)、還沒接受也沒放棄的任務；`latest=true` 略過已有下一輪重做的；`stacked=true` 只列每個實例最新的一張，其他的只在排隊中或執行中時列出（不能和 `q`、`status`、`instance`、`handed` 併用）；`limit` 為 1 到 100（預設 50）。每個任務有 `id`、`instance`、`instance_name`、`machine`、`agent`、`directory`、`session_id`、`session_name`、`message_id`、`status`（另有 `queued`，表示已交辦但還沒開始；實例已不在執行它，或沒有這個排隊中的任務時有 `gone`）、`started_at`、`ended_at`、`prompt`、回覆的節錄 `excerpt`、`errors`、`cost`、`review`、`handed_at`、`redo_of`，重做過的還有各輪的 `rounds`，每筆是 `{"id", "status", "gone", "started_at", "prompt", "review", "usd"}`。使用 `stacked=true` 時，實例最新的一張有 `earlier`，說明下面收著什麼：`{"count", "failed", "to_review"}` |
| `GET /api/tasks/overview?tz=` | 任務的概況：`running`、`to_review`（也就是 `handed=open` 列出的數量）和 `days`，即時區 `tz`（例如 `Asia/Taipei`，預設 UTC）的最近 7 天，每天是當天結束的任務的 `{"date", "completed", "failed", "limited", "seconds", "usd"}` |
| `POST /api/tasks` | `{"instance", "prompt", "redo_of"}` 為即將送給實例的任務（`POST /i/{id}/message`，內容相同）保留一張 `queued` 卡片，`redo_of` 是它要重做的卡片（可省略）。這個呼叫本身不會送出任何內容。回 201 和卡片；任務開始後，用同一個 `id` 仍找得到它的卡片。hub 收不到該實例的任務時回 404，任務卡片關閉時回 409 |
| `GET /api/tasks/{id}` | 完整的卡片：清單有的欄位，加上 `reply`、回覆更長時的 `reply_cut`，以及 `events`，每筆是 `{"at", "action", "actor"}`。hub 沒有的卡片回 404 |
| `POST /api/tasks/{id}/review` | `{"verdict", "note"}`，`verdict` 是 `accepted`、`redo` 或 `abandoned`，`""` 則取消評價；備註最多 2,000 個字元。回應卡片；排隊中的卡片回 409 |
| `DELETE /api/tasks/{id}` | 清空卡片；回應剩下的內容，含 `deleted_at`。排隊中的卡片會整張移除（204），但任務仍在 agent 的佇列裡 |
| `PUT /api/tasks/settings` | `{"enabled"}` 決定 hub 是否保留新的卡片，`{"agents"}` 決定 [agent 能不能查詢](#讓-agent-查詢任務)；沒給的維持不變。回應 `{"enabled", "agents", "time"}` |
| `GET /api/tasks/similar?text=` | 做過類似 `text` 的每個實例，各列出最相似的一個[任務](#任務)：`{"tasks": [{"id", "instance", "prompt", "score"}]}`，`score` 是它含有多少 `text` 的用詞，少見的詞比重較高，從 0 到 1，你接受過的任務再加四分之一；最相似的在前，不含需要重做或放棄的 |
| `GET /api/repos` | 各主機的 [git repo](#git-repo)，最近使用的在前：`{"repos": [{"name", "host", "path", "branch", "used_at", "machine", "instances"}]}`，`instances` 是有它的實例 ID |
| `POST /api/agents/query` | [`agentapi mcp`](cli.zh-TW.md#agentapi-mcp) 的查詢：`{"machine", "tool"}`，`tool` 是 `search_tasks`（`query`、`status`、`offset`）、`get_task`（`id`）或 `list_agents`（`repo`），以主機自己的金鑰簽章，不需要登入。回應多張卡片、一張卡片或 `{"agents"}`；簽章錯誤回 401，使用共用 secret 或不開放 agent 查詢時回 403，已刪除的卡片回 410 |
| `GET /api/usage/machines` | 每台主機的 launcher 最近一次的回報（見[花費](#花費)）：`{"machines": [{"machine", "reported_at", "scopes": [{"scope", "agent", "directory", "outside", "day_usd", "week_usd", "day_tokens", "week_tokens"}, …]}, …]}`，只列最近 15 分鐘內回報、且最近 7 天有花費或 token 的 scope；`outside` 表示從沒有 Tendyard 實例回報過的 scope |
| `POST /api/usage/report` | launcher 的用量回報，用它的主機自己的金鑰簽章（不接受共用密鑰），不需要登入：`{"machine", "scopes": [{"scope", "agent", "directory", "day_usd", "week_usd", "day_tokens", "week_tokens", "hours", "days"}, …]}`，`hours` 和摘要的 `spend.hours` 相同（48 個），`days` 和 `GET /spend/history` 的相同。hub 以 `from` 要求時，scope 的 `days` 會附上 `days_from`。回傳 `{"backfill": [{"scope", "from", "before"}, …], "refused": [scope, …]}`：hub 想要 `before` 之前那些日子的 scope（有 `from` 時，是從它開始那些小時的日子：hub 漏掉的小時），以及 hub 記在其他主機下的 scope。簽章不是所指主機的回 401，共用密鑰回 403，重送的副本回 409 |
| `GET /api/push` | hub 的[推播](#推播)金鑰，瀏覽器以它訂閱：`{"public_key"}`（VAPID，base64url） |
| `PUT /api/push/subscription` | `{"endpoint", "keys": {"p256dh", "auth"}, "label", "enable"}`，即瀏覽器的 `PushSubscription.toJSON()` 加上 `label`（這是什麼裝置）和 `enable`（正在這台裝置上開啟推播時），把這個瀏覽器加進 hub 推播的裝置，或為它續期並保留它的設定，回傳這台裝置，格式同 `GET /api/push/devices` 列出的。endpoint 必須是 https，而且位在瀏覽器的推播服務（或 `--push-service-hosts`），否則回 400。以 `DELETE /api/push/devices/{id}` 移除的裝置，除非 `enable` 為 true，否則回 410。帶著 session cookie 時，裝置會保留到那個 session 結束；頁面每次載入都會再送一次。最多 50 個：超過時，新的取代最舊的 |
| `GET /api/push/devices` | hub 推播的裝置，不含 endpoint 和金鑰：`{"devices": [{"id", "label", "created_at", "renewed_at", "expires_at", "last_sent_at", "last_error", "last_error_at", "finished", "issues", "groups", "pinned", "quiet_hours"}]}`。`id` 是 endpoint 的 SHA-256 開頭，以十六進位表示；`quiet_hours` 是 `{"start", "end", "time_zone"}`（`HH:MM` 和 IANA 時區），沒有設定時省略 |
| `PATCH /api/push/devices/{id}` | 修改裝置的設定，只改有送的欄位：`finished`、`issues`、`groups`（`""` 代表沒有群組的 agent；空的且 `pinned` 為 false 時，代表所有 agent）、`pinned`、`quiet_hours`（`{}` 會移除）。回傳這台裝置；不接受的時間或時區回 400，沒有這台裝置時回 404 |
| `DELETE /api/push/devices/{id}` | 停止推播到某台裝置，並拒絕它的頁面續期，直到那台裝置重新開啟推播（`enable`）；回 204，沒有這台裝置時回 404 |
| `DELETE /api/push/subscription` | `{"endpoint"}`，停止推播到這個瀏覽器；回 204 |
| `POST /api/push/test` | `{"endpoint"}`，送一則測試通知到這個瀏覽器，推播服務收下後回 204；hub 沒在推播的瀏覽器回 404，推播服務已結束訂閱時回 410（hub 隨即忘掉它），其他拒絕回 502 |
| `GET /api/join` | 主機加入 hub 用的資訊：`urls` 的每一項是一個 webhook 網址（`url`）和這個位址所在的網路介面（`interface`；`--bind` 的位址沒有），順序和啟動時的 log 相同；只有設了 token、而且仍接受共用 secret 的 hub 才會附上它（`secret`，並帶 `secret_shown: true`） |
| `/i/{id}/…` | 透過 hub 存取實例自己的 API 和聊天介面；頁面用 `POST /i/{id}/update` 更新實例，用 `DELETE` 取消，並用 `POST /i/{id}/agent/update` 更新它的 agent CLI，同樣用 `DELETE` 取消（見[更新 agent CLI](api.zh-TW.md#更新-agent-cli)）。`GET /api/instances` 的摘要裡有各實例的 `agent_cli`：CLI 的版本、能否更新，以及更新進行到哪裡 |

瀏覽器 API 需要 session cookie 或 `Authorization: Bearer <hub token>`；`/api/session` 負責登入。同一個位址
10 分鐘內送錯 10 次 token 後，它的登入和帶 bearer token 的請求不論送什麼 token 都會回 429，附 `Retry-After`；
在 `/api/dispatch` 送錯的 bearer token（既不是 dispatch token 也不是 hub token）也算在內。
主機對 `/hooks`、`/api/providers/sync`、`/api/logins/sync`、`/api/machines/rotate` 與 `/api/github/token` 的請求改用主機的簽章；其中換取 token 的請求
還需要 launcher 的 host token。`/api/machines/enroll` 需要加入碼。`/api/dispatch` 也接受 dispatch token。任何回應裡都不會出現實例 token。
請求被拒或失敗時回
`{"code": …, "message": …, "error": …}`：`code` 是端點自己的錯誤碼（例如 `host_online`），或 snake
case 的 HTTP 狀態（例如 `not_found`）；`error` 和 `message` 相同。

### 檔案

| 檔案 | 寫入者 | 內容 |
| --- | --- | --- |
| `~/.agentapi/config.yaml` | `agentapi hub join` | hub 的 webhook、主機的金鑰（`webhook-secret`）和名稱（`hub-machine`），以及 `allow-update`，每個 `agentapi server` 和 launcher 都會讀取 |
| `~/.agentapi/instances/` | `agentapi server` | 這台主機上執行中的實例，供 `join` 和 `agentapi list` 使用 |
| `~/.agentapi/hub/hub.db` | `agentapi hub serve` | hub 的 SQLite 資料庫（0600，hub 執行時旁邊會有 `hub.db-wal`；`--state <name>.json` 則是 `<name>.db`）：hub 記得的實例、它們的群組和釘選、各自最近一次變動的時間、最近 7 天各自工作的區段、hub 最後一次讀到各自摘要的網址，以及手動加入的實例的 token；[我的最愛](#我的最愛)；[用量紀錄](#趨勢)：每個 scope 依供應商和模型分開的花費和每個實例的工作時間，一年又一天內逐小時（UTC）、兩年內逐 UTC 日期，含 6.2 之前的 hub 記錄的[活動](#活動)；年度回顧用的派工數字；訂閱帳號的[用量上限](#用量上限)，含電子郵件地址和 30 天的取樣；[使用情形](#使用情形)依 UTC 日期保留 90 天的計數，以及是否開啟；簽章仍有效的事件的 delivery ID；[issue 派工](#issues)的主機（含 launcher 的 token）和 job；GitHub App 與它的私鑰；[模型供應商](#模型供應商)和它們的金鑰；[主機](#主機)的金鑰和加入碼的雜湊；[推播](#推播)金鑰（VAPID）和裝置；[向組織回報](#向組織回報)的位址和連結裡的金鑰；以及 OpenRouter 價格的副本 |
| `~/.agentapi/hub/backups/` | `agentapi hub serve` | hub 資料庫的快照 `hub-<UTC 時間>.db`，以及 schema 遷移前的副本 `hub-<UTC 時間>-before-v<N>.db`（0600，目錄 0700），含有相同的機密（見[儲存、備份與降版](#儲存備份與降版)） |
| `~/.agentapi/hub-providers.json` | `agentapi server` | 每台主機上、設定檔旁邊：hub 上次回應的供應商，以主機的金鑰加密；下次啟動時在 hub 回應前先拿來用 |
| `~/.agentapi/hub-logins.json` | `agentapi server` | 每台主機上、設定檔旁邊：hub 上次給它的[登入憑證](#登入憑證)，以主機的金鑰加密 |

### 儲存、備份與降版

hub 把它知道的一切保存在 `--state` 旁的一個資料庫，以 `--state` 命名：預設的 `instances.json` 是
`hub.db`，`<name>.json`（或不以 `.json` 結尾的 `--state`）是 `<name>.db`。每個變動會立刻反映在記憶體，並在一秒內寫進
資料庫，和一起發生的變動放在同一個 transaction：派工的一輪和它加到年度回顧裡的數字要嘛都保留、要嘛都遺失，
所以當機也不會把一輪算兩次。hub 停止時會寫入還沒寫的部分。同一時間只有一個 hub 能開啟同一個資料庫；
`--state` 相同的第二個 hub 無法啟動。`--state` 不同的 hub 可以放在同一個目錄，各用各的資料庫
（`--state hub.json` 會和預設的 hub 共用 `hub.db`，所以別在它旁邊用這個名稱）。較新的 hub 的資料庫會讓較舊的 hub 停下，以免不認得那些資料表的 hub 寫入它。

**5.16 以前的 hub** 用的是 JSON 檔案（`instances.json`、`activity.json`、`instances.deliveries.json`、
`dispatch.json`、`github-app.json`、`providers.json`、`push.json`、`openrouter.json`）。這個 hub 不讀它們：
還沒有資料庫的 hub 若在 `--state` 旁看到其中任何一個，就不啟動，並指出是哪個檔案。先用 Tendyard 5.24
在那個目錄啟動一次，讓它把檔案匯入資料庫，再換成這個 hub。`--state` 是其他名稱的 5.17 hub 在
`<name>.json.pre-sqlite` 旁留下的 `hub.db` 也一樣：5.18 到 5.24 會把它改名為 `<name>.db`，只做一次。

**備份**：hub 啟動時和執行中每天一次，會把資料庫的快照存到旁邊的 `backups`：
`~/.agentapi/hub/backups/hub-<UTC 時間>.db`（`<name>.db` 則是 `<name>-<UTC 時間>.db`）。每份快照都是
hub 寫入中取得的一致副本（SQLite 的 `VACUUM INTO`），要嘛完整、要嘛不存在，不會只寫一半。hub 保留最近
7 天每天最新的一份，以及最近 4 週每週最新的一份，大約一個月、9 到 11 個檔案，同名的較舊快照會刪掉；
重新啟動會取代當天較早的那份。快照含有資料庫裡的機密，所以檔案是 0600、目錄是 0700
（見[安全性](security.zh-TW.md#hub-的資料庫和它的備份含有機密)）。`--backup-interval`、`--backup-dir`、`--backup-keep-days` 和
`--backup-keep-weeks` 可以調整，`--backup-interval 0` 則關閉備份（見[參考資料](#agentapi-hub-serve)）。新版本要變更資料庫的 schema 之前，
hub 也會先把原本的資料庫複製成 `hub-<UTC 時間>-before-v<N>.db`（`N` 是新的 schema），複製失敗就不啟動，
除非備份已關閉。輪替永遠不會刪除這些副本，每次變更 schema 的升級留一份；舊的請手動刪除。
快照失敗（磁碟滿了、hub 無法寫入目錄）時會記錄在 log，一分鐘後重試，間隔每次加倍、最長一小時；在成功之前，
收件匣會顯示資料庫沒有備份，以及原因。要撐過硬碟故障，請把 `backups` 目錄複製到別台機器。

**還原**快照時先停掉 hub：

```sh
systemctl --user stop agentapi-hub
agentapi hub restore ~/.agentapi/hub/backups/hub-20261218T030000Z.db
systemctl --user start agentapi-hub
```

`agentapi hub restore <snapshot>` 在有 hub 開著資料庫時會拒絕，不是完整 hub 資料庫的檔案、或較新的 hub
的快照（schema 比這個程式新）也會拒絕。它會把被取代的資料庫留在旁邊，命名為
`hub.db.before-restore-<UTC 時間>`，再把快照複製進去。hub 有自己的 `--state` 時要一併傳入。確認 hub
運作正常後，再刪掉留下的資料庫。停止的 hub 的 `hub.db` 本身也是一份備份：停止的 hub 不會留下 `hub.db-wal`。

**降版**：停掉 hub，再用舊版的程式在同一個資料庫上啟動，前提是那個程式認得資料庫的 schema：較新的 hub 的
資料庫會讓較舊的 hub 停下。5.17 到 6.0 的 hub 共用同一個 schema。Tendyard 6.1 為[用量上限](#用量上限)新增了
資料表，所以 6.1 之前的 hub 會拒絕它的資料庫；6.2 把[活動](#活動)併進用量紀錄，又為 launcher 的數字和
協定漂移新增了資料表，所以 6.2 之前的 hub 會拒絕 6.2 的資料庫；6.5 為 [使用情形](#使用情形) 新增了
資料表（schema 7），6.5 之前的 hub 會拒絕；6.6 新增了[任務卡片](#任務)（schema 8），6.6 之前的 hub 會拒絕；6.9 又記下任務是不是你交辦的和它的各輪（schema 9），6.9 之前的 hub 會拒絕：要回到舊版，請[還原](#儲存備份與降版)升級時留下的副本
（`hub-<UTC time>-before-v<N>.db`），之後的變動會遺失。

<a id="限制"></a>

## hub 的能力受實例連線與共用權限限制

- hub 對所有實例都提供它自己版本的聊天介面。hub 和各實例請使用相同的 Tendyard 版本；哪些不同，
  見[版本](#版本)。
- 所有人共用一個 hub token：沒有個別帳號或權限，登入的人也共用同一份[我的最愛](#我的最愛)。
- [工作時間](#工作時間)只有 hub 看到的部分：hub 還沒有這項功能之前、hub 停機或連不到 agent 的期間都
  不算。一個 hub 也不知道另一個 hub 算了多少。
- [活動](#活動)從 hub 執行有這項功能的版本那天，或用量紀錄從 agent 紀錄檔讀到的第一天開始。hub 沒聽到的
  小時，會在 agent 再次回報、而它的紀錄檔還留著時，以整天的形式從紀錄檔補回來；那些小時 hub 自己的工作
  時間仍然不會計入。派工的數字從 hub 執行有這項功能的版本那天開始，而且沒合併就關閉的 pull request 也算成
  已合併。
- 實例清單會監看手動啟動的實例、開啟它們的聊天介面，也能在主機允許時更新，但不能啟動或停止它們。
  Issues 頁則透過各主機的 launcher 啟動或停止 issue job。
- [推播](#推播)需要以 https 開啟 hub 的頁面，hub 也要連得到網際網路；iPhone 只有把 hub 加到主畫面
  才收得到。每個實例只有一個 webhook，而 hub 已經用掉了。
