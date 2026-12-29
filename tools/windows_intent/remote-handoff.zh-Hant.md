# F9 從 Mac Receiver 遷移到 Windows

Windows 的 `windows-intent.exe` 同時負責 F9、截圖、批次、Remote Forwarder 和 OSD。玩家在 PC 按鍵後，指定的 Codex Desktop 對話會收到一則文字，內含問題、游標位置和每張截圖的 Windows 絕對路徑。Codex 再透過既有的 PC 檔案連線自行開圖。

**Mac 只需保留 Codex Desktop 和讀取 PC 檔案的能力。** 不必開轉發對話、執行 Receiver 或同步截圖目錄。已經在 Mac 配對的控制端金鑰屬於舊裝置。Windows 第一次使用時需要自己的登入、裝置授權和配對。

## 1. 準備與安裝

確認目標 Desktop 的對話可以使用 [use-windows-pc](../../.agents/skills/use-windows-pc/SKILL.md) 的 SFTP。建議將 [use-windows-intent](../../.agents/skills/use-windows-intent/SKILL.md) 連結到目標環境的技能目錄。確認是同一台 PC、同一位登入使用者、對應程式的 Rule v7 及 WGC 已可用。管理工具需要 Python 3.10 以上、Pillow 和 OpenSSH。以下 Bash 指令在 WindowsAgent 根目錄執行。

### 已裝舊版

先核對舊流程沒有待送、結果不明或正在回答的批次。若有舊轉發工作，先由原工作結束。從系統匣退出舊 Windows F9，確認程序已結束。其餘 WindowsAgent 模組保持原樣。

```bash
tools/windows_intent/build.sh
tools/windows_intent/pc.sh stop-legacy
tools/windows_intent/pc.sh migrate
```

- `stop-legacy` 只在本機通知閒置的舊 Receiver 安全退出，等待鎖釋放。`absent` 或 `stopped` 即可。`legacy_router_active` 或 `legacy_unconfirmed_delivery` 代表尚有工作需要先核對。舊設定、圖檔、登入與紀錄仍保留。
- `migrate` 沿用舊 PC 上已選的程式路徑及啟用狀態，配發新路由，從各個 `Rules/<程式名>/Intent/config.json` 讀取提問、標記及觀察設定。舊版自訂提問需單獨核對。它不搬移舊圖、待送項目、對話、Mac 登入或私鑰。
- 新版將資料放在 `%LOCALAPPDATA%\WindowsIntent\F9`。更新工具會核對檔案內容，保留上一版執行檔，並讓 F9 維持停止狀態。已經遷移過就用 `pc.sh update` 更新執行檔。

### 從未安裝

在 PC 前景打開已授權的應用程式。先查對應的 Rule 指南、提問和觀察設定。以下範例改成實際執行檔名稱，與上面的遷移流程擇一。

```bash
EXE=PathOfExileSteam.exe
tools/windows_intent/pc.sh check-rule --exe "$EXE"
tools/windows_intent/build.sh
tools/windows_intent/pc.sh install --exe "$EXE"
```

`install` 會用指定的擷取工具核對當下的前景、執行檔路徑和 Rule。若需私人提問，可加 `--prompt-file "$PRIVATE_PROMPT"`，此時使用預設版面並關閉後續錄影。

## 2. 由 Harness 發一個設定連結

先退出 Windows F9，讓目標 Codex Desktop 保持開啟玩家已選定的對話。確認其 UUID 後，在 Harness 執行一次。

```bash
tools/windows_intent/pc.sh connect-remote --thread "$THREAD_ID"
```

收到 `review_required` 後，Harness 把 **一個 `reviewUrl` 和到期時間** 發給玩家。正式版 `windows-intent.exe` 在指定的 PC 私人網路介面提供臨時 HTTP 頁面，最長 15 分鐘。網路內傳輸明文，只在可信局域網使用。玩家自行選擇手機、平板或電腦開啟。Windows 和 Harness 都不會代開瀏覽器。

設定頁會跳過已完成的步驟。整個流程使用相同網址。

