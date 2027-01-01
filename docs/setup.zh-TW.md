# 架設 Tendyard

[English](setup.md) | 繁體中文

這份指南從空白的主機開始，一路做到一個看得到所有主機上 agent 的 hub。請依序進行：每一步都需要
前面的步驟，結尾也都附上檢查方式。最後兩步是選用的。

- **一台主機、一個 agent：**只需要[安裝執行檔](#安裝執行檔)，接著執行 `agentapi server -- claude`，
  打開 `http://localhost:3284/chat`，和 [README](../README.zh-TW.md#快速開始) 相同。
- **多台主機集中在一頁：**完成 hub 與工作主機的步驟，做到[讓每台工作主機加入](#讓每台工作主機加入)。
- **計入 Tendyard 之外的工作階段用量：**在有這類工作階段的主機加上[用量回報程式](#用量回報程式)。
- **在 hub 裡看 GitHub issue：**加上 [hub 的 GitHub App](#github-app)。

## 目錄

- [hub 與工作主機分工](#角色)
- [開始前先確認這些條件](#開始之前)
- [hub 的 token 只需要產生一次](#憑證)
- [把執行檔裝在能自行更新的位置](#安裝執行檔)
- [把 hub 執行成服務](#執行-hub)
- [讓每台工作主機加入](#讓每台工作主機加入)
- [選用：回報每台主機的全部用量](#用量回報程式)
- [選用：連接 GitHub 以使用 Issues 頁](#github-app)
- [保持最新版本](#更新)
- [架設時常見的狀況](#架設問題)

<a id="角色"></a>

## hub 與工作主機分工

| 角色 | 執行 | 需要 |
| --- | --- | --- |
| hub 主機 | `agentapi hub serve`，常駐 | 瀏覽器與工作主機都連得到；要用 Issues 頁時，連得到 `api.github.com` |
| 工作主機 | agent：`agentapi server` 實例；可以再加上用量回報程式 `agentapi host serve` | 已登入的 agent CLI |

同一台主機可以兼任兩者。

<a id="開始之前"></a>

## 開始前先確認這些條件

**網路。**每一列是左邊那台主動建立的連線，請在左邊的主機上用 `curl` 確認：

| 從 | 到 | Port | 用途 |
| --- | --- | --- | --- |
| 你的瀏覽器或手機 | hub | 3290 | hub 的頁面 |
| 工作主機 | hub | 3290 | 實例把簽章過的事件送到 `/hooks`；用量回報程式送出回報 |
| hub | 工作主機 | 各實例的 port（3284…） | hub 讀取摘要、代理聊天介面 |
| hub | `api.github.com` | 443 | 只有使用 GitHub App 時：hub 讀取 issue、送出留言 |

hub 不需要對外的網址：GitHub 從不呼叫它，GitHub App 的設定流程也只經過你的瀏覽器。請使用主機之間
能直接連到的位址，例如區網或 VPN 位址。需要先登入的網址（例如 Coder 工作區的 port 網址）不能當
`/hooks` 用：事件會被轉址到登入頁，送不到 hub。

**每台工作主機上，**以執行 agent 的使用者確認：

- 要用的 agent CLI（`claude`、`codex`、`pi`、`agy`）已安裝並登入。在終端機各執行一次確認。沒登入時，聊天
  介面會出現登入卡片。
- 如果要讓 agent 推送分支或開 pull request，`git` 與 `gh` 要能用這台主機自己的憑證運作
  （`gh auth login`、SSH key）。hub 不會給 agent 任何 GitHub 存取權。
- 登出後服務仍會繼續執行。`agentapi host install` 與使用者層級的 hub 服務，需要在登出後仍存在的
  systemd user instance：`sudo loginctl enable-linger <user>`。沒有 systemd 的容器（例如 Coder
  工作區）要用其他方式啟動用量回報程式（[`agentapi host`](cli.zh-TW.md#agentapi-host)）。

<a id="憑證"></a>

## hub 的 token 只需要產生一次

產生登入 hub 用的 token，存在密碼管理器裡：

```bash
openssl rand -hex 32   # HUB_TOKEN：登入 hub 頁面用
```

| 值 | 放在 | 能做什麼 |
| --- | --- | --- |
| `HUB_TOKEN` | hub（`AGENTAPI_HUB_TOKEN`）、你的瀏覽器 | hub 頁面能做的所有事 |
| 實例 API token（選用） | hub（`AGENTAPI_HUB_INSTANCE_TOKEN`）、你以 `--api-token` 啟動的實例 | 使用那些實例的 API |

工作主機不需要共用的值：每台加入時會用 hub 頁面上的加入碼取得自己的金鑰（見[讓每台工作主機加入](#讓每台工作主機加入)）。
各個值能存取什麼，見 [Token 讓受信任主機共用存取權](hub.zh-TW.md#token-與安全性)。

<a id="安裝執行檔"></a>

## 把執行檔裝在能自行更新的位置

每台主機都以實際執行它的使用者，把 `agentapi` 裝到 `~/.local/bin`：

```bash
OS=$(uname -s | tr "[:upper:]" "[:lower:]")
ARCH=$(uname -m | sed "s/x86_64/amd64/;s/aarch64/arm64/")
mkdir -p "$HOME/.local/bin"
curl -fsSL "https://github.com/k1dav-c/agentapi/releases/latest/download/agentapi-${OS}-${ARCH}" \
  -o "$HOME/.local/bin/agentapi"
chmod +x "$HOME/.local/bin/agentapi"
agentapi --version
```

`agentapi update` 與 hub 發起的更新，會直接替換執行檔所在位置的檔案。放在使用者無法寫入的目錄
（例如 root 擁有的 `/usr/local/bin`）時，沒有 `sudo` 就無法更新，hub 也會把那台主機標成需要一次性
設定。如果有程式非得從 `/usr/local/bin` 找到它，就建立連結：
`sudo ln -sf "$HOME/.local/bin/agentapi" /usr/local/bin/agentapi`。已經用另一種方式裝好的主機，修正
方法見[從 hub 更新](hub.zh-TW.md#從-hub-更新)。

**檢查：**`agentapi --version` 印出你下載的版本。

<a id="執行-hub"></a>

## 把 hub 執行成服務

在 hub 主機上，把 token 寫進只有你能讀的檔案：

```bash
mkdir -p ~/.config
cat > ~/.config/agentapi-hub.env <<'EOF'
AGENTAPI_HUB_TOKEN=<HUB_TOKEN>
EOF
chmod 600 ~/.config/agentapi-hub.env
```

再把它執行成 systemd user service：

```ini
# ~/.config/systemd/user/agentapi-hub.service
[Unit]
Description=Tendyard hub

[Service]
EnvironmentFile=%h/.config/agentapi-hub.env
ExecStart=%h/.local/bin/agentapi hub serve --port 3290
Restart=on-failure

[Install]
WantedBy=default.target
```

```bash
systemctl --user daemon-reload
systemctl --user enable --now agentapi-hub
```

沒有啟用 lingering 時（見[開始前先確認這些條件](#開始之前)），改用 system unit：同一份檔案放在
`/etc/systemd/system/`，加上 `User=<你>`，`EnvironmentFile` 改成絕對路徑，`WantedBy=multi-user.target`，
並以 `sudo systemctl` 管理。

加上 `--bind <位址>` 可以只監聽某個介面，例如 VPN 的位址。hub 把實例、任務、用量紀錄、GitHub App
和模型供應商都存在同一個資料庫 `~/.agentapi/hub/hub.db`。

**檢查：**

```bash
systemctl --user status agentapi-hub
journalctl --user -u agentapi-hub | grep 'agentapi hub join'   # 每個位址各一行 join 指令
```

打開 `http://<hub>:3290/`，用 `HUB_TOKEN` 登入。空的 hub 會顯示如何連接第一批 agent。

<a id="讓每台工作主機加入"></a>

## 讓每台工作主機加入

在每台工作主機上執行一次。加入碼放在環境變數裡，不要留在 shell 歷史紀錄。hub 頁面上的 **+**（新增對話框）
和設定裡 Machines 分頁的 **New join code** 都能產生加入碼；一組只能用一次，一小時內有效：

```bash
read -rs AGENTAPI_HUB_JOIN_CODE && export AGENTAPI_HUB_JOIN_CODE
agentapi hub join http://<hub>:3290/hooks --public-url 'http://{ip}:{port}' --allow-update
```

- `join` 用加入碼換取這台主機自己的金鑰，它的實例和用量回報程式都用這把金鑰簽章；接著送一個簽章過的
  測試事件，hub 不接受就停下。
- 它把 hub 寫進 `~/.agentapi/config.yaml`，這個使用者的每個 `agentapi server` 啟動時都會讀。正在執行的
  實例會立即加入。
- `{ip}` 會換成這台主機通往 hub 的位址，位址變了也會跟著更新。
- `--allow-update` 讓 hub 可以更新這台主機的實例；不加的話就自己手動更新。

每個實例的對話預設就會在重啟與更新後保留下來，保存在 `~/.agentapi/state/` 下的
[狀態資料庫](agents.zh-TW.md#持久保存的工作階段)。已經有 `state-db: ~/.agentapi/state/{port}.db`
的設定檔會繼續使用那個檔案。

**檢查：**

```bash
agentapi hub status   # hub，以及每個執行中的實例回報到哪裡
```

hub 的清單會出現這台主機的實例。如果實例就在 hub 那台主機上、以 `127.0.0.1` 加入，hub 啟動時要加上
`--allow-loopback-instances`。

<a id="用量回報程式"></a>

## 選用：回報每台主機的全部用量

hub 本來就會計入它列出的實例的花費。用量回報程式（`agentapi host`）會再加上主機在 Tendyard 之外執行的
Claude Code、Codex 和 Pi 工作階段。沒有這類工作階段的主機可以略過。在已加入的工作主機上執行：

```bash
agentapi host install --now   # systemd user service；容器的做法見 agentapi host
```

它每五分鐘以主機自己的金鑰簽章回報一次，只送數字和目錄名稱（[`agentapi host`](cli.zh-TW.md#agentapi-host)），
不監聽任何 port。

**檢查：**

```bash
agentapi host status   # hub、回報是否開啟，以及服務的狀態
```

第一次回報之後，hub 設定的 Machines 分頁會在這台主機上顯示 **usage reported**。

<a id="github-app"></a>

## 選用：連接 GitHub 以使用 Issues 頁

登入 hub 後，打開：

```text
http://<hub>:3290/github/connect?org=<組織>   # 個人帳號就不加 ?org=
```

![連接 hub 的 GitHub App](screenshots/github-connect.png)

在 GitHub 上確認建立，再選要安裝 App 的 repo。設定過程只有你的瀏覽器在 GitHub 與 hub 之間往返，所以 hub
可以留在內網。App 要求的權限是 issues（讀寫）與 metadata（讀取）：hub 讀取 issue，並以 `<app>[bot]` 的身分
送出你寫的 issue 與留言。

7.0 之前連接的 App，權限比 hub 用到的多。它可以繼續使用，你也可以到 GitHub 調低：在 App 設定的
**Permissions & events** 把 Contents、Pull requests 與 Workflows 改成 **No access**，Issues 維持
**Read and write**。GitHub 要求時，到安裝處接受變更。

**檢查：**hub 設定的 GitHub 分頁顯示這個 App 與它的安裝處（[GitHub 設定](hub.zh-TW.md#github-設定)），
Issues 頁也列出這些 repo 的 open issue。在其中一個按 **Hand out**：它的標題、連結和內容會帶進收件匣的
輸入框，由你選擇 agent 並送出（[Issues](hub.zh-TW.md#issues)）。

<a id="更新"></a>

## 保持最新版本

- **hub：**在 hub 主機執行 `agentapi update`，再重啟服務（`systemctl --user restart agentapi-hub`）。
  先更新 hub 再更新工作主機：較新的實例可能需要較新的 hub，例如模型供應商。
- **實例：**Usage 頁的 Versions 卡片可以更新以 `--allow-update` 加入的主機，各自等 agent 空閒時進行
  （[從 hub 更新](hub.zh-TW.md#從-hub-更新)）。其他主機在本機執行 `agentapi update --restart`。
- **用量回報程式：**`agentapi update` 之後執行 `systemctl --user restart agentapi-host`。
- **從 7.0 之前的版本升級：**hub 不再為 issue 啟動 agent，啟動時也會遷移資料庫，之後舊版 hub 就無法開啟它。
  遷移前會先複製一份（[儲存、備份與降版](hub.zh-TW.md#儲存備份與降版)）。還在執行的 issue job 在
  `agentapi host` 更新後會繼續執行，但不再有程式監看或停止它們：請先讓它們做完，或自己停掉。hub 的
  `AGENTAPI_HUB_DISPATCH_TOKEN`，以及呼叫它的 workflow 與 runner，都可以移除。
  hub 的服務設定裡若有 `--dispatch-token`、`--allow-loopback-launchers` 或 `--github-app-file` 也要拿掉：
  從 8.0 起，帶著它們的 hub 無法啟動。

<a id="架設問題"></a>

## 架設時常見的狀況

| 狀況 | 原因 | 處理 |
| --- | --- | --- |
| `hub join` 說 hub 沒有接受測試事件 | 加入碼已用過或已過期、連不到 hub，或回應的是登入頁 | 重新產生加入碼；在工作主機上 `curl -s -o /dev/null -w '%{http_code}' http://<hub>:3290/` 應該立即印出狀態碼；改用能直接連到的位址 |
| 登出後服務就停了 | 這個使用者沒有啟用 lingering | `sudo loginctl enable-linger <user>`，或改用 system unit |
| `agentapi host install` 說 `no systemd user instance` | 沒有 systemd 的容器 | 從工作區的啟動腳本執行 `agentapi host serve`（[`agentapi host`](cli.zh-TW.md#agentapi-host)） |
| hub 的 Versions 卡片要求一次性設定 | 執行檔所在的目錄使用者無法寫入 | 移到 `~/.local/bin`（[從 hub 更新](hub.zh-TW.md#從-hub-更新)） |
| `agentapi update` 因 GitHub 的 rate limit 失敗 | 多台主機共用一個對外 IP | 等一小時，或用 `gh release download` 下載 release，再對照 `checksums.txt` 檢查 |
| Issues 頁沒有列出 repo | App 沒有安裝在任何 repo，或沒有安裝在那一個 | 打開 hub 設定的 GitHub 分頁，把 App 裝到那個 repo |
| 主機沒有顯示 **usage reported** | 用量回報程式沒有執行，或主機在 hub 上沒有金鑰 | 在那台主機執行 `agentapi host status`；用加入碼[重新加入](hub.zh-TW.md#讓主機改用自己的金鑰) |

hub 開始運作之後的問題，見[先依錯誤現象找原因，再調整設定](hub.zh-TW.md#疑難排解)。
