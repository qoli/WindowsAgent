---
name: use-windows-intent
description: "管理 WindowsAgent 的 windows-intent.exe。設定 F9、檢查狀態、安裝或遷移、OpenAI 登入與裝置授權、8 位電腦配對、指定對話綁定、新增或修改 EXE Rule、調整提問與畫面權限。收到實際截圖批次時用 use-windows-intent-f9。"
---

# Windows F9 設定與授權

收到 `[F9 …]` 和截圖路徑時直接用 [use-windows-intent-f9](../use-windows-intent-f9/SKILL.md) 回答。單獨畫框或箭頭用 [use-windows-osd](../use-windows-osd/SKILL.md)。本技能處理 Harness 管理工作。

## 先釐清要改哪一層

- 全部程式共用一台已配對的 Codex Desktop 和一個指定對話。程式路徑、提問、標記與後續觀察權限逐一審閱。8 位碼只用於配對電腦，確認對話另有一步。
- 從本技能實體目錄往上三層是 WindowsAgent 根目錄。以下 `"$f9"` 與該處的 `tools/windows_intent/pc.sh` 相同。目標 Desktop 要能使用新答題技能和 [use-windows-pc](../use-windows-pc/SKILL.md) 的 SFTP。跨工作區時依[安裝手冊](../../../tools/windows_intent/remote-handoff.zh-Hant.md) 檢查連結。
- 只建立、檢查本機 Rule 可離線執行。接觸 PC 前依 PC 技能解析指定主機、讀取私有規格，按使用者授權範圍執行。檢查狀態不必停機或重做授權。

```bash
f9="$HOME/.agents/skills/use-windows-intent/scripts/pc"
"$f9" status
"$f9" list-exe
```

`status` 核對心跳、註冊、佇列、Remote 與 OSD。符合前景時應為 `armed`，其他程式為 `inactive`。`list-exe` 只讀取已安裝的 F9 設定，顯示主程式、啟用、OSD、錄影權限和與本機設定的比對。`different` 也可能是私人提問，先確認意圖。`matches` 只表示這些設定一致，連線另查。

## 新增 EXE 或修改提問

以使用者指定的完整 EXE 或指定擷取工具核對過的前景為準。讀 [Rules/AGENTS.md](../../../Rules/AGENTS.md) 和該 EXE 的 `AGENTS.md`，確認工作區的標準拼寫。不要從視窗標題推測。

1. 已有 Rule v7 且缺 F9 設定，執行 `"$f9" init-rule --exe "$EXE"`。已有設定直接查閱，不覆蓋。
2. 若 PC 已有 Rule 而本機缺工作區，先取得對應的 checkout。若確實要為全新 EXE 建立工作區，依 [develop-windowsagent-rule](../develop-windowsagent-rule/SKILL.md) 使用 `"$f9" init-rule --new-workspace --exe "$EXE"`。它只建立可辨識前景的 Rule v7、指南和 F9 設定，沒有 Action。從根目錄執行 `go run ./cmd/windows-rule check "$EXE" --json`。上機另按 [deploy-windowsagent-rule](../deploy-windowsagent-rule/SKILL.md) 的範圍、計畫和驗收流程處理。
3. 編輯 `Rules/<EXE>/Intent/config.json`。`defaultPrompt` 只寫該程式的提問、目標和限制（1 至 2000 字），共用讀圖及回答規則由答題技能處理。`osd.preferredPosition` 為卡片左上角千分比，`maxTags` 允許 0 至 3 個標記。`visualLog` 預設關閉，開啟可允許後續錄影，範圍含換窗後的整個主螢幕。依使用者明確同意設定。
4. 執行 `"$f9" check-rule --exe "$EXE"`。只改 `Intent/config.json` 不需重部署 Rule v7。私人提問保存在 checkout 外，`install`、`add-exe` 或 `refresh-rule` 可加 `--prompt-file "$PRIVATE_PROMPT"`，此時採用 `[12,82]`、最多三個標記、關閉後續錄影。

## 將核准的變更套用到 PC

檢查佇列，等未完成的批次結束，再用 `"$f9" quit` 並確認程序已退出。`remote.state=uncertain` 要先核對原對話與回執，切勿重送。依情況只選下列一項。

| 目的 | 操作 |
| --- | --- |
| 首次安裝 | 從根目錄執行 `tools/windows_intent/build.sh`，再用 `"$f9" install --exe "$EXE"` |
| 舊 Receiver 遷移 | 依[手冊](../../../tools/windows_intent/remote-handoff.zh-Hant.md) 確認舊任務結束，建置後執行 `stop-legacy`、`migrate` |
| 只更新正式程式 | 建置後執行 `"$f9" update`，保留設定及原綁定 |
| 新增程式 | `"$f9" add-exe --exe "$EXE"` |
| 套用既有程式的新設定 | `"$f9" refresh-rule --exe "$EXE"`，保留路徑及啟用狀態 |
| 移除次要程式 | `"$f9" remove-exe --exe "$EXE"`，不能移除主程式 |

`install` 和 `add-exe` 會重新擷取前景，核對 EXE、實際路徑及已安裝的 Rule v7。改完用 `list-exe` 核對。變更程式或政策後須再次確認綁定。只改答題技能不需安裝或重綁。

## 登入、配對及綁定

讓 F9 維持停止，核對玩家選定的既有對話 UUID。使用正式版 `%LOCALAPPDATA%\WindowsIntent\windows-intent.exe`，在可信局域網執行 `"$f9" connect-remote --thread "$THREAD_ID"`，持續等待結果。收到 `review_required`，Harness 只把這一次的 `reviewUrl` 和到期時間傳給玩家。

- Windows 提供最長 15 分鐘的臨時 HTTP 設定頁。由玩家選擇在哪裡開啟，不自動開瀏覽器，不在 Mac 架回呼服務。若 Windows 首次詢問私人網路存取，請玩家核對正式程式與網路，不代為修改防火牆。
- 帳號登入與裝置授權各在新分頁開啟 OpenAI。手機完成後將完整回呼網址貼回原設定頁。PC 瀏覽器可自動回呼。授權連結最長五分鐘，過期在原頁更新。
- 未配對時，在目標 Desktop 的「設定 → 連線 → 控制這台電腦 → 新增 → 電腦」取 8 位英數碼。玩家直接在設定頁輸入，明文顯示，可保留連字號。已配對就跳過。不要向玩家索取回呼網址、配對碼或憑證。
- 玩家在同一頁核對主機、對話、程式、提問及畫面權限並確認綁定。核對 `completed` 與 `enrolled`。逾時後重跑同一指令接續。若配對結果不明，先查已配對主機，避免重送。

若已有其他配對主機，整合頁會直接列出清單。要加入另一台 Desktop，先用 `"$f9" pair-remote --lan` 取得配對頁，再用 `"$f9" bind-remote --lan --thread "$THREAD_ID"` 確認目的地。指定主機離線或對話未載入時，請玩家在原主機打開指定對話，不要改選其他主機。單步登入、裝置授權及復原見[手冊](../../../tools/windows_intent/remote-handoff.zh-Hant.md)。

## 驗收

```bash
"$f9" check-remote --thread "$THREAD_ID" && "$f9" start
"$f9" status
```

`check-remote` 在停止時驗證已儲存的政策、主機、已載入的對話及實際連線，不傳送提問。`start` 核對新 PID 的兩次心跳。獲准實測時，以同批編號核對單一文字、PC 原圖順序、`imageView`、回覆與 `osd.phase=shown`。讀取原圖無須錄影。