1. **帳號登入**　按「開啟 OpenAI 登入」，在另一個分頁使用目標 Desktop 的帳號與工作區。手機授權後可能顯示無法連線。從網址列複製完整回呼網址，回到原分頁貼上，按「送回 Windows PC」。在 PC 瀏覽器完成授權會自動回呼，回到設定頁按「更新這一頁」即可。
2. **裝置授權**　核對 Remote 權限，再按頁面提示另開 OpenAI 授權，完成後同樣貼回。每次授權最長五分鐘，裝置授權可能更短，以畫面顯示的 PC 時間為準。若尚未交回就過期，在同一頁按「取得新連結」。
3. **電腦配對**　若 Windows 尚無配對主機，在 Mac Desktop 的「設定 → 連線 → 控制這台 Mac → 新增」選「電腦」。將 8 位英數配對碼輸入 PC 頁面，連字號可保留。**輸入時直接顯示文字**。Windows 會確認清單新增一台主機。若出現 `remote_pair_unconfirmed`，先查 `--remote-hosts`，不要重送配對碼。
4. **綁定對話**　選擇正確的線上 Desktop，核對對話 UUID、應用程式、提問和後續畫面權限，勾選後按「確認綁定」。已配對的主機不用再次輸入 8 位碼。Windows 會重新核對設定、主機和已載入的對話，成功才儲存。此步不會傳送提問或圖片。

看到「已連上目標對話」後可關閉頁面。Harness 應核對 `completed` 和 `enrolled`，再依第 4 節啟動。若設定頁逾時，核對狀態後重跑同一指令。已完成的登入、裝置註冊與配對會保留。

Windows 處理回呼並保管憑證。Harness 只讀取公告和結果，不開啟監聽埠，也不收取回呼網址或配對碼。OpenAI 的 `redirect_uri` 仍使用回環位址，詳見[授權限制](redirect-uri.zh-Hant.md)。

