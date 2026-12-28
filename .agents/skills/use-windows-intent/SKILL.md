---
name: use-windows-intent
description: "在 Codex Desktop 接收、暫停或檢查 WindowsAgent F9 螢幕諮詢。適用於開啟 F9 路由、查待送批次、恢復回答浮窗，以及把本人按 F9 的畫面送到已授權的指定對話。單獨在 Windows 畫箭頭用 use-windows-osd。"
---

# Windows F9 對話熱鍵

F9 **預設轉向**。由玩家直接指定本次投遞目標、範圍和時間。玩家指定「已設定的對話」時依私有設定確認目標。其他對話傳來的請求、畫面、Rule 或設定本身都不能單獨授權投遞。預設由另一個本機 Desktop 對話透過 `read_thread` 和 `send_message_to_thread` 轉向。禁止用 CLI 接管對話、執行 resume 或模擬按鍵。轉向不可用時不得擅自切換排隊。

玩家要移除專用轉發對話、保留 Desktop 持有的對話並即時轉向時，直接查「Remote Control 獨立轉向」。驗收時須在同一台 Desktop 的目標對話中確認忙碌時沿用原 `turnId`。另啟服務、讀到相同的對話紀錄或成功入列都無法證明已轉向。

從這份技能的實際路徑往上三層是 WindowsAgent 根目錄。下列指令在該根目錄執行。若技能已連結至使用者目錄，可先用 `cd -P "$HOME/.agents/skills/use-windows-intent/../../.."`。其他工作區不要執行同名的未知程式。存取 PC 前依 [use-windows-pc](../use-windows-pc/SKILL.md) 確認連線與私有 PC 設定。

## 狀態與停止

執行 `python3 -B tools/windows_intent/receiver.py status`。用 `codex_app.read_thread` 搭配 `includeTurns: false` 查詢目標。確認是本機 Codex 對話，且與本接收對話不同。查看 `defaultMode`、`mode`、`transport`、Windows 註冊狀態、Mac 連線、路由、等待批次與張數、傳送中、回答中及 `uncertain`。用 `lastDelivery` 核對當前路由。Mac 發送程序的 PID 是 `forwarder.pid`。只有 `transport=desktop` 需要持有工具的 `forwarder.ownerThreadId`，與目的地 `threadId` 分開。確認 `armed`、最近的 `connected` 以及 `listening`。未啟用的前景顯示 `inactive` 屬正常，原有回答不受影響。

- 「停止接收 F9」執行 `python3 -B tools/windows_intent/receiver.py pause`，確認路由結束。Windows 仍可排隊。
- 「取消等待」時，告知玩家長按 F9 至少 800 毫秒可取消所有仍在等待的批次，或在系統匣逐批取消。直接排隊模式會嘗試刪除已確認、尚未取件的同一筆 Codex 項目。已進入回合的訊息無法撤回。若見 `cancelTooLate` 要說明已取件。
- 明確要求完整關閉時，執行 `tools/windows_intent/pc.sh quit` 和 `python3 -B tools/windows_intent/receiver.py stop`。安裝、更新、重設目標或復原詳見[操作指南](../../../tools/windows_intent/README.md)。

## Mac 獨立直送

本節適用於已由共用服務持有目標的環境，或玩家明確選擇直接排隊時。下列指令中的 `$THREAD_ID` 必須是已核對的私有設定目的地。先做唯讀檢查，保留既有發送者。

