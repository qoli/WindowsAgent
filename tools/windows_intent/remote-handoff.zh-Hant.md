# Windows F9 看圖諮詢安裝與使用手冊

在已設定的應用程式短按 F9，Windows 會保存按鍵當下的畫面和游標位置，並把提問和截圖的 PC 路徑送到你指定的 Codex Desktop 對話。Codex 依序讀圖，Windows 在畫面上顯示回答和標記。

首次設定依序完成第 1 至 4 節。若要管理程式或排查問題，可直接查看[程式設定](#新增-exe-或調整提問與畫面權限)、[單步授權](#單步授權與主控台操作)或[維護與排錯](#維護與排錯)。

## 1. 準備環境與技能

- **Windows PC**　使用已登入的 Windows x64 工作階段，確認 WindowsAgent 可透過 Windows Graphics Capture（WGC）擷取畫面。
- **Harness**　這是執行安裝與設定指令的環境。準備 WindowsAgent 工作區、專案指定的 Go 版本、Bash、Python 3.10 以上、Pillow 和 OpenSSH。以下 Bash 指令在 WindowsAgent 根目錄執行。
- **Codex Desktop**　打開要接收 F9 提問的對話，啟用遠端控制。依 [use-windows-pc](../../.agents/skills/use-windows-pc/SKILL.md) 確認 Harness 和目標對話使用同一台 PC，且對話可透過 SFTP 讀取按鍵截圖。

Harness 使用 [use-windows-intent](../../.agents/skills/use-windows-intent/SKILL.md) 管理設定。目標對話使用 [use-windows-intent-f9](../../.agents/skills/use-windows-intent-f9/SKILL.md) 讀圖、比較並產生浮窗內容。在需要使用技能的環境建立連結。

```bash
mkdir -p "$HOME/.agents/skills"
for skill in use-windows-intent use-windows-intent-f9; do
  dest="$HOME/.agents/skills/$skill"
  if [[ ! -e "$dest" && ! -L "$dest" ]]; then
    ln -s "$PWD/.agents/skills/$skill" "$dest"
  fi
  [[ "$dest" -ef "$PWD/.agents/skills/$skill" ]] || echo "請核對既有技能 $dest"
done
f9="$HOME/.agents/skills/use-windows-intent/scripts/pc"
"$f9" check-rule --help
"$HOME/.agents/skills/use-windows-intent-f9/scripts/read-frames" --help
```

有同名技能時先核對來源，避免覆寫。之後可以從其他工作區用 `"$f9"` 呼叫此處的 `tools/windows_intent/pc.sh`。只調整回答方法時直接修改答題技能，不需重新安裝 PC 程式。

## 2. 安裝 Windows F9

選擇第一個要使用 F9 的程式。核對它的 Rule 指南和 [F9 設定範例](../../Rules/PathOfExileSteam.exe/Intent/config.json)。若缺少對應的 Rule v7 或 `Intent/config.json`，先完成[準備程式設定](#準備程式設定)。

將程式切到 PC 前景，把範例中的 `EXE` 換成實際執行檔名稱。先檢查提問、標記上限和後續錄影權限。

```bash
EXE=PathOfExileSteam.exe
tools/windows_intent/pc.sh check-rule --exe "$EXE"
```

確認設定後，建置並安裝到 PC。

```bash
tools/windows_intent/build.sh &&
tools/windows_intent/pc.sh install --exe "$EXE"
```

`install` 會擷取當下的前景，核對執行檔路徑和已安裝的 Rule v7，再把 `windows-intent.exe` 安裝到 `%LOCALAPPDATA%\WindowsIntent`。若需私人提問，可在 `install` 加上 `--prompt-file "$PRIVATE_PROMPT"`。檔案放在工作區外，此選項使用預設版面並關閉後續錄影。

安裝完成時 F9 保持停止，接著設定要接收提問的對話。

## 3. 登入、配對與綁定對話

讓目標 Codex Desktop 保持開啟指定對話。將 `THREAD_ID` 設為該對話的 UUID，在可信局域網內由 Harness 執行以下指令，等待設定完成。

```bash
tools/windows_intent/pc.sh connect-remote --thread "$THREAD_ID"
```

收到 `review_required` 後，Harness 把 **一個 `reviewUrl` 和到期時間** 發給玩家。正式版 `windows-intent.exe` 在指定的 PC 私人網路介面提供臨時 HTTP 頁面，最長 15 分鐘。網路內傳輸明文，只在可信局域網使用。玩家自行選擇手機、平板或電腦開啟。Windows 和 Harness 都不會代開瀏覽器。

設定頁會跳過已完成的步驟。整個流程使用相同網址。

1. **帳號登入**　按「開啟 OpenAI 登入」，在另一個分頁使用目標 Desktop 的帳號與工作區。手機授權後可能顯示無法連線。從網址列複製完整回呼網址，回到原分頁貼上，按「送回 Windows PC」。在 PC 瀏覽器完成授權會自動回呼，回到設定頁按「更新這一頁」即可。
2. **裝置授權**　核對 Remote 權限，再按頁面提示另開 OpenAI 授權，完成後同樣貼回。每次授權最長五分鐘，裝置授權可能更短，以畫面顯示的 PC 時間為準。若尚未交回就過期，在同一頁按「取得新連結」。
3. **電腦配對**　若 Windows 尚無配對主機，在持有目標對話的 Codex Desktop 取得配對碼。以 macOS 為例，在「設定 → 連線 → 控制這台 Mac → 新增」選「電腦」。將 8 位英數配對碼輸入 PC 頁面，連字號可保留。**輸入時直接顯示文字**。Windows 會確認清單新增一台主機。若出現 `remote_pair_unconfirmed`，先查 `--remote-hosts`，不要重送配對碼。
4. **綁定對話**　選擇正確的線上 Desktop，核對對話 UUID、應用程式、提問和後續畫面權限，勾選後按「確認綁定」。已配對的主機不用再次輸入 8 位碼。Windows 會重新核對設定、主機和已載入的對話，成功才儲存。此步不會傳送提問或圖片。

看到「已連上目標對話」後可關閉頁面。Harness 應核對 `completed` 和 `enrolled`，再依第 4 節啟動。若設定頁逾時，核對狀態後重跑同一指令。已完成的登入、裝置註冊與配對會保留。

Windows 處理回呼並保管憑證。Harness 只讀取公告和結果，不開啟監聽埠，也不收取回呼網址或配對碼。OpenAI 的 `redirect_uri` 使用回環位址，詳見[授權限制](redirect-uri.zh-Hant.md)。

若設定頁連不上，先核對手機能否解析 PC 名稱、是否可達同一可信網路，以及本次頁面是否仍有效。若 Windows 詢問網路存取權，請玩家依[應用程式防火牆規則](https://learn.microsoft.com/en-us/windows/security/operating-system-security/network-security/windows-firewall/rules#applications-rules) 核對程式路徑 `%LOCALAPPDATA%\WindowsIntent\windows-intent.exe` 和私人網路。

## 4. 啟動與驗收

在 Harness 先核對儲存的對話 UUID、畫面權限與連線。`check-remote` 需要 F9 已停止，不會開啟網頁、主控台或送出提問。成功後只啟動一次，管理工具會核對兩次相隔至少十秒、來自新 PID 的心跳。

```bash
tools/windows_intent/pc.sh check-remote --thread "$THREAD_ID" &&
tools/windows_intent/pc.sh start
tools/windows_intent/pc.sh status
```

- 前景相符時 `registration=armed`，切到其他應用程式時 `inactive` 屬正常。`remote.state=idle` 只表示本機沒有傳送工作。
- 在獲准的測試對話驗收。短按一次 F9，等待一秒。檢查對話只收到一則含 `$use-windows-intent-f9` 和 `…\WindowsIntent\F9\frames\<編號>.jpg` 的文字，並確認 Codex 透過 SFTP 取得該圖、保留原檔名且出現 `imageView`。
- 一秒內連按兩次，核對同批兩張圖、兩個游標位置和讀圖順序。等回答開始後再按一次，核對 `remote.steered=true` 且 `turnId` 沒有改變。
- 確認 OSD 有公開進度與最終結論。`osd.phase=shown` 代表已繪製。核對 `marks`、`boxes`、`arrows` 與 `referenceLabels`。位置已改變的物件可能只保留原圖標籤。
- 在系統匣暫停傳送後按 F9，確認等待批次可用長按 800 毫秒取消，再恢復傳送。長按無法收回已送到 Desktop 的內容。暫停只在該次程序有效。
- 啟用實際後續觀察需另行確認觀察範圍。讀取按鍵截圖本身不需啟動錄影。

## 新增 EXE 或調整提問與畫面權限

依 [Rules 指南](../../Rules/AGENTS.md) 和應用程式指南選定工作區。把 `EXE` 設為實際執行檔名稱，包含 `.exe`。以下的 `"$f9"` 是第 1 節設定的管理工具。

### 準備程式設定

| 本機狀況 | 離線操作 |
| --- | --- |
| 已有 `Intent/config.json` | 直接編輯和檢查，無須初始化 |
| 已有 Rule v7，缺少 F9 設定 | `"$f9" init-rule --exe "$EXE"` |
| 確認要為全新的 EXE 建立工作區 | `"$f9" init-rule --new-workspace --exe "$EXE"` |

新工作區有 `rule.json`、`AGENTS.md` 和 `Intent/config.json`，只提供前景辨識，沒有 Action。用 `go run ./cmd/windows-rule check "$EXE" --json` 核對，依[單一 Rule 部署流程](../../.agents/skills/deploy-windowsagent-rule/SKILL.md) 在授權範圍內安裝並驗收。僅改 `Intent/config.json` 不影響 Rule v7 的部署版本。

在 `Rules/<EXE>/Intent/config.json` 保留 `schemaVersion=1`、`kind=codex-screen-intent`、相同的 `targetExecutable` 和 `hotkey=F9`。`defaultPrompt` 填寫 1 至 2000 字的程式專屬提問。`osd.preferredPosition` 預設 `[12,82]`，座標為 0 到 1000，`osd.maxTags` 為 0 到 3，零代表純文字。新設定的 `visualLog` 預設關閉。執行 `"$f9" check-rule --exe "$EXE"` 檢查。

首次安裝請回到[第 2 節](#2-安裝-windows-f9)。已安裝 F9 時才需要下列管理操作。

### 管理 PC 上的程式清單

執行 `"$f9" list-exe` 查已設定的程式、啟用狀態、OSD 與後續觀察權限。`workspace=matches` 表示提問及權限相符，`different` 可由私人提問造成。這項查詢不改變 PC，也不列出路徑或私人提問。

先用 `"$f9" status` 確認佇列沒有未完成的批次，再用 `"$f9" quit` 退出 F9。確認程序停止後，依目的選擇操作。

- 新增程式時，將該 EXE 放到前景，執行 `"$f9" add-exe --exe "$EXE"`。工具會重新擷取並核對已安裝的 Rule。
- 既有程式改提問或權限時，執行 `"$f9" refresh-rule --exe "$EXE"`，保留原路徑及啟用狀態。私人提問需再次指定 checkout 外的 `--prompt-file "$PRIVATE_PROMPT"`，同時套用預設版面並關閉後續錄影。
- 移除次要程式用 `"$f9" remove-exe --exe "$EXE"`。主程式無法用此指令移除。

再次執行 `"$f9" list-exe` 核對結果，再依第 3 節確認程式與畫面權限，依第 4 節啟動。所有程式共用同一個指定對話，已完成的配對可沿用。

## 單步授權與主控台操作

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

### 在 Harness 執行單一步驟

若只需重新登入、授權、增加配對主機或切換對話，可選用以下對應指令。每次只執行需要的一項。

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

看到 `ready transport=remote mode=steer` 代表已連到指定主機且該對話已載入。此時尚未傳送 F9 訊息。若出現 `shared_target_not_loaded`，請回到該 Desktop 打開正確對話。核對成功後可在主控台執行 `Start-Process -FilePath $f9` 啟動。

## 維護與排錯

### 傳送結果不明

`remote.state=uncertain` 代表可能已送出。Windows 只讀回最近的對話項目，比對訊息 ID、完整文字雜湊和預期 turn。若無法證明送達，後續傳送會被擋住。先人工核對原對話。決定終止本機追蹤時，退出 F9，執行 `Invoke-F9Management '--retire-batch'`，手動填入完整批次編號。這不會重送或撤回原訊息。

### 切換對話

先等所有批次結束或取消待送。停止 F9，依第 3 節核對並綁定新對話，再依第 4 節檢查連線與啟動。

### 更新執行檔

用 `tools/windows_intent/pc.sh status` 確認佇列已清空，從系統匣退出或執行 `tools/windows_intent/pc.sh quit`。確認程序已停止後執行以下指令。

```bash
tools/windows_intent/build.sh &&
tools/windows_intent/pc.sh update
```

`update` 只替換執行檔，保留設定與綁定。工具會核對檔案內容並列出備份檔名。成功後依第 4 節重新啟動。若更新失敗，先核對執行檔與備份。日誌位於 `%LOCALAPPDATA%\WindowsIntent\intent.log`，程式設定在 `%LOCALAPPDATA%\WindowsIntent\F9\profile.json`。

[技術與驗證說明](remote.md) · [完整指令與測試](README.md)