若設定頁連不上，先核對手機能否解析 PC 名稱、是否可達同一可信網路，以及本次頁面是否仍有效。跨機檢查只使用已安裝的 `%LOCALAPPDATA%\WindowsIntent\windows-intent.exe`。Windows 可按完整路徑套用[應用程式防火牆規則](https://learn.microsoft.com/en-us/windows/security/operating-system-security/network-security/windows-firewall/rules#applications-rules)。若有系統詢問，由玩家核對正式程式及私人網路。請勿放行臨時測試檔。

### 在 PC 查詢狀態

用登入中的 Windows 使用者開啟互動式 PowerShell 主控台。在同一個視窗定義以下函式。這是 GUI 執行檔，管理指令要連接原主控台並等待結束。

```powershell
$f9 = Join-Path $env:LOCALAPPDATA 'WindowsIntent\windows-intent.exe'
function Invoke-F9Management([string]$Option) {
    $process = Start-Process -FilePath $f9 -ArgumentList $Option -NoNewWindow -Wait -PassThru
    if ($process.ExitCode -ne 0) { throw "F9 command failed ($Option)" }
}
Invoke-F9Management '--remote-status'
```

`--remote-status` 只檢查本機狀態，不會發送提問。依狀態執行對應步驟，每次確認成功後才繼續。除狀態查詢外，管理指令需先退出 F9。

| 本機狀態 | 下一步 |
| --- | --- |
| `profile_missing` | 在 Harness 執行 `pc.sh setup-remote`，由玩家選擇在哪裡開啟登入頁。 |
| `login` | 在 Harness 執行 `pc.sh enroll-remote`，讓玩家審閱裝置授權。 |
| `pending` | 註冊結果待核對。執行 `Invoke-F9Management '--verify-remote-enrollment'`，使用原金鑰核對。不要重複註冊。 |
| `enrolled` | 繼續列出已配對主機。若登入授權過期，可對原帳號及工作區重做 Harness 的 `pc.sh setup-remote`。 |

裝置取得的服務端權限可能涵蓋多個對話。Windows F9 會固定一台主機及一個對話。請只使用信任的主機，不要將密碼、配對碼、回呼網址或授權資料貼到聊天、指令列或程式庫。

## 3. 單步維護與主控台

已完成整合設定的玩家可跳到第 4 節。若只需重新登入、授權、增加配對主機或切換對話，可選用以下對應指令。每次只執行需要的一項。

```bash
tools/windows_intent/pc.sh setup-remote --lan
tools/windows_intent/pc.sh enroll-remote --lan
tools/windows_intent/pc.sh pair-remote --lan
tools/windows_intent/pc.sh bind-remote --lan --thread "$THREAD_ID"
```

單獨登入和裝置授權會回報 `authorizationUrl` 與 `pasteUrl`，僅在 Windows 瀏覽器使用時可省略 `--lan`，只接收本機回呼。單獨配對及綁定各有自己的 `reviewUrl`。每次最多五分鐘。

### 在 PC 主控台操作

已在手機完成配對或綁定的步驟可跳過。

1. 在要回答問題的 Codex Desktop 開啟 Remote Control，並打開指定對話。
2. 在 Windows 執行 `Invoke-F9Management '--remote-hosts'`。若看不到該 Desktop，執行 `Invoke-F9Management '--pair-remote'`，在會顯示輸入內容的提示中輸入那台 Desktop 顯示的配對碼。若結果不明，先重查主機清單。
3. 確認選中的主機為 `online=true`，記下它的指紋和該對話的 UUID。以下第一個指令會顯示已允許的程式、問題和 `visualLog`。核對後在主控台依次輸入主機指紋、對話 UUID 與 `BIND`。後續觀察可能錄到整個主螢幕，包括切換視窗後的內容。

```powershell
Invoke-F9Management '--bind-remote'
Invoke-F9Management '--check-remote'
```

看到 `ready transport=remote mode=steer` 代表已連到指定主機且該對話已載入。此時尚未傳送 F9 訊息。若出現 `shared_target_not_loaded`，請回到該 Desktop 打開正確對話。不要另啟伺服器或切換不同對話。

## 4. 啟動與驗收

在 PC 執行 `Start-Process -FilePath $f9`。也可以改用下方的管理工具啟動一次，後者會核對兩次相隔至少十秒、來自新 PID 的心跳。兩者擇一。

```bash
tools/windows_intent/pc.sh start
tools/windows_intent/pc.sh status
```

- 前景相符時 `registration=armed`，切到其他應用程式時 `inactive` 屬正常。`remote.state=idle` 只表示本機沒有傳送工作。
- 在獲准的測試對話驗收。短按一次 F9，等待一秒。檢查對話只收到文字和 `…\WindowsIntent\F9\frames\<編號>.jpg` 路徑，並確認 Codex 透過 SFTP 取得該圖、保留原檔名且出現 `imageView`。
- 一秒內連按兩次，核對同批兩張圖、兩個游標位置和讀圖順序。等回答開始後再按一次，核對 `remote.steered=true` 且 `turnId` 沒有改變。
- 確認 OSD 有公開進度與最終結論。`osd.phase=shown` 代表已繪製。核對 `marks`、`boxes`、`arrows` 與 `referenceLabels`。位置已改變的物件可能只保留原圖標籤。
- 在系統匣暫停傳送後按 F9，確認等待批次可用長按 800 毫秒取消，再恢復傳送。長按無法收回已送到 Desktop 的內容。暫停只在該次程序有效。
- 啟用實際後續觀察需另行確認觀察範圍。讀取按鍵截圖本身不需啟動錄影。

## 中斷、換對話和更新

`remote.state=uncertain` 代表可能已送出。Windows 只讀回最近的對話項目，比對訊息 ID、完整文字雜湊和預期 turn。若無法證明送達，後續傳送會被擋住。先人工核對原對話。決定終止本機追蹤時，退出 F9，執行 `Invoke-F9Management '--retire-batch'`，手動填入完整批次編號。這不會重送或撤回原訊息。

可從系統匣退出，或用 `tools/windows_intent/pc.sh quit` 請求結束。更新前確認程序已停止。若更新失敗，先核對執行檔和輸出列出的備份，再決定是否還原。`intent.log` 在 `%LOCALAPPDATA%\WindowsIntent`。只有舊版使用外層的 `profile.json`。

換對話前先等所有批次結束或取消待送。停止 F9，重新執行 `--bind-remote` 和 `--check-remote` 後再啟動。新增程式用 `pc.sh add-exe --exe "$EXE"`，移除次要程式用 `remove-exe`，重讀提問用 `refresh-rule`。變更提問、路徑、標記上限或錄影權限都要重新核對綁定。所有程式共用一個指定對話。

[技術與驗證說明](remote.md) · [完整指令與測試](README.md)
