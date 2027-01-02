# 聊天介面導覽

[English](chat-ui.md) | 繁體中文

`agentapi` 內建的 `/chat` 聊天介面讓你從桌面或手機交辦工作、檢查成果與回答 agent，使用的
[HTTP API](api.zh-TW.md#http-api-參考) 與其他用戶端相同。

- **交辦工作：**輸入任務、附加檔案，選擇訊息何時送到 agent。
- **追蹤執行：**閱讀對話、工具呼叫、思考筆記與 subagent 步驟。
- **做出決定：**回答請求，調整模型、權限與用量控制。
- **檢查工作區：**開啟檔案、差異、先前工作階段與共用 shell 終端機。
- **保持連線：**透過提醒、對話快取與 hub 跨主機追蹤 agent。

截圖和動畫是 Tendyard v5.24.0 搭配內建 `native-demo` agent 處理一個小型範例網站的畫面；
demo 的回覆、工具結果、模型和用量都是模擬的。動畫會
在滑鼠指標所在及點擊的位置畫上藍點。[scripts/capture-docs.mjs](../scripts/capture-docs.mjs)
可以重新擷取所有截圖和動畫（見[截圖說明](screenshots/README.md)）。

## 目錄

- [視窗把 agent 狀態與工作控制放在一起](#視窗)
- [每項任務把提示、步驟與回覆放在一起](#任務與對話紀錄)
- [輸入框可立即交辦或把訊息排入佇列](#送出任務)
- [工作階段控制可調整 agent 的工作方式](#agent-設定)
- [決策卡片收集 agent 等待的回覆](#請求與決策卡片)
- [檔案檢視器整合原始內容、預覽與差異](#檔案)
- [Explorer 集中提供工作階段紀錄、檔案與整合設定](#工作階段瀏覽器)
- [Lineage 顯示各 subagent 做了什麼](#lineage)
- [終端機在 agent 目錄中執行 shell 指令](#shell-終端機)
- [工作階段詳細資訊識別 agent 並設定提醒](#工作階段詳細資訊與提醒)
- [手機版把對話與決策控制留在可操作範圍](#手機)
- [hub 在同一個聊天介面開啟各主機的 agent](#hub)
- [串流重新連線時，快取可先還原對話紀錄](#連線與快取)

<a id="視窗"></a>

## 視窗把 agent 狀態與工作控制放在一起

![聊天介面中的兩個已完成任務：提示詞、工具呼叫、思考旁註和輸入框](screenshots/chat-desktop.png)

- **標頭。** agent 的標誌（Claude、OpenAI（Codex）、Pi 的 logo，Antigravity CLI 則是 Gemini 的星芒，其他 agent 是色塊）和類型、工作階段名稱和 Tendyard 版本。右側是狀態（Ready、附計時器的
  Working 或 Needs you；點一下會開啟[工作階段詳細資訊](#工作階段詳細資訊與提醒)）、到目前為止
  用掉的 token 數，以及[搜尋](#搜尋)、[shell 終端機](#shell-終端機)、[Explorer](#工作階段瀏覽器)和[外觀](#外觀)的按鈕。
- **對話紀錄。** 每個任務一個區塊，由舊到新排列。左欄顯示每個任務的開始時間和花了多久。
- **輸入框。** 訊息欄和工具列：權限模式、模型與推理強度，以及 context 用了多少；
  接著是附件按鈕、更多輸入選項和送出按鈕。上方的狀態列顯示 agent 正在做什麼，下方那一行列出可用的按鍵。
- 右下角的 ↑ 和 ↓ 按鈕會跳到上一個和下一個任務。
- 停在對話最底部時，新內容一進來畫面就跟著捲動。往上捲動閱讀時，畫面停在原處：agent 回覆或佇列中的
  訊息送出時，都不會把你拉走，捲到底的按鈕會顯示新增了幾則。你自己送出訊息時，畫面才會捲到最底部。

![送出任務：agent 思考、執行工具，然後回覆](screenshots/demo-task.gif)

<a id="外觀"></a>

### 外觀選單設定這個瀏覽器的主題和背景

標頭上的太陽或月亮（hub 則在清單上方）會開啟 **Appearance** 選單。**Theme** 可選 Light、Dark 或 Same as
the device（跟著裝置）。**Background** 是頁面的中性底色，深淺主題各有一套：

- **Gentle**（預設）：淺灰，深色主題則是柔和的深灰，適合整天開著的頁面。
- **Crisp**：接近全白或全黑，對比最高。
- **Paper**：偏暖的米白，深色主題則是偏暖的深色。

![Appearance 選單：Light、Dark 或 Same as the device，以及 Gentle、Crisp、Paper 三種背景](screenshots/appearance.png)

比較時選單不會關閉。每個瀏覽器各自記住選擇，hub 和在裡面開啟的聊天介面共用同一個。顏色的意思不會跟著
改變：綠色是可以按的和已選取的，狀態旁的琥珀、藍、綠、紅則代表那個狀態。

<a id="任務與對話紀錄"></a>

## 每項任務把提示、步驟與回覆放在一起

你送出的每則訊息都會開始一個任務。任務會先在標示「You」的色塊中顯示你的提示詞，接著是 agent 的標誌和名稱，再依序呈現
它做了什麼：以 Markdown 顯示的回覆、每個工具呼叫各一列，以及思考內容。任務的標頭會
顯示編號和狀態（Queued、Working、Waiting for you、Done、Failed 或 Limit reached）、工作中時
的 Stop 按鈕，以及 ⋯ 選單。狀態由伺服器的[任務](api.zh-TW.md#任務)決定：agent 回報錯誤或
結束時顯示 Failed，滑鼠移上去可看第一個錯誤；因用量限制停止時顯示 Limit reached，可看 agent 的訊息。
工具呼叫與思考內容的任務歸屬也由伺服器指定。

steer 進執行中任務的訊息會留在那個任務裡：依送出的時間出現在 agent 的步驟之間，標示為
*steered*，任務的編號、狀態和花費都不變。編號與伺服器的任務一致，和 `GET /tasks`、
webhook 及 hub 的計數相同。

寬螢幕上，開始時間與耗時顯示在左側空白處；窄螢幕上則接在標頭的任務編號後。
Claude Code、Codex 和 Pi 另會顯示任務執行期間的模型呼叫花費，含 subagent，
依供應商牌價計算。任務之間的呼叫，例如壓縮，不算入任何任務。

這是 API 等價金額，訂閱方案不按此收費。滑鼠移上去可看呼叫次數與 token。花費會在回合結束時，
以及執行期間每 15 秒更新。計算與價格設定見[工作階段花費](agents.zh-TW.md#工作階段花費)。

![任務的時間軸：開始時間、耗時和花費](screenshots/task-cost.png)

<a id="工具呼叫"></a>

### 展開工具列即可查看輸入與結果

![展開的工具呼叫，包含它的輸入和結果](screenshots/tool-call.png)

每個工具呼叫占一列：指令（`$ ls`）或工具名稱、狀態（等待核准、錯誤、失敗指令的結束代碼）、
耗時和結果的預覽。點一下這一列就能看到工具的輸入和完整結果。讀取、寫入或編輯檔案的工具，列上的檔名會
開啟[檔案檢視器](#檔案)；展開的呼叫會列出涉及的檔案，並以 diff 顯示變更，點一下可看原始輸入。圖片
形式的工具結果（Claude Code 讀取截圖、Codex 的 `view_image`）會顯示為縮圖，點開後可以[放大](#image-zoom)。

<a id="思考內容"></a>

### 思考筆記顯示在對應步驟旁

寬螢幕上，思考內容以旁註顯示在對應步驟右側。步驟旁的旁註不會比步驟本身高，放不下的部分會淡出。
下方的 **Show all** 會顯示全部旁註並讓出空間，所以長篇思考不會在對話中間撐出空白；長旁註先顯示
六行，點選可展開。窄螢幕上則收合為任務中的一行「Thinking · *標題*」。

<a id="訊息與較長的任務"></a>

### 長任務依需要展開較早的步驟

每則 agent 訊息都有按鈕，可以改以原始文字而非 Markdown 顯示（每則訊息分開切換）、在訊息中
搜尋，以及複製；你的提示詞則有複製按鈕。比欄位寬的表格可以左右捲動，右側還有內容時邊緣會
出現陰影；點選表格右上角的按鈕（觸控螢幕上一律顯示）可在與視窗同寬的彈出視窗中開啟表格。
步驟很多的任務只會顯示最近的 40 個步驟，**Show *n* earlier steps** 會顯示其餘步驟。標明語言的
程式碼區塊（```` ```go ````）會依語法上色；頁面第一次載入時，顏色會比文字晚一點出現。訊息會保留
換行；緊接在一行文字下方的編號行（「還要確認：」下一行的 `3. …`）會從那個編號開始顯示成清單，
Markdown 檔案則不會這樣處理。

從顯示後的 Markdown（訊息、任務的 Markdown 預覽、Markdown 檔案的預覽）選取文字複製時，複製的是
Markdown 原文：清單符號與縮排、程式碼區塊的圍欄、強調和連結都和原始內容一樣；程式碼以外跳脫標點的反斜線（`\*`、`\_`）會拿掉。選取範圍的開頭或
結尾落在連結、強調、程式碼區塊或表格裡時，會整段帶上。貼到富文字編輯器時，貼上的仍是有格式的文字。

![mermaid 程式碼區塊的預覽：部署流程圖符合視窗大小，並有 − Fit + 可縮放](screenshots/mermaid-preview.png)

`mermaid`（或 `mmd`）的程式碼區塊在複製按鈕旁有一個一律顯示的 **Preview diagram** 按鈕，你的
訊息、agent 的訊息和[檔案檢視器](#檔案)中的 Markdown 檔案都有。它會在彈出視窗中以聊天介面的
主題畫出圖表，預設符合視窗大小；− 和 + 以 25% 為一級在 25% 到 400% 之間縮放，中間的按鈕在
Fit 和 100% 之間切換。聊天介面第一次開啟圖表時才載入 Mermaid，並以 Mermaid 的 strict 安全
等級繪製：不執行指令碼，也不啟用點擊處理程式與 HTML 標籤。無法解析的圖表會顯示 Mermaid 的錯誤訊息。

<a id="長對話"></a>

### 往回捲動時才載入較早任務

對話紀錄只顯示最近 5 個任務，**Show *n* older tasks** 會顯示聊天介面已有的其他任務。連線時，
介面只向伺服器取得最近 20 個任務，所以開啟跑了好幾個月的對話，也不必先載入全部紀錄。捲到最上面，或按 **Show earlier tasks**，介面會再讀之前的 20 個任務，你正在看的內容會留在
原位。任務編號由伺服器提供，所以會把還沒載入的任務也算進去。

長對話會分批送達：最新的任務先到，每個任務連同回覆一起送來，較早的任務隨後補在上方。全部到齊
之前，對話紀錄頂端會顯示 **Loading the conversation…**，還沒收到回覆的任務會在提示下方顯示
**Loading the reply…**。

<a id="任務選單"></a>

### 任務選單可預覽、複製與匯出單項任務

![任務選單，包含 Preview Markdown、Copy task and output 和 Export Markdown](screenshots/task-menu.png)

任務標頭的 ⋯ 按鈕會把任務轉成 Markdown：提示詞、agent 的輸出，以及每個工具呼叫及其輸入與
結果。**Copy task and output** 複製到剪貼簿，**Export Markdown** 下載成檔案，
**Preview Markdown** 則先預覽，並提供 Copy 和 Download 按鈕。

![任務的 Markdown 預覽，附有 Copy 和 Download](screenshots/task-preview.png)

<a id="搜尋"></a>

### 搜尋會尋找已載入任務中的文字

![在對話紀錄中搜尋「notes」：符合的結果會醒目標示並計數](screenshots/search.png)

搜尋按鈕（⌘F / Ctrl+F）會在對話紀錄上方開啟搜尋列。搜尋列會計算符合的任務數和符合處數並
醒目標示，可用箭頭逐一切換。旁邊的選單可以只列出執行中、排隊中、失敗、因用量限制停止、
已完成，或有工具錯誤的任務。搜尋期間，符合的訊息會以純文字顯示，較長任務的每個步驟都會
顯示出來，含有符合內容的工具呼叫也會展開。搜尋只涵蓋聊天介面已載入的任務：在[長對話](#長對話)中，搜尋列的 **+*n* earlier** 會載入較早的任務，一起納入搜尋。

<a id="送出任務"></a>

## 輸入框可立即交辦或把訊息排入佇列

<a id="輸入框"></a>

### 輸入框整合提示、附件與傳送控制

按 Enter 送出，Shift+Enter 換行。迴紋針按鈕可以附加檔案，每個最大 100 MB；貼上的圖片也會
成為附件（貼上的文字仍然是文字）。超過 10 MB 的圖片會以路徑交給 agent，不會當成圖片傳送。附件會顯示在輸入框中，圖片以縮圖呈現、點開後可以放大（已送出的訊息也是），
送出前也可以移除。

![附加了一張圖片的輸入框](screenshots/attachments.png)

agent 收到的是每個附件的路徑，PNG、JPEG、GIF 和 WebP 附件也會以圖片的形式收到。
上傳的檔案滿 7 天、對話也不再提到時，Tendyard 就會刪除。瀏覽器支援語音辨識時，
**More input options**（⋯）提供語音輸入：以瀏覽器的語言把你說的話聽寫進輸入框。

草稿和附件在重新載入頁面後仍會保留。沒有送達伺服器的訊息會留在聊天中並標示為未送出，
附有重試或捨棄的按鈕，重新載入後也一樣。

在 hub 開啟的聊天介面裡，輸入框的 **☆** 可以插入 hub 的[我的最愛](hub.zh-TW.md#我的最愛)，也就是你
保存在 hub 上的提示：訊息是空的就直接放進去，已有內容就接在後面成為獨立的一段。插入後不會送出，
按 Ctrl/⌘+Z 可以拿掉。同一個選單的 **Manage favorites…** 會在 hub 的設定裡開啟我的最愛。

![輸入框的 ☆ 我的最愛選單](screenshots/composer-favorites.png)

<a id="agent-工作中時"></a>

### Agent 工作時可接受排隊、引導或中斷訊息

![較長的回合中有兩個排隊中的任務，送出選單已開啟：Queue、Steer 和 Interrupt & send](screenshots/queue-steer.png)

agent 工作中時，訊息會排入伺服器的佇列，顯示在訊息欄下方，等回合結束後依序執行。
所有開啟的聊天畫面都會即時同步佇列。排隊中的任務可編輯、移動或移除。
↳ 按鈕可把排隊中的任務 steer 進目前的回合，送出選單則有三種模式：

- **Queue**（Enter）：等這個回合結束再送出。
- **Steer**（⌘/Ctrl+Enter）：加進 agent 正在進行的回合。
- **Interrupt & send**（⌘/Ctrl+Shift+Enter）：停止這個回合，然後送出。

送出按鈕旁的紅色按鈕和任務的 Stop 按鈕都會中斷回合。agent 在等待某個請求的回覆時，新的訊息會
排在該請求之後，標示 *held until you answer the agent*。

![較長的回合：一個任務排進佇列，另一個 steer 進回合，最後按下 Stop](screenshots/demo-queue.gif)

<a id="斜線指令"></a>

### 斜線指令可直接從輸入框控制工作階段

![輸入斜線後列出的斜線指令](screenshots/slash-commands.png)

輸入 `/` 可列出聊天介面處理的指令，按 Tab 補完建議。其他斜線指令會直接送給 agent，
包括 Claude Code 的 `/code-review`。

| 指令 | 作用 |
| --- | --- |
| `/model [model]` | 切換模型，或列出模型 |
| `/effort [effort]` | 變更推理強度 |
| `/mode [bypass\|auto\|ask\|plan]` | 變更權限模式 |
| `/plan` | 切換到 plan 模式 |
| `/compact` | 摘要對話以騰出 context（Claude Code 則由聊天介面送出 Claude Code 自己的 `/compact`） |
| `/clear` | 開始新的對話：在新的工作階段中重新啟動 agent |
| `/terminal` | 開啟 shell 終端機 |
| `/login` | 在 shell 終端機中執行 agent 的登入指令 |
| `/help` | 列出這些指令 |

`/terminal` 和 `/login` 只在 shell 終端機啟用時出現。

<a id="鍵盤快捷鍵"></a>

### 快捷鍵可傳送訊息與切換位置

![鍵盤快捷鍵](screenshots/keyboard-shortcuts.png)

按 ? 會顯示快捷鍵；工作階段詳細資訊的選單裡也有。

<a id="agent-設定"></a>

## 工作階段控制可調整 agent 的工作方式

輸入框的工具列可以在 agent 執行時變更設定（`PUT /settings`）。這些設定在整個
工作階段中都有效：重新啟動、重新登入之後，以及使用 `--state-db` 時 Tendyard 重新啟動之後，
Tendyard 都會再把它們套用到 agent。

![切換到 ask 模式和 Deep 模型（推理強度 max），接著查看 context](screenshots/demo-settings.gif)

<a id="權限模式"></a>

### 權限模式決定工具何時需要核准

![權限模式選單：Bypass、Auto、Ask 和 Plan](screenshots/permission-mode.png)

- **Bypass**（預設）：工具直接執行，不會詢問。
- **Auto**：由 agent 自己的審查決定什麼可以執行。
- **Ask**：需要核准的工具呼叫會先送到聊天介面，等你[核准](#核准)。
- **Plan**：agent 會先提出[計畫](#計畫)，然後才修改任何東西。

Pi 沒有權限模式，所以它的工具列沒有模式選單。

<a id="模型與推理強度"></a>

### 模型選單可選擇模型、推理強度與供應商

![模型選單，列出三個模型和所選模型的推理強度](screenshots/model-settings.png)

選單會列出 agent 的模型和說明，以及所選模型支援的推理強度。Codex 會在下一個回合才採用
新的模型或推理強度。

![Claude Code 的模型選單：先是它自己的模型，接著是來自 hub 的兩個供應商，各自標出名稱和主機](screenshots/model-providers.png)

Claude Code 和 Codex 的選單接著會列出每個[模型供應商](providers.zh-TW.md)的模型，放在
供應商的字母圖示、名稱和主機下；hub 保存的供應商會標上 **hub**。這些模型下方有一行說明，告訴你這個
agent 切換時會怎麼做。選供應商的模型，agent 就換到那個供應商；選回 agent 自己的模型就換回來。對話會
接續下去：Claude Code 從下一次 API 呼叫起換過去，換回來時則以同一個工作階段重新啟動；Codex 會重新啟動，
開一個新的 thread，把對話的訊息以文字帶過去。切換進行中，按鈕會顯示 **Switching to …**，完成後會跳出
提示，說明 agent 現在用的是哪個模型。回合進行中，不能做需要重新啟動 agent 的切換。用供應商時，按鈕上的
大腦圖示會換成雲朵，模型後面也會顯示供應商名稱。沒有列出任何模型的供應商不會出現在選單裡。
目前呼叫失敗的供應商（agent 最近一次呼叫它失敗，或過去一小時有一半失敗），名稱旁會有琥珀色的警告；
游標移上去可以看到失敗的次數和最後一次錯誤，以及發生時間。

![Claude Code 的模型選單最後是 Account 區塊：目前用 default，personal 尚未登入，work 受用量上限限制到重置時間，以及 Add account…](screenshots/account-menu.png)

Claude Code 和 Codex 的選單最後會有 **Account** 區段。有一個以上的[帳號](agents.zh-TW.md#帳號)
時，依名稱列出每個帳號和它登入的是誰；和另一個帳號是同一個登入、因此共用用量限制的，標示 **Same login as**，
沒有憑證的帳號下方標示 **Not signed in**，受用量限制的帳號下方標示
**Limited until** 和時間。選擇一個帳號會在那個帳號、同一個工作階段上重新啟動 agent；之後按鈕會
在模型後面顯示帳號，`default` 除外。

**Add account…** 在只有 `default` 時也會出現，不用開 shell 就能建立帳號。對話框會說明帳號是
什麼：有自己的登入，工作階段紀錄、歷史和設定則共用。不必取名：選單會用登入的電子郵件地址稱呼這個帳號。
**Add and sign in** 會在新帳號上重新啟動 agent，等待登入：登入卡片的 **Run in terminal** 會把這個帳號的登入指令（帶著它的
`CLAUDE_CONFIG_DIR` 或 `CODEX_HOME`）輸入到聊天介面的終端機。請在無痕視窗開啟登入連結，因為
瀏覽器會沿用已登入的使用者。登入的使用者和另一個帳號相同時，卡片會說明並請你重新登入，agent 不會在重複的
帳號上啟動。回合進行中時，對話框只建立帳號；等回合結束後再從 Account 區段選擇它。agent 等待登入時，選單仍保有 Account 區段：選擇另一個帳號
（包括 `default`）就能不登入繼續；agent 在那個帳號上執行後，登入卡片就會消失。

<a id="context-與用量限制"></a>

### 用量指示顯示 context 與帳號可用容量

![context 彈出視窗：context window 中的 token 數，以及 5 小時與每週的用量限制](screenshots/context-usage.png)

圓環顯示 context window 用了多少。點開後會列出上一個回合後 context 中的 token 數，以及
帳號的用量限制、各用了多少和何時重置：Claude Code 的 5 小時與每週限制、Codex 的用量週期，或
Antigravity CLI 各模型群組的 5 小時與每週限制。
context 滿了時，agent 會自動壓縮；`/compact` 則會立刻壓縮。

![輸入框上方的提醒：prompt cache 已過期，下一則訊息會重新讀取 120k token，旁邊是 Compact](screenshots/cold-cache.png)

使用訂閱帳號時，Claude Code 會把對話保留在模型供應商的 prompt cache 裡，最後一次使用
後保留一小時；使用 API key 時則是五分鐘。快取過期後，下一則訊息會讓模型重新讀取整個 context，
以全額計價，也會算進用量限制。agent 閒置、快取已過期且 context 至少有 50k token 時，輸入框
上方會出現提醒和 **Compact** 按鈕。關掉後，要等之後某個回合的快取也過期，才會再出現。

<a id="達到用量限制"></a>

### 限制卡片可繼續工作或讓佇列往下處理

![因 5 小時限制而停下、標示為 Limit reached 的任務：卡片顯示重置時間，以及 Continue at reset、Continue now 和 Send queued tasks，佇列中有一個被暫停的任務](screenshots/limit-card.png)

帳號達到用量限制時，agent 會停下目前的回合，輸入框上方的卡片會說明限制何時重置。排隊
中的任務會等到那時，並標示 *held until the usage limit resets*，而不是一個接一個失敗。
**Continue at reset** 會在重置一分鐘後送出一則請 agent 繼續任務的訊息，**Continue now** 則
立刻送出，**Send queued tasks** 會讓佇列馬上放行。你自己送的任務會直接送出。重置之前，agent
和有請求時一樣需要你：標頭、分頁標題和分頁圖示都會顯示，開啟通知的背景分頁也會跳出通知。

有另一個已登入、未受限的[帳號](agents.zh-TW.md#帳號)時，Tendyard
會改把 agent 換到那個帳號，在那裡繼續這個回合；一則警告會說明由哪個帳號接手。

<a id="api-請求失敗"></a>

### 重試卡片可立即重試或取消等待

![API 的 gateway 回 502 而失敗的任務：卡片倒數到 15 次重試中的第一次，附 Retry now 和 Cancel，佇列中有一個被暫停的任務](screenshots/retry-card.png)

回合因可能自行恢復的 API 錯誤失敗時（例如 gateway 回 502，或 API 過載），Tendyard 會自己再試
（見[暫時性的 API 錯誤](agents.zh-TW.md#暫時性的-api-錯誤)）。輸入框上方的卡片會說明 API 回了
什麼，附上 agent 的訊息，並倒數到下一次重試：*Retrying in 0:28 (1 of 15)*。排隊中的任務會等著，
標示 *held until the failed task is tried again*。**Retry now** 立刻再試，**Cancel** 放棄這個任務、
讓佇列放行。你自己送的任務會直接送出。這段期間 agent 算是工作中，狀態列會顯示它在等著再試失敗的
任務。失敗的那個任務本身顯示 Failed；重試是下一個任務。

<a id="請求與決策卡片"></a>

## 決策卡片收集 agent 等待的回覆

agent 需要你回應時，會在輸入框上方顯示卡片並等待。卡片上方的狀態列（手機上改由卡片自己說明）、
標頭和分頁標題會顯示「Needs you」，任務會顯示「Waiting for you」，工具呼叫列則標示 agent 在等
什麼。數字鍵可以選擇選項。每個請求只能回覆一次，任何開著的聊天畫面都能回覆；
已經無法回覆的請求會註明這一點。

<a id="核准"></a>

### 核准卡片可允許或拒絕工具請求

![指令的核准卡片：Allow、Always allow Bash in this session，以及可附註的 Deny](screenshots/native-approval.png)

選擇 **Always allow** 後，還要按 **Confirm permission** 才會授權。按 Cancel 可取消並回到選項。

需要你核准的指令或檔案變更（在 ask 模式下，或 agent 自己的政策要求詢問時）會顯示
將要執行什麼，以及原因。**Allow** 只執行這一次，**Always allow** 在這個工作階段剩下的時間裡
都允許這個工具，**Deny** 則拒絕；可選的附註會告訴 agent 改做什麼。

![核准指令：卡片出現，按下 Allow，回合繼續進行](screenshots/demo-approval.gif)

<a id="提問"></a>

### 問題卡片收集答案後一起送出

![提問卡片停在三個步驟中的第一步：Package manager、Checks 和 Notes](screenshots/native-question.png)

agent 的提問一次一個步驟：單選、複選或自由輸入文字。**Next** 會前往下一個步驟，
最後一個步驟會一起送出所有答案。祕密答案在輸入時會遮住，並以 `[redacted]` 保存。

![回答三個問題：選一個選項、勾選兩個檢查項目，再寫一則備註](screenshots/demo-question.gif)

<a id="計畫"></a>

### 計畫卡片可核准計畫或附上意見退回

![計畫卡片，包含以 Markdown 顯示的計畫、Approve the plan、Keep planning 和回饋欄](screenshots/native-plan.png)

計畫以 Markdown 顯示。你可以核准，或繼續規劃並告訴 agent 要改什麼。Claude Code
和 Codex 還會讓你選擇 agent 接下來如何實作計畫：Claude Code 可以略過權限、自動接受編輯，或由你
核准編輯；Codex 則是 bypass、auto review 或 ask 模式。

<a id="登入"></a>

### 登入卡片顯示登入所需的指令與主機

![登入卡片：要執行的指令、執行它的主機與使用者、Run in terminal 和 Check again](screenshots/login-card.png)

agent 尚未登入，或在工作階段中登入失效時，登入卡片會列出要執行的指令（`claude auth login`、
`codex login --device-auth`、Pi 的 `/login` 或 `agy acp --login`），以及要在哪台主機上、以哪個使用者執行。
Codex 以裝置代碼登入：在任何裝置上開啟 Codex 印出的連結，再輸入一次性代碼，所以執行 Tendyard
的地方不需要瀏覽器。
**Run in terminal** 會在 [shell 終端機](#shell-終端機)中執行它；**Check again** 會立刻檢查。
Tendyard 也會每 5 秒重試一次，期間的訊息會在佇列中等待，標示 *held until the agent is logged in*。（截圖以 `dev-machine` 和 `dev`
代替真實的主機和使用者。）

<a id="檔案"></a>

## 檔案檢視器整合原始內容、預覽與差異

聊天裡的檔名會開啟檢視器，顯示 agent 正在處理的檔案：工具呼叫列上的檔名、agent 回覆中
inline code 裡的路徑（`lib/foo.go:12` 會開在第 12 行）、指向路徑的 Markdown 連結（`[表格](/home/me/notes.csv)`，
也可以加 `#L12`）或 Antigravity CLI 慣用的 `file://` 網址（`[login.png](file:///home/me/app/login.png)`），
以及 Explorer 的 Files 和 Changes 分頁。只能
開啟 agent 工作目錄裡的檔案，以及主機暫存目錄（`/tmp`、`$TMPDIR`）裡以絕對路徑指定的檔案；agent
常把 PR 說明這類暫存檔寫在那裡。檢視器的標頭可以重新載入檔案；在手機上，檢視器會占滿整個螢幕。

![檢視器開啟 my-app/docs/notes.md，並註明 docs/notes.md 不在工作目錄裡，這是找到的對應檔案](screenshots/file-find.png)

從 home 目錄啟動的 agent 可能用下層 repo 的相對路徑提到檔案，也可能寫錯大小寫。
路徑無法在工作目錄中解析時，檢視器會往下搜尋（`GET /files/find`），略過隱藏目錄、相依套件和 Go 的
module cache（除非路徑本身就在裡面），走過 50,000 筆或滿 2 秒就停止。一個符合結果會直接開啟，並註明原路徑；
多個結果則列出供選擇。

![開啟 index.html 和它的預覽，接著查看 README.md 的 diff](screenshots/demo-files.gif)

檢視器一次只顯示一個檔案。從聊天或 Markdown 預覽裡的連結開啟另一個檔案時，會直接換成新的；
再開一次同一個檔案，則會重新讀取。

<a id="檔案內容"></a>

### 原始內容檢視會顯示檔案與行號

![檔案檢視器開啟 index.html，顯示行號與語法高亮](screenshots/file-viewer.png)

**File** 以行號和語法高亮顯示檔案，最多 1 MiB（`GET /files/content`）。
點行號可以在那一行寫[筆記](#變更筆記)。**Copy** 會複製整個檔案的文字，不含行號；在預覽中按下，複製的是
檔案的原始內容。

<a id="預覽"></a>

### 預覽會呈現支援的文件與圖片

HTML、Markdown、Mermaid（`.mmd`、`.mermaid`）、SVG 和 PDF 檔案有 **Preview** 分頁，圖片檔
則直接顯示圖片。

<a id="image-zoom"></a>

圖片不論在這裡或從對話開啟，一開始都會縮放到視窗大小，並且可以放大：用下方的 **+**、**−**（或鍵盤上的同名按鍵）、
按兩下或點兩下、在手機或觸控板上用兩指縮放，或按住 Ctrl/⌘ 轉滾輪。放大後拖曳就能移動。**Fit to window**（或 `0`）
會回到原本的大小。最大可以放大到圖片尺寸的 400%。

![index.html 的預覽：套用樣式表並顯示 logo 的頁面](screenshots/file-preview.png)

呈現 HTML 頁面時，頁面以相對路徑引用的樣式表、腳本、圖片、字型和影音都會內嵌進去（`GET /files/preview`；每個檔案
最多 4 MiB，合計 16 MiB；沒有內嵌的項目會列在提示中）。頁面在有 sandbox、沒有自己 origin
的 frame 中執行：腳本可以執行，但無法存取聊天介面、其登入狀態或 API，儲存空間和
cookie 也只在預覽開著的期間保留。頁面的 Content-Security-Policy 允許載入它引用的資源（也可以來自
其他主機），但不能 fetch、開啟 socket 或送出表單；它從其他主機載入的圖片或腳本，仍會把一個網址送到
那台主機。會 import 其他檔案的腳本模組也不會載入。

![Markdown 檔案的預覽，包含標題、圖片、清單、表格和程式碼](screenshots/file-markdown.png)

Markdown 檔案會直接開在預覽。相對路徑的圖片會從工作目錄載入，相對連結會在檢視器中
開啟該檔案（`#L12` 會開在那一行）。PNG、JPEG、GIF、WebP、BMP、ICO 和 SVG 檔案會以圖片顯示（`GET /files/image`）。

![docs/flow.mmd 的預覽：圖表符合檔案檢視器大小](screenshots/file-mermaid.png)

Mermaid 檔案也會先開在預覽，畫出符合檢視器大小的圖表；行內程式碼寫出這類檔名（`flow.mmd`）時
也能點開。

![docs/release-1.1.0.pdf 的預覽：以 120% 畫出第一頁，並顯示頁數和縮放按鈕](screenshots/file-pdf.png)

PDF 會開在預覽，以 pdf.js 依檢視器寬度畫出各頁（`GET /files/pdf`，最多 50 MiB）。工具列顯示目前
看到的頁碼與總頁數，可以放大、縮小或回到符合寬度。頁面捲到附近才會繪製，文字可以選取與複製。
pdf.js 只在第一次開啟 PDF 時載入。有密碼保護的 PDF 不會顯示。

<a id="差異"></a>

### 差異檢視會顯示修改及前後內容

![Diff 分頁：README.md 尚未 commit 的變更](screenshots/file-diff.png)

**Diff** 顯示工具呼叫造成的變更（**This change**），以及檔案相對於 `HEAD` 尚未 commit 的
變更（**Uncommitted changes**），最多 1 MiB（`GET /files/diff`）。diff 只讀取 git 儲存庫：不會執行儲存庫或使用者設定的
diff driver、textconv 或 fsmonitor。

在尚未 commit 的變更中，檔案目前內容的行（新增與未變更的行）會顯示行號，點一下就能在那一行寫
[筆記](#變更筆記)。

<a id="變更筆記"></a>

### 變更筆記會合成一則訊息傳給 agent

在 Diff 或 File 分頁點行號，就能在那一行寫筆記。按住 Shift 再點另一個行號，或在行號上拖曳，可以
涵蓋多行；在觸控螢幕上，筆記還沒寫字時點最後一行的行號即可。用鍵盤時，Tab 會移到行號，方向鍵在
行號間移動，Enter 開始寫筆記，Shift+Enter 延伸範圍。⌘/Ctrl+Enter 儲存筆記，Escape 取消。

![README.md 變更上的筆記：第 3 行已存一則，第 20-22 行正在寫一則，旁邊是筆記面板](screenshots/file-notes.png)

檢視器標頭的筆記按鈕會顯示筆記數量，並開啟筆記面板；面板列出所有筆記，目前檔案的排在前面。
可以在面板中為整個檔案寫筆記、編輯或刪除筆記，並傳送這個檔案的筆記或全部筆記。有筆記等著傳送時，
輸入框上方會有一張卡片顯示數量，附 **Review** 和 **Send notes**。

![輸入框上方的卡片：2 則變更筆記尚未送出，附 Review 與 Send notes](screenshots/notes-dock.png)

傳送時會合成一則訊息，agent 忙碌時會像一般訊息一樣排入佇列；傳出的筆記隨即刪除。每則筆記都寫出
檔案、行號（或 `Scope: whole file`）和第一行的內容，行號移動後 agent 仍找得到位置：

```text
Notes on the changes:

File: lib/foo.go
Lines: 12-18
Excerpt: func parse(input string) (Config, error) {
Note: rename this and add a test
```

筆記依伺服器保存在瀏覽器中，重新載入也會保留，直到傳送出去或對話清除（epoch 改變）為止。

<a id="工作階段瀏覽器"></a>

## Explorer 集中提供工作階段紀錄、檔案與整合設定

Explorer（⌘K / Ctrl+K，或資料夾按鈕）有六個分頁。Index、Files 和 Links 清單有篩選框。

### Index 分頁

![Explorer 的 Index 分頁列出兩個任務，都標示為 Done](screenshots/explorer-index.png)

工作階段中的任務，最新的在最上面，各自顯示狀態；點一下就會跳到該任務。

### Files 與 Links 分頁

![Explorer 的 Links 分頁，顯示一個連結和它出自的任務](screenshots/explorer-links.png)

**Files** 列出工作階段中提到的絕對檔案路徑，可以在檔案檢視器中開啟。
**Links** 列出網頁連結，每個都附上它出自的任務，終端機折到下一行的連結也包括在內。

### Changes 分頁

![Explorer 的 Changes 分頁：兩個未暫存的檔案，以及擬好的 commit 訊息，附 Copy 和 Ask the agent to commit with it](screenshots/explorer-changes.png)

agent 所在 git 儲存庫中尚未 commit 的變更，分成 conflicted、staged、unstaged 和 untracked
四組，並顯示目前分支，以及它比基準分支多幾個 commit（`origin/HEAD`，沒有的話依序找
`origin/main`、`origin/master`、`main`、`master`）。點檔案會在檔案檢視器開啟它的 diff。
**Refresh** 重新讀取變更。

agent 是 Claude Code 或 Codex 時，**Draft commit message** 和 **Draft PR description** 會在對話之外，
以 headless 方式對這些變更執行一次 agent 的 CLI（Sonnet 上的 `claude -p`，或 `codex exec`）：
工作階段看不到這次執行，也不會存進去。擬稿要幾秒到一分鐘。commit 訊息涵蓋所有尚未 commit 的
變更；勾選 **Commit message for the staged changes only** 時只涵蓋已暫存的變更（有暫存內容時
預設勾選）。PR 說明涵蓋分支離開基準分支以來的變更，包括還沒 commit 的部分；儲存庫有 pull request
範本時，會保留範本的標題。修改草稿後，可以 **Copy**，或按 **Ask the agent to commit with it**
（PR 是 **Ask the agent to open the PR with it**），把內容當成一般訊息送給 agent。Tendyard 本身
不會 commit 或 push。

擬稿用的是 CLI 自己的登入，不是對話切換過去的模型供應商；CLI 沒登入時，分頁會顯示它的錯誤。
Pi 和 Antigravity CLI 沒有擬稿按鈕。headless 執行能做什麼，見
[安全性](security.zh-TW.md#擬稿會執行-agent-的-cli)。

### Session 分頁

![Explorer 的 Session 分頁：今天、7 天、30 天和全部的花費，以及這個目錄中 Claude Code 的工作階段，各有 Open 和 Start a copy，其中一個要求再點一次](screenshots/explorer-sessions.png)

此分頁從 Claude Code、Codex 和 Pi 的紀錄列出工作目錄中的工作階段，包含名稱、第一則
訊息、訊息數、最後變動時間和花費。上方卡片加總工作階段及 subagent 今天、最近 7 天和 30 天
（含今天，依你的時區），以及全部期間的花費。金額以牌價計算，為 API 等價金額；滑鼠移上去可看 token。
agent 用過自己以外的[模型供應商](providers.zh-TW.md)之後，卡片會以 **By provider** 列出
這些工作階段在每個供應商花了多少：agent 自己的寫成 **Own provider**，其他的以名稱表示（沒有名稱、
或伺服器已經沒有這個供應商時，以 ID 表示），各有呼叫數、token 和金額。gateway 的模型常常沒有已知價格
（可以用[價格](providers.zh-TW.md#價格)補上）：呼叫全都沒有價格的供應商會寫 **no price**，而不是
`$0.00`；只有部分呼叫有價格的，金額後面會加上 `+`。滑鼠移到某一列可看各類 token。

**Open** 會在該工作階段重新啟動 agent 並顯示對話；**Start a copy** 會以新 id 開啟
副本，保留原工作階段。兩者都會取代目前的對話與佇列，並要求再點一次確認。

![Explorer 的 Session 分頁要求再點一次才會重新啟動 agent](screenshots/explorer-session.png)

這個分頁會寫出 agent 和它 CLI 的版本（`Claude Code 2.1.302`）。Tendyard 直接啟動 Claude Code、
Codex、Pi 和 Antigravity CLI 的 CLI 時，可以更新它們。這時 **Update** 加上 agent 名稱的按鈕
（**Update Claude Code**）會安裝最新的發行版，等 agent 閒置（手上的任務做完，也沒有東西在等回覆）後，在同一個工作階段重新啟動到新版。**Update now** 不等，
會直接中斷任務。分頁會顯示進度（更新中、等任務結束、重新啟動中、已更新或已是最新版），等待期間
可以按 **Cancel the update** 取消（已安裝的新版會留著，agent 下次啟動時就會用它），失敗時會附上
安裝程式的錯誤。伺服器必須允許用戶端更新（`--allow-update`，也就是讓 hub 更新 Tendyard 的同一個
設定），否則分頁會說明。

![Session 分頁版本下方的提示：Claude Code 送出 2 項這個 Tendyard 看不懂的內容，展開後列出各個鍵](screenshots/session-drift.png)

agent 的 CLI 送出這個 Tendyard 看不懂的內容，或工作階段紀錄檔中有這類內容時
（[協定漂移](agents.zh-TW.md#協定漂移)），版本下方會依 CLI 版本各顯示一行低調的提示
（**Claude Code 2.1.346 sent 2 things this Tendyard doesn't understand**）。展開後會列出各個 key、
它的類型和出現次數。分頁顯示時會讀取一次，之後每分鐘再讀一次。

**Restart agent** 會停止 agent、清除對話，並在新的工作階段中重新啟動；需要再點一次。
agent 一再結束、Tendyard 已放棄重新啟動時，也用這個按鈕重新啟動。Tendyard 能更新 CLI 的 agent
會先更新到最新的發行版。

**Download conversation JSONL** 會儲存這個工作階段的每則訊息、工具呼叫和結果，每行一個事件，
後面接著 agent 執行過的 subagent 事件；工作階段詳細資訊的選單裡也有。檔案由伺服器串流回傳，
也包含聊天介面可能還沒載入的較早任務。

### Webhook 分頁

![Explorer 的 Webhook 分頁：接收端網址、事件群組、簽章 secret、instance ID、心跳和公開網址](screenshots/explorer-webhook.png)

即使 Tendyard 啟動時沒有設定 webhook，也能在這裡設定接收端網址、簽章 secret、instance ID、
公開網址和心跳間隔。事件群組包括 **Tasks**、**Needs you**（核准、提問、計畫、
登入與用量限制）、**Heartbeats**、**Run status**、**Agent errors**、**Messages** 和
**Tool calls**。secret 可替換或移除，但無法讀回。**Delivery and payload** 提供逾時、嘗試次數與範本。

**Save** 立即套用設定，維持到 Tendyard 重新啟動；使用 `--state-db` 時也會跨重新啟動保留，
除非新的 webhook 參數覆蓋設定。**Send test event** 向已儲存的網址送出 `webhook.test` 並顯示回應；
**Turn off** 清除網址。透過 `--webhook-events` 單獨選取的事件，例如 `task.completed`，即使未涵蓋
整個群組，也會列出並保留。事件與格式見 [Webhook](api.zh-TW.md#webhook)。

webhook 送往 hub 時，實例也會每 5 分鐘把聊天頁的[使用情形](hub.zh-TW.md#使用情形)送給它：
依日期、裝置和框架計數用過的功能和顯示過的錯誤，絕不含文字。沒有 hub 時，聊天頁什麼都不記錄。

<a id="lineage"></a>

## Lineage 顯示各 subagent 做了什麼

![Lineage 面板顯示一個 subagent：Claude Code 交給它的任務、它讀的檔案、跑的指令和它的回答](screenshots/lineage.png)

Claude Code 或 Codex 把工作交給 subagent 時，標頭上會出現一個按鈕，顯示 subagent
的數量和還在執行的數量。點下去會打開 Lineage 面板，列出每個 subagent 的任務、類型、狀態和
執行時間。選一個就能看到它做了什麼，呈現方式和對話紀錄裡的任務一樣：思考內容、工具呼叫和
回答，執行中會持續更新。啟動 subagent 的 Agent（或 spawn_agent）工具呼叫上的 **Steps**
按鈕可以直接打開它。這些步驟來自 subagent 自己的紀錄（Claude Code 的放在工作階段的紀錄旁），所以從 Session 分頁
開啟的工作階段也能看到它的 subagent；工作階段副本則不帶原本的 subagent。`GET /subagents`
列出 subagent，`GET /subagents/{id}` 回傳單一 subagent 的任務和訊息。

Claude Code subagent 的狀態取自 Agent 工具呼叫。Codex 的 spawn 呼叫會在 subagent 完成前
回傳，所以 Tendyard 改從 subagent 的紀錄讀取狀態。Codex 會加密交給 subagent 的任務，面板因此
以任務名稱和暱稱標示。

<a id="shell-終端機"></a>

## 終端機在 agent 目錄中執行 shell 指令

![shell 終端機：在 agent 工作目錄中執行的 git status 和 git log，以及按鍵列](screenshots/terminal.png)

終端機按鈕（或 `/terminal`）會在 agent 的工作目錄中開啟一個 shell，方便登入和執行
簡單的指令。它是真正的終端機，大小會配合視窗。所有開啟終端機的人共用同一個 shell，沒有人在看時
也會繼續執行。按鍵列可以送出手機鍵盤沒有的按鍵：方向鍵、Enter、Esc、Tab、Shift+Tab、
Ctrl+C，shell 的 Ctrl+R、Ctrl+A、Ctrl+E、Ctrl+U 和 Ctrl+W，Home、End、Page up 和 Page down、
/ - | ~、Alt+↑ 和 Ctrl+L。
按鍵列的 **Ctrl** 和 **Alt** 按鈕會按住修飾鍵，套用到你輸入的下一個按鍵，任何其他組合鍵都能這樣
輸入。Ctrl+D 和 Ctrl+Z 會要求你再按一次。

**Paste**（手機上是剪貼簿圖示）會把剪貼簿貼進終端機，就像桌機上的 Ctrl+V 或 Cmd+V：要求
bracketed paste 的程式會把文字當成一次貼上，所以要等你按 Enter，shell 才會執行。手機長按出現的
「貼上」很少能貼進終端機，所以才有這個按鍵。讀取剪貼簿需要安全的頁面（https 或 localhost），在
hub 開啟的聊天裡還需要 iframe 的權限，hub 會給。瀏覽器讀不到剪貼簿時（例如在區域網路用一般 http
開啟 hub 或聊天），或拒絕讀取時，Paste 會開啟一個欄位，讓你用系統本身的「貼上」貼進去，並顯示
行數和字元數。**Send** 把文字貼進終端機，**Send and press Enter** 貼上後也會執行；有好幾行時，
每一行都可能當成指令執行。

終端機裡的網頁連結點一下就會開啟，折成多行的連結也一樣；指令最後印出的連結（例如登入連結）會
縮短後顯示在終端機上方，點一下就能開啟或複製。以 `--terminal=false` 啟動 Tendyard 可以關閉
終端機。

終端機透過一條 WebSocket 和伺服器溝通，每個按鍵只是一來一回的訊息，不必各發一個請求。在每個請求都要
檢查的 proxy 後面（例如 Coder 的 workspace app），打字因此不會卡頓。WebSocket 開不起來時（proxy 不轉送
WebSocket），終端機會改用事件串流，每個按鍵發一個請求，直到關閉這個頁面。

![終端機：git status、顯示在終端機上方的連結，以及按住 Ctrl 清除畫面](screenshots/demo-terminal.gif)

<a id="工作階段詳細資訊與提醒"></a>

## 工作階段詳細資訊識別 agent 並設定提醒

![工作階段詳細資訊選單：狀態、agent、工作階段、附複製按鈕的工作階段 ID、版本、活動、佇列和 token](screenshots/session-details.png)

點選標頭中的狀態會開啟工作階段詳細資訊：狀態、agent、工作階段名稱、agent 的工作階段
ID（前幾個字元，附複製按鈕）、Tendyard 版本、agent 正在做什麼、佇列，以及輸入和輸出的 token
數。選單可以把對話下載成 JSONL（和 Explorer 的 Session 分頁一樣）、開啟瀏覽器通知和提示音、
顯示鍵盤快捷鍵，以及說明如何把這個實例加入 [hub](hub.zh-TW.md)。（context 用了多少和用量限制
在輸入框的工具列上，見[用量指示](#context-與用量限制)。）

分頁在背景時，圖示會以圓點顯示狀態：琥珀色表示 agent 需要你回應，藍色表示工作中，綠色表示
任務完成。開啟通知時，瀏覽器也會顯示「*agent 名稱* needs you」或「*agent 名稱* finished」（只限 https
頁面）。開啟提示音（**Play a sound**）時，你沒在看這個頁面就會發出提示音：agent 需要你時是上升的兩個音，
完成時是下降的兩個音；純 http 也能用。hub 的鈴鐺也有這兩個選項，還能在頁面關著時[推播](hub.zh-TW.md#推播)到手機。在 hub 開啟的聊天介面裡，agent 需要你時由 hub 發出提示音，聊天介面只在
完成時發出。

**Add to a Tendyard hub…** 列出可以直接複製的步驟：啟動 hub、讓這台主機加入、打開 hub。輸入
hub 的位址後，指令會自動帶入。這個實例已經回報給某個 hub 時，會顯示是哪一個。

![把這個實例加入 hub：hub 的位址和可以複製的指令](screenshots/join-hub.png)

任務在聊天介面顯示時結束，或任務結束後介面再次顯示時，聊天介面會告訴伺服器你已經看過
（`POST /tasks/seen`），所以監看多個實例的儀表板、`agentapi list` 和其他分頁都不會再把這個
任務顯示為未讀（見[監看多個實例](api.zh-TW.md#監看多個實例)）。

agent 的警告和錯誤（失敗的回合、它忽略的設定）會以角落的通知顯示，直到你關掉為止。雖然伺服器
每次連線都會重送最近的通知，關掉的通知在重新載入後也不會再出現；agent 每次啟動都會重複的警告，
每個頁面只顯示一次。同時有兩則以上時，下方的 **Clear all** 可以一次全部關掉，效果和逐一關掉相同。

<a id="手機"></a>

## 手機版把對話與決策控制留在可操作範圍

![手機上的聊天介面](screenshots/chat-mobile.png)

在手機上，對話紀錄會占滿整個寬度，思考內容收合在任務中。輸入框只占一行：訊息欄、`⋯`（附件、
語音輸入和 agent 的設定）和送出，agent 工作時再加上停止，hub 開啟的聊天介面還有 ☆；訊息換行時才會變高。agent 的模式、
模型、推理強度和用量平常不顯示，從 `⋯` 打開、用 `/model` 這類指令開啟它們的選單，或用量接近
上限時，才會出現在第二行。有卡片在等你回覆時，只由卡片說明（上方的狀態列只留給螢幕閱讀器），選項也不標數字鍵。請求卡片
最多占螢幕的 60%，截成兩行的標題可以展開看完整內容。檔案檢視器會占滿整個螢幕，終端機
則有按鍵列。鍵盤打開時，頁面會停在鍵盤上方，輸入框和按鍵列都不會被擋住。

![手機上的提問卡片](screenshots/mobile-question.png)

![手機上的終端機：鍵盤按鈕、一個指令，以及按鍵列上的按鍵](screenshots/demo-phone.gif)

<a id="hub"></a>

## hub 在同一個聊天介面開啟各主機的 agent

![手機上的 hub](screenshots/hub-phone.png)

[hub](api.zh-TW.md#執行-hub)（`agentapi hub serve`）會替所監看的每個實例提供這個聊天
介面。清單把釘選的主機排在最上方，其他的則依群組把需要你處理的排前面，也可以改成最近變動的
排前面。打開 By machine，兩種排序都會把同一台主機的 agent 收進一張卡片，每個 agent 一個分頁。
每種狀態都有自己的小生物，並寫出每個 agent 在等什麼（核准的指令、提問）或在做什麼。可以用搜尋和標籤
（狀態、agent）篩選。[收件匣](hub.zh-TW.md#收件匣)列出需要你處理和你上次查看後完成的事，[Usage](hub.zh-TW.md#用量頁) 則加總最近
24 小時和 7 天的花費、token 和工作時間，也分群組和主機列出，以及花在各模型供應商的部分。點選一個 agent，就會在清單旁（手機上則取代清單，並有返回
按鈕）以這個聊天介面開啟它，上方只有一列：hub 的列，聊天介面自己的按鈕也放在裡面；同一台主機上還有其他 agent 時，每個都有一個
按鈕，點了就在原處開啟。
透過 hub 開啟時，hub 會替你送出實例的 token。

齒輪按鈕會開啟 hub 的設定，在那裡管理常用提示（用[輸入框](#輸入框)的 ☆ 插入）和[模型選單](#模型與推理強度)
提供的模型供應商。
`+` 可以用網址和 token 加入實例。每一列的 `⋯` 選單可以把它的主機釘選在最上方、把實例放進自己建立的群組（清單
會為每個群組加上可收合的標題）、把它正在等的事靜音到改變為止，或移除已停止、連不到的實例。各列和
群組標題會顯示 agent 最近 24 小時的花費（滑鼠移上去可看 7 天），各列也顯示 agent 工作了多久。
滑鼠移到一列上會顯示它的 Tendyard 版本；比 hub 舊的則一直顯示並標出來，Usage 也有一張卡片依版本統計。架設方式、群組和每種狀態的細節見[hub 指南](hub.zh-TW.md)。

<a id="連線與快取"></a>

## 串流重新連線時，快取可先還原對話紀錄

聊天介面追蹤伺服器的事件，並從上次的位置接續，所以重新連線只取得變更的部分。結束的串流會立刻
重新開啟，不顯示提示。失敗的串流（包括 Tendyard 前面的 proxy 回的錯誤頁）會在 1 秒後重試，之後
間隔逐次拉長，最多 30 秒；一列提示會說明何時重試，並附上 **Reconnect now**。伺服器每 15 秒送一次
心跳，串流 45 秒沒有動靜就視為斷線，即使分頁在前景也一樣（例如手機切換了網路）。恢復連網或回到
分頁時會立刻重新連線。網頁標題和標頭會顯示目前的任務、agent 狀態和連線狀態。重新開啟時，介面先顯示 IndexedDB 快取的
對話紀錄（和連線時一樣是最近 20 個任務；更早的任務在往上捲動時重新載入），再向伺服器取得變更。終端機（包括它的 WebSocket）也以同樣的方式重新連線；和聊天介面一樣，終端機的登入失效時
也會再次要求 token。

沒人在看的聊天介面會放掉它的連線。分頁移到背景 30 秒後，或被
[hub](hub.zh-TW.md#透過-hub-的聊天代理開啟實例) 收到其他 agent 後面 3 秒後，它會關閉事件串流和終端機的連線，
並停止定期讀取花費等資料；很快切走又切回來則不受影響。再次顯示時會立刻重新連線、不顯示提示，
並和每次重新連線一樣，只取得這段期間變更的部分。上面提到的通知和提示音照常運作：在 hub 裡，hub 自己的串流會告訴
它顯示的聊天介面 agent 在做什麼，所以一秒就結束的任務也會提醒；單獨開啟、分頁在背景的聊天介面則每 15 秒讀一次
agent 的狀態（分頁圖示和標題也靠它），並計算 agent 的回合數，所以在兩次讀取之間開始又結束的任務仍會提醒一次
（另一個任務還在執行時，兩次讀取之間結束的任務會等那個任務結束時一起提醒）。
