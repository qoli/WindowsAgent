# F9 Remote 配對與交接手冊

目標是讓獨立的 Mac 程序把 Windows 上的 F9 截圖送進**目前持有對話的 Codex Desktop**。若對話正在回答，沿用同一個回合轉向。玩家只接收建議，Windows 浮窗繼續串流顯示文字和標記。

> **接手位置（2026-12-28）**
>
> 原本的 Desktop 轉發仍在監聽。WindowsAgent 尚未向正式服務發起授權，沒有待確認的授權頁或配對碼。
>
> **下一步**是補齊本機控制端設定，讓 `remote-status` 從 `profile_missing` 進入 `enrollment_required`。做到第 3 步就能檢查連線，全程保留舊路由。第 4 步才會切換發送者。

## 這次要驗證什麼

待驗證的方案是**沿用與 rcodex 相同的公開 `client_id`，由 WindowsAgent 具名發起新的授權**。玩家自己在瀏覽器審核。既有的 Codex 登入資料不參與這個流程。程式從私有設定的 `appId` 讀取識別碼，目前沒有內建指定值。

| 問題 | 目前的證據 |
| --- | --- |
| 送出什麼名稱？ | 授權請求的 `originator`、控制端的 `User-Agent` 和連線時的 `clientInfo.name` 都是 `WindowsAgent`。瀏覽器保留自己的 User-Agent。 |
| 相同 ID 是否足以判定冒充？ | [OAuth 規格](https://www.rfc-editor.org/rfc/rfc6749.html#section-2.2)將公開識別碼和客戶端驗證分開。單看 ID 無法判定冒充。Codex 的[本機分類函式](https://github.com/openai/codex/blob/rust-v0.180.0-alpha.5.1/codex-rs/login/src/auth/default_client.rs#L143-L152)也沒有把 `WindowsAgent` 歸為第一方。 |
| 正式服務會接受嗎？ | 尚未驗證。[第三方的實機紀錄](https://github.com/jonathanroomer/NightBloodRemote/blob/4824aceb1cd04ac521f7f0342771c20edad60dac/README.md#L50-L65)顯示另一個具名控制端曾成功配對。WindowsAgent 仍需獨立驗收。 |

## 從這裡接手

在 Mac 的 WindowsAgent 倉庫根目錄開啟互動式終端。以下指令按階段執行，沿用同一個終端。只做現況檢查時，執行這一段就夠了。

```bash
F9_RECEIVER=tools/windows_intent/receiver.py
python3 -B "$F9_RECEIVER" remote-status
python3 -B "$F9_RECEIVER" status
```

| `remote-status` 的 `state` | 下一步 |
| --- | --- |
| `profile_missing` | 先做第 1 步。`liveCheck=false` 表示本次只檢查本機，無法推斷服務是否接受或拒絕授權。 |
| `enrollment_required` | 本機設定通過格式檢查。進入第 2 步，由玩家本人授權。 |
| `enrollment_unconfirmed` | 上次的註冊結果不明。依第 2 步核對原裝置，避免重複註冊。 |
| `enrolled` | 已有本機註冊紀錄。進入第 3 步重新列出主機，核對服務端現況。 |

從 `status` 確認 `threadId` 是玩家選定的目的地。Desktop 路由的 `forwarder.ownerThreadId` 是轉發對話，兩者用途不同。核對後再從本機狀態取值，避免手抄對話 ID。

```bash
THREAD_ID="$(python3 -B "$F9_RECEIVER" status | python3 -B -c 'import json, sys; print(json.load(sys.stdin)["threadId"])')"
```

## 1. 補齊控制端設定

**下一個實作缺口是首次設定。** [目前的 CLI](receiver.py) 沒有建立控制端設定檔的子命令。[RelayAccess](remote_access.py) 在開啟瀏覽器前就會讀取並驗證全部欄位。只填 Client ID 仍無法開始。

先核對 [Desktop 的 Remote 設定](https://learn.chatgpt.com/docs/remote-connections) 與工作區權限。確認目標對話已在這台 Mac 載入，且該帳號和工作區可以使用 Remote。下表列出目前程式所需的資料與環境。

| 需要確認 | WindowsAgent 目前的要求 |
| --- | --- |
| 控制端註冊 | 可供 WindowsAgent 使用並支援 Remote 裝置註冊的 OAuth 應用身分。確認可用的共用或獨立註冊、一般權限及允許的回呼網址。 |
| 登入與主機服務 | 服務方提供的登入、授權交換、控制及配對位置。服務端使用 HTTPS，瀏覽器回呼限定 `http://127.0.0.1:<port>/callback`。 |
| 帳號與工作區 | 登入前須有服務方確認的 `accountUserId` 和 `workspaceId`。若只能在登入後取得，先實作分階段設定，讓玩家核對帳號與工作區後再登記裝置。不要猜值。 |
| Mac 環境 | Python 3.10 以上、`websockets` 13.1 以上、macOS `keyring`、Swift 工具鏈及 Secure Enclave。 |

若要向服務方確認相容性，可以直接使用以下問題。

> WindowsAgent 是一個在 macOS 本機執行的開源控制端，使用者會自行在瀏覽器登入並確認裝置。它需要連到已開啟的 Desktop 對話。現有的公開原生用戶端註冊是否涵蓋這種 Remote 控制端？若需要獨立註冊，申請方式、允許的回呼、權限及帳號／工作區識別資料的取得方式為何？

資料齊備後，按照[控制端設定欄位表](remote.md#windowsagent-controller-profile)準備一份完整的 v3 設定。以下兩個檔案的用途不同。

| Mac 私有檔案 | 用途 |
| --- | --- |
| `~/.local/state/windowsagent/intent/profile.json` | 既有 F9 目的對話、程式綁定及提示詞。原樣保留。 |
| `~/.local/state/windowsagent/intent/remote-controller/profile.json` | 新增的 Remote 控制端設定。目錄用 `0700`，檔案用 `0600`，由目前使用者持有。 |

公開 Client ID 識別 OAuth 註冊，裝置註冊後另有控制端 ID，選擇主機時再使用主機指紋。

設定及憑證留在倉庫外。不要匯入其他應用的登入檔、把權杖填入設定，或向對話貼出回呼網址、主機清單及配對碼。重跑 `remote-status`，確認進入對應狀態。

## 2. 玩家本人登入並確認裝置

僅在 `enrollment_required` 時執行。裝置權限可能涵蓋更多對話，請在瀏覽器核對應用身分、帳號、工作區與授權範圍。若顯示內容和預期不符，直接取消。

```bash
python3 -B "$F9_RECEIVER" enroll-remote --thread "$THREAD_ID"
```

[互動授權流程](remote_grant.py)分成帳號授權和裝置確認。程式只在裝置確認階段明確要求重新登入。帳號授權頁是否再次顯示同意畫面由服務決定。每次回呼等待上限為 5 分鐘，收到有效回呼後程式會自動交換授權碼。若需要在交換前由玩家再確認一次，現有程式還沒有這個停點。

成功會回報 `state=enrolled`、`protocol=3`。macOS 鑰匙圈會保存用於續期的權杖。背景發送程序不會代替玩家登入。

**僅在 `enrollment_unconfirmed` 時**，用原裝置金鑰驗證一次。若仍不明，保留現有紀錄，從服務方的裝置管理核對結果。

```bash
python3 -B "$F9_RECEIVER" verify-remote-enrollment --thread "$THREAD_ID"
```

## 3. 配對到持有這個對話的 Mac

先列出控制端已配對的主機。這一步可能更新授權與本機清單紀錄，不會發送 F9。

```bash
python3 -B "$F9_RECEIVER" remote-hosts --thread "$THREAD_ID"
```

若已看到正確的 Desktop 主機，跳過配對。否則請確認**該 Desktop 主機**能提供相容的手動配對碼。若介面只支援手機掃碼，保留現有路由，不另啟主機。另開 CLI 背景服務取得的碼不能證明它持有原對話。

```bash
python3 -B "$F9_RECEIVER" pair-remote --thread "$THREAD_ID"
```

配對碼由玩家在本機終端的隱藏提示輸入。再執行一次上面的 `remote-hosts`。`host_added` 代表清單中出現一個新主機指紋。`check_hosts` 或 `remote_pair_unconfirmed` 先核對清單，不重送配對碼。核對主機名稱及 `online=true` 後，把該列的 32 字元 `host` 指紋貼到下一個 `read` 提示。

```bash
printf 'Remote 主機指紋 > '
read -r REMOTE_HOST
python3 -B "$F9_RECEIVER" check-remote --thread "$THREAD_ID" --host "$REMOTE_HOST"
```

核對下列四個欄位。目標正在工作時，`localStatus` 也可以是 `active`。

```json
{"state":"ready","mode":"steer","transport":"remote","localStatus":"idle"}
```

這項檢查會連上主機並讀取對話狀態與最近的回合。它不會新增訊息或接管發送權。目標對話可以是 `localStatus=idle`，同時舊發送者仍保持 `router=listening`。不要執行 `codex exec resume`、另啟主機或改成排隊。

## 4. 交接發送權

**若只驗證配對，到第 3 步就停。** 玩家決定切換時，先暫停按鍵，讓現有批次完成，並重新執行 `status`。確認下列條件。

- `running=true`、`receiver.state=connected`，目的對話與第 3 步一致。
- `waitingBatches=0`、`waitingFrames=0`，`uncertain` 和 `codexQueued` 都是空清單。
- `receiver.windows.queue` 中的 `waiting`、`dispatching`、`answering` 都是零。只看等待數會漏掉正在送出或回答的批次。

先停舊發送者，保留接收器和 Windows 熱鍵。

```bash
python3 -B "$F9_RECEIVER" pause
python3 -B "$F9_RECEIVER" status
```

確認 `router=idle`、接收器仍連線且沒有新批次，再單獨執行下一段。啟動後發送者可以立即處理佇列。

```bash
python3 -B "$F9_RECEIVER" remote --thread "$THREAD_ID" --host "$REMOTE_HOST"
python3 -B "$F9_RECEIVER" status
```

核對 `router=listening`、`transport=remote`、`mode=steer`。比對 `forwarder.pid` 與啟動回報，確認 `forwarder.remoteHost` 是剛才的指紋。此時獨立 Mac 程序持有發送權，可以結束專用轉發回合。

## 5. 用兩批真實 F9 驗收

玩家在已綁定的程式中選擇可分享的畫面，確認 `receiver.windows.registration=armed`。只使用玩家本人按下的 F9。每次查看 `status` 時先核對 `lastDelivery.id` 已更新，避免把上一批回執算進來。

| 驗收項目 | 動作和通過條件 |
| --- | --- |
| 閒置送出 | 目的對話閒置時短按 F9。等約一秒讓這批結束，看到 `lastDelivery.transport=remote`、`delivery=sent` 後記下第一批的 `turnId`。在對話核對圖片已被開啟。 |
| 忙碌轉向 | 第一批已送出且回合仍在回答時，再短按一次。第二批應有**不同的批次 ID、相同的回合 ID**，並在同一回合看到第二批圖片。若第一回合已結束，這次只能驗證閒置送出。 |
| 串流與最終文字 | 目標有發出中途回覆時，核對 `lastDelivery.streamed`、`progress` 與 Windows 上的文字更新。最終回覆查 `lastDelivery.osd.stage=final`、`phase=shown`。新批次優先顯示。 |
| 標記 | 在畫面穩定且回覆含箭頭或標籤時，核對 `lastDelivery.osd.requested`、`marks` 和實際位置。例如 `phase=shown`、`requested=2`、`marks=0`、`reason=target_unverified` 表示浮窗已顯示，但兩個標記都未通過畫面核對。 |

[轉向邏輯](direct_delivery.py)會核對 `expectedTurnId`。只看 `steeringRequested` 不能證明轉向成功。兩次按鍵若合併成一批，測到的是多張截圖。[Windows 畫面核對](../../internal/intent/overlay_windows.go)可以移除未確認的標記。切換前景不會改派或撤銷既有回答。

## 6. 失敗時保留證據並恢復

| 現象 | 處理方式 |
| --- | --- |
| `private_remote_profile_required` 或 `invalid_remote_profile` | 先查控制端目錄、檔案擁有者、權限和欄位。這些檢查在本機進行。 |
| `remote_authorization_required` | 記下出錯的命令及階段。此碼可能來自登入取消、授權回應欄位、鑰匙圈或 HTTP 401／403，不能單憑它判定服務拒絕某個 Client ID。 |
| `remote_host_mismatch`、`remote_requires_same_mac` 或 `shared_target_not_loaded` | 在原 Desktop 開啟目標對話，核對主機與工作區，重做第 3 步。不要接管對話。 |
| `router_already_listening` | 先查 `status` 中是哪個程序持有發送權。不要重複啟動。 |
| `uncertain` 非空、`steer_turn_changed` 或發送後斷線 | 保留回執。核對原主機、對話、批次標記、圖片和回合，避免重送。處理方式見[投遞與復原](README.md#delivery-and-recovery)。 |

### 回到 Desktop 轉發

若還沒交接，舊路由照常運作。已交接時先確認沒有未核對的投遞，再按第 4 步執行 `pause` 並確認 `router=idle`。回到原本的專用轉發對話，依 [Desktop 轉發操作](README.md#desktop-steering)重新啟動。可直接使用這段話。

> 請用 $use-windows-intent 持續接收 F9 到我說停止，把我親自按下 F9 的畫面送到已設定的對話，預設轉向，只提供建議。

最後核對 `transport=desktop`、`mode=steer`、`router=listening` 及原目的地。`pause` 只停止轉發，Windows 仍能排隊。若要撤銷裝置信任，需另外在服務方的裝置管理操作。

## 開發者驗證

本機隔離測試已涵蓋模擬授權、裝置驗證、配對和同回合轉向。若要修改首次設定，先用[測試服務](remote_test_service.py)驗證帳號不符、玩家取消、重複註冊和回執遺失等情況。新增設定流程不應自行啟動發送者。

```bash
python3 -B -m unittest discover -s tools/windows_intent -p 'test_remote*.py'
```

確認沒有跳過整合測試。記錄正式驗收時，只保留失敗階段、錯誤碼、兩批是否共用回合、實際顯示的標記數及是否已恢復原路由。測試服務的結果不能代替正式配對或 Windows 畫面驗收。