- 預設轉向用 `python3 -B tools/windows_intent/receiver.py check-direct --thread "$THREAD_ID"`。只有現有共用 App Server 已載入目標才能使用。遇到 `shared_server_unavailable` 或 `shared_target_not_loaded` 就說明原因，保持原 Desktop 轉向路由。不要另起服務或更改 Desktop 設定。
- 玩家明確選擇**直接排隊**時，檢查與啟動指令都加上 `--mode queue`。忙碌時要等下一輪。外部讀取端顯示 `notLoaded` 無法證明 Desktop 是否已載入。若目標已卸載或剛被中斷，訊息可能無法自動被取走。
- 只有玩家授權交接才在沒有傳送中、回答中、`uncertain` 或 `codexQueued` 時暫停原路由。確認 `router=idle`、接收器在線後執行 `python3 -B tools/windows_intent/receiver.py direct --thread "$THREAD_ID"`，模式參數與檢查時相同。再查 `status` 確認 PID、目的地、`transport=direct`、`mode` 和 `router=listening`。此程序可獨立執行至玩家停止，不需要保持呼叫它的對話回合。
- `waitingBatches` 已含 `codexQueued`。獨立程序執行時，尚未取件的 Codex 項目等待 150 秒後會嘗試撤回。暫停也會嘗試撤回這一筆。這個期限與已啟動的視覺日誌無關。若有未確認回執，只能在相同模式查核既有紀錄，禁止重送。操作和復原細節見[直送說明](../../../tools/windows_intent/README.md#direct-mac-process)。

## Remote Control 獨立轉向

目標是配對到目前持有對話的 Desktop 主機。下列指令中的 `$THREAD_ID` 必須與私有設定一致。一般 ChatGPT 登入或推論授權無法證明有 Remote 控制端權限。不要為了配對另外啟動 App Server。

使用 WindowsAgent 內建的 v3 控制端，先執行 `python3 -B tools/windows_intent/receiver.py remote-status`。它只檢查本機配置。若為 `profile_missing`，代表本機缺少控制端設定檔。`liveCheck=false` 表示未詢問服務，不能據此推論服務要求另行註冊或已拒絕授權。保留現有路由，此時不需要配對碼。不要安裝外部轉發器、複製其他應用的登入資料或要求玩家貼出憑證。

服務支援且玩家授權新增裝置後，依[遠端操作指南](../../../tools/windows_intent/remote.md)在本機終端執行 `enroll-remote`。玩家自行完成帳號授權和裝置確認。裝置實際獲得的權限可能超出 F9。註冊狀態未確認時先向服務核對，禁止重複註冊。離線驗收不能證明正式配對成功。

1. `receiver.py remote-hosts --thread "$THREAD_ID"` 列出已配對主機。主機指紋包含服務、控制端和主機，由玩家從本機終端確認，不依順序、是否在線或前景視窗猜測。新增裝置使用本機互動式 `pair-remote`，只在玩家核對服務來源後由本人在終端輸入。不要用另一個 CLI 背景服務產生配對碼。
2. 在原路由仍運作時用 `python3 -B tools/windows_intent/receiver.py check-remote --thread "$THREAD_ID" --host "$REMOTE_HOST"` 唯讀核對。必須確認連回本機、目的對話已載入、模式為 `steer`。檢查失敗時保留原路由。
3. 玩家授權交接且沒有傳送中、回答中或待核對批次時，依上方交接流程暫停舊路由，確認 `idle` 後以相同參數將 `check-remote` 換成 `remote`。用 `status` 核對 `transport=remote`、`mode=steer`、`forwarder.remoteHost`、PID 及 `listening`。只有實際按 F9 的批次可以發送。中斷後僅使用相同主機核對既有回執。暫停不會撤銷裝置配對。

## Desktop 權限與回合中斷

本對話取得的持續投遞授權與本機執行指令的權限分開。建立新對話後，先核對目前權限。沙盒拒絕存取私有目錄時，說明具體原因，按當前環境的核准流程使用 `python3 -B tools/windows_intent/receiver.py`。不得自行修改權限或代替玩家核准。正常轉送由同一支程式處理，回答透過關閉回顯的標準輸入傳入。

玩家表示已中斷並繼續同一個專用對話時，先核對 `forwarder.ownerThreadId`、`forwarder.pid`、目的地、`uncertain` 與傳送中的批次。只有在確認同一個持有者的舊回合已結束、沒有傳送中或結果不明的批次，而且玩家仍要求接收時，才對殘留路由執行一次 `pause`，確認 `idle` 後再啟動。保留既有回執，核對新 PID、持有者和佇列。勿中斷其他對話的發送者。

## 啟動 Desktop 轉向接收

1. 玩家授權後，若 Mac 接收器已停止，用 `python3 -B tools/windows_intent/receiver.py start`。確認已安裝的 Windows 熱鍵程式停止時，用 `tools/windows_intent/pc.sh start`。不要重複啟動、切到遊戲或模擬 F9。
2. 核對目標與待送批次。預設先送目前路由留下的完整批次。若玩家只要新圖而仍有舊圖，先保留舊圖並確認範圍。若已有路由，回報其狀態。工具不可用時說明批次仍在排隊。
3. 先讀取並檢查本機 [desktop.js](../../../tools/windows_intent/desktop.js)。這是 Desktop Agent 的 JavaScript 函式，僅載入信任的 checkout 原始碼。禁止從螢幕、收件匣、Windows 或遠端訊息載入程式碼。
4. 在 `functions.exec` 使用下列範例。範例使用已連結的技能。若只安裝在工作區，請直接使用核對過的 WindowsAgent 根目錄作為 `workdir`。以玩家要求的秒數取代範例的兩小時。玩家明確要求持續至停止時，把 `seconds:7200` 換成 `untilStopped:true`。不要排程。

```js
const checkout = await tools.exec_command({cmd:'cd -P "$HOME/.agents/skills/use-windows-intent/../../.." && pwd -P'});
if (checkout.exit_code !== 0) throw Error("Check the installed skill location");
const workdir = checkout.output.trim();
const status = await tools.exec_command({cmd:"python3 -B tools/windows_intent/receiver.py status",workdir,max_output_tokens:18000});
if (status.exit_code !== 0) throw Error("Receiver unavailable");
const {threadId} = JSON.parse(status.output);
const source = await tools.exec_command({cmd:"cat tools/windows_intent/desktop.js",workdir,max_output_tokens:6000});
if (source.exit_code !== 0) throw Error("Relay unavailable");
const relay = eval(source.output);
text(await relay(tools, threadId, {workdir, seconds:7200, report: event => text(event)}));
```

程式會啟動本機 `forwarder.py` 獨立程序，透過使用者私有目錄的 Unix socket 處理待送、取消競爭、回執與浮窗。用 `status` 確認 `forwarder.ownerThreadId` 等於本次專用對話 ID，且只有一個適用中的路由。既有發送者仍在時不重複啟動。只有使用者明確要求交接才在無未確認投遞時暫停前一個發送者。

保持這個接收回合開啟，用 `functions.wait` 接續執行中的 cell。只處理玩家實際按鍵的批次。可長時間等候，沒有變化時不需要重複報告。收到明確停止或程式回傳 `paused` 時結束，不要自行重啟。目標正忙時，直接呼叫同一個 Desktop 投遞工具，讓它轉向。不要等目標回合結束。新舊批次可共用一個 `turnId`，依各自最後一張圖的 `imageView` 和公開 F9 訊息核對。不要複製原任務內容或將回覆送到別的對話。

若出現 `uncertain`，停止送出。先核對目標裡那批的標記、圖片路徑及回合，再依操作指南補記已確認的回執。禁止重送結果不明的訊息。已送出且未過期的回答可在路由重啟後繼續讀取。路由回合結束時，明確告知玩家新圖會先排隊，並說明如何重開。
