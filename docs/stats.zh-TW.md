# 組織的使用統計

[English](stats.md) | 繁體中文

Tendyard 是個人工具，每個人執行自己的 hub。組織想了解大家怎麼使用 Tendyard 時，執行一個收集服務
`agentapi stats serve`，再給每個人一個連結。對方把連結貼到自己的 hub，先看到會回報什麼，再決定是否開啟。
開啟後，他的 hub 每天回報一次數字。

![收集服務 30 天的頁面：活躍人數、花費、任務、agent 工作時數、每天的花費，以及依使用人數排列的功能](screenshots/stats.png)

收集服務連不到任何人的 hub：它不知道 hub 的位址，它的 token 也打不開 hub。

<a id="執行收集服務"></a>

## 執行收集服務

在每個 hub 都連得到的主機上：

```bash
export AGENTAPI_STATS_TOKEN="$(openssl rand -hex 32)"
agentapi stats serve --organization "Acme"
```

開啟 `http://<主機>:3291/`，用 token 登入。登入有效 30 天。

除非 hub 是透過 VPN 連線，否則請放在 HTTPS 後面（反向代理要設定 `X-Forwarded-Proto: https`）。用一般 HTTP 時，
路上的其他人讀得到這些數字和個人的金鑰，hub 在開始回報前也會提醒。hub 過不了登入頁，例如 Coder workspace app 或 SSO
代理的登入頁：至少要讓 `/api/report` 不需要登入。

| 旗標 | 預設 | |
| --- | --- | --- |
| `--organization` | `AGENTAPI_STATS_ORGANIZATION` | 組織名稱，大家開啟回報前會看到。必填 |
| `--token` | `AGENTAPI_STATS_TOKEN` | 瀏覽器登入用，登入後可以看數字、管理人員。必填 |
| `--port`、`--bind` | `3291`、所有介面 | 監聽的位置 |
| `--database` | `~/.agentapi/stats/stats.db` | SQLite 資料庫。備份前先停掉收集服務 |
| `--keep-days` | `400` | 數字保留幾天，至少 90 |
| `--allowed-hosts` | 任何名稱 | 除了 IP 位址和 localhost，瀏覽器可以用哪些名稱開啟 |
| `--log-level` | `AGENTAPI_STATS_LOG_LEVEL`，否則 `info` | 記錄的最低層級 |

<a id="加入人員"></a>

## 加入人員

1. 先告訴大家：收集什麼（見[下方清單](#hub-回報的內容)）、誰看得到、用來做什麼。
2. 在 **People** 輸入名字，按 **Add**。連結只顯示一次，只交給本人。收集服務只保存其中金鑰的雜湊。
3. 對方把連結貼到自己的 hub（見[開啟回報](#開啟回報)）。在那之前，名字旁會顯示 **not reporting**。

展開一個人的那一列，可以按 **New link**（之前的連結失效，數字保留）、**Rename**，或 **Remove…**，後者會清除他回報過的
所有數字。

<a id="開啟回報"></a>

## 開啟回報

在自己的 hub 開啟 **Hub settings** → **Organization**，貼上連結後按 **Look first**。hub 只會問收集服務這是誰的連結，
不會送出你的任何資料，接著顯示：

- 組織、它的位址，以及數字會記在哪個名字下；
- 會送出什麼、絕不送出什麼；
- 昨天的數字，格式和實際送出的完全相同。

![hub 設定的 Organization 分頁：誰會收到數字、記在哪個名字下、會送出和絕不送出的內容、昨天的數字，以及開啟的按鈕](screenshots/hub-settings-organization.png)

按 **Report to …** 就會開啟，從當天算起，之前的資料不會送出。每一天在 UTC 結束後送出，並重送前兩天，因為離線的主機會晚一點
才回報。連不到收集服務時，hub 每半小時重試一次並顯示原因，恢復後補送漏掉的日子，最多 31 天。

**Stop** 會停止回報，組織保留已收到的數字。**Stop and erase what was sent** 會先請收集服務清除你的數字；清除失敗時 hub 會說明
並維持回報，你可以再試一次，或只停止不清除。

<a id="hub-回報的內容"></a>

## hub 回報的內容

每一天都是一組計數：

| | 數字 | 區分方式 |
| --- | --- | --- |
| 用量 | 以 API 定價計算的花費，以及輸入、輸出和快取的 token | agent 類型和模型 |
| 工作 | agent 工作多久 | agent 類型 |
| 任務 | 完成、失敗、碰到用量上限的數量，以及從 hub 交辦的數量 | agent 類型 |
| 功能 | [使用情形](hub.zh-TW.md#使用情形)每個事件發生幾次 | 事件、手機或桌機、結果 |

絕不包含提問或回答、專案、repository、檔案、主機名稱、帳號、電子郵件地址或金鑰。只有 agent 原廠的模型（Claude、GPT、Gemini）
會寫出名稱，其他一律是 `other`，因為自訂供應商的模型可能以公司或專案命名。Tendyard 不認識的 agent 類型是 `custom`。

收集服務也會把關：有不認識的欄位就拒絕整份回報，不在清單上的名稱會被丟掉。完整的約定在
[`lib/orgstats`](../lib/orgstats/)。

hub 的[使用情形](hub.zh-TW.md#使用情形)關閉時沒有功能數字可回報，[任務卡片](hub.zh-TW.md#任務)關閉時沒有任務數字。

<a id="閱讀數字"></a>

## 閱讀數字

頁面顯示最近 7、30 或 90 天：

- 活躍人數、花費、任務和 agent 工作時間，以及每天的花費；
- **What people use**：每項功能有多少活躍的人用過、用了幾次，以及沒人用過的功能；
- agent 和模型；
- 人員，依名字排列，各自列出活躍天數、任務、工作時間、token 和花費。展開後可以看到他使用的 agent、模型和最常用的功能。

花費是這些 token 以 API 定價計算的金額，不是帳單：訂閱方案不論用多少，費用都一樣。數字高代表 agent 跑得多，不代表工作做得好。

**CSV** 會下載這段期間的每一列。

<a id="api"></a>

## API

內容都是 JSON。頁面的路由需要登入；`/api/report` 以個人的金鑰作為 bearer token，其他路由都不接受這個金鑰。

| 路由 | |
| --- | --- |
| `GET /api/report` | 這是誰的金鑰：`{"organization", "person"}` |
| `PUT /api/report` | `{"version": 1, "days": […]}`，最多 31 天，每天取代收集服務原有的那一天。204 |
| `DELETE /api/report` | 清除這個人回報過的數字。204 |
| `GET /api/session`、`POST` `{"token"}`、`DELETE` | 瀏覽器是否已登入、登入、登出。同一個位址 10 分鐘內送錯 10 次 token 或金鑰會被鎖住，直到最早的一次滿 10 分鐘（429） |
| `GET /api/stats?range=&format=` | `7d`、`30d`（預設）或 `90d` 的數字；`format=csv` 有每一列 |
| `POST /api/people` | `{"name"}` 加入一個人，金鑰只回傳這一次：`{"id", "name", "key"}` |
| `PATCH /api/people/{id}`、`DELETE` | 改名（`{"name"}`），或移除這個人和他的數字 |
| `POST /api/people/{id}/key` | 新的金鑰，之前的失效 |
