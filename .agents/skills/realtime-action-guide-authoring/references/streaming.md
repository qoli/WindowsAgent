# 交給 Realtime Action 串流執行器

## Windows 正式入口

只用 [Go 執行器](../../../../cmd/realtime-action/README.md) 的 Qwen4 Streaming。Python 串流入口僅供實驗，GPT-Realtime 已退役。

[`--check`](../../../../cmd/realtime-action/README.md#check-and-attach) 可離線核對任務文件、授權開關和模型資料，不連 PC 或執行推理。依[主指南](../SKILL.md#授權與送審)送審。執行前核對新擷取的前景身分、WindowsAgent 和已啟動的 Evidence pull v1 錄製。由錄製擁有者管理錄製生命週期。

- 每份指南獨立設定輸入。唯讀核實時檢查與執行都省略 `--enable-input`。啟用輸入時省略 `scope` 會開放整個可見桌面的鍵鼠操作，空物件則不授予操作。
- 使用者明訂限制時，依[輸入授權](../../../../cmd/realtime-action/README.md#explicit-input-authorization)填寫。只限定滑鼠工具時用 `scope.operations` 與 `fullScreen: true`。只有明確要求強制限制滑鼠區域時才用 `scope.region`。矩形採實體像素，顯示模式變更後不隨目標移動，也不限制鍵盤焦點。
- 前景切換撤銷舊畫面的待發操作。保留指南、已派發紀錄和剩餘預算，依新幀重新決策。任務文件不列程式、PID、路徑或 Rule 版本。

## 任務與回合

檢查與執行使用相同的任務參數，每輪使用新的 `--out` 路徑。

- 新委託用 `--task-name "整理倉庫珠寶"`。即使同名，新的委託仍獨立計算。
- 接續用 `--parent-journal "$PREVIOUS_JOURNAL_ID"`，取剛退出那輪的 `result.journalId`，不傳名稱。不要拿首輪的 `taskId` 或錄製的 `runId` 代替。等程序退出，再核對 `--check` 的 `taskName` 與 `journalTask`。
- 首輪為第 1 輪，HANDOFF 計數為 0。接續時只有上輪 `assessment.end` 為 `handoff` 才增加 HANDOFF 次數。`model_done` 後仍有工作、`halt` 後排障接續都只增加 Episode 序號。
- 關聯檢查失敗時核對前輪 ID、儲存位置、關閉狀態和終局紀錄。不要省略參數另開任務。回合關聯不延長授權或預算。

## 保留段落與換行

新寫的 `task.guide` 採用[段落式範本](worksheet.md#送審格式)。[Go 執行器](../../../../internal/realtime/decision.go)將指南全文交給每次決策。新任務另填非空的 `task.observePrompt`。JSON 解碼後保留兩欄各自的標題、換行和段落。只有省略該欄的舊任務會沿用 `task.guide` 首行。可另填 `task.stabilityPrompt`、`task.decidePrompt`、`task.locatePrompt`。這些欄位放在任務文件內，推理設定檔的 `tools` 只管理模型與推理參數。

用 `go run ./cmd/realtime-action-preview --stage <階段>` 從標準輸入讀取任務的 `task` 物件，分別預覽 `stability`、`observe`、`decide`、`locate`。預覽 Decide 時在同一物件加上 `reading`，預覽 Locate 加上 `target`，拖曳兩端分開測試。

若開局即 `HANDOFF`，先對照已展示原文、任務文件解碼後的 `task.observePrompt`、`task.guide` 與實際讀屏和決策提示，核對標題、空行與當前畫面的處理段落。再查首輪畫面、模型命令和交回原因，區分排版、辨識與決策問題。

## 每輪只輸出一條命令

每輪先由 `Stability` 按時間順序看四張未標記全圖。內部提示詞規定比較方式和輸出格式，外部提供共用 `task.guide` 全文及選填的 `task.stabilityPrompt`。`WAIT` 立即結束這輪，下一輪重新取四幀。`READY` 後各步只共用第四幀。

`Observe` 依目標、獨立提示詞全文和第四幀提出行動意圖，`Decide` 核對建議後，依畫面、完整指南、選填的 `task.decidePrompt`、目標、完成條件和歷史選一個命令。需要座標時，`Locate` 依 Decide 選擇的工具分別定位各端點，只有 `locate-vlm` 使用 `task.locatePrompt`。鍵盤、等待、完成和交回都跳過定位。詳見[命令格式](../../../../cmd/realtime-action/README.md#pointer-targets)和[鍵盤與混合輸入](keyboard.md)。

- 預設由 Decide 為每個滑鼠目標選擇 `locate-text` 或 `locate-object`。例如 `MOVE {"tool":"locate-object","object":"blue button","relation":"LEFT@1"}` 只移動游標。`CLICK` 和 `RIGHT` 可帶有序修飾鍵。定位請求回傳全圖 0–999 正規化座標，無效時不派發。
- `DRAG <來源描述> | <落點描述>` 各定位一次，再用一個動作完成左鍵按下、移動和放開。若限定區域，兩端都須在內。即使兩點重合也會執行手勢，須用新幀確認來源和落點。
- `PRESS Key_Backspace` 短按退格鍵。`CHORD Key_LeftShift Key_A` 依序按下左 Shift 和 A，再反序放開。`HOLD 500 Key_W` 按住 W 500 毫秒後放開。
- `TEXT "Hello"` 直接輸入 Unicode 文字。用單行 JSON 字串，換行和定位字元寫成 `\n` 和 `\t`。允許 1–256 個 Unicode 純量值，禁止 NUL。不可輸入祕密。命令紀錄只保留字數，指南和截圖仍可能包含原文。
- Go 固定關閉思考，每次推理的回答最多 1500 tokens。回答截斷以 `QWEN4_OUTPUT_LIMIT` 結束，不派發或自動重試。格式錯誤則丟棄回答，改看新幀。

## 雙工時序與派發結果

[執行器](../../../../docs/design/realtime-action.md#resident-inference)在每輪 Stability 前取得同一前景下四個不同序號的合格幀。推理期間串流持續更新，派發前比對畫面並記入 `guard` 和 `input.sending` 的 `changes` 欄位。像素變化不打斷推理或否決操作。使用者停止和前景身分失效仍立即生效，派發前另核對前景身分。

按可見變化決定何時繼續。取幀頻率不等於決策頻率。定時 `HOLD` 期間沒有下一輪決策，無法保證看到指定畫面就放鍵。

| 執行事件或模型決定 | 對指南與交回的意義 |
|---|---|
| `discard` | 派發前確認提案失效且未送出。決策解析前中斷只消耗時間。已解析的決策即使之後被丟棄仍計一次。剩餘預算允許時重新讀屏。 |
| `veto` | 滑鼠按鈕正被按住、明列的輸入額度耗盡或超出授權範圍。本次未送出，讓 Qwen4 重新觀察。 |
| `submission` | Windows 已受理。等待同一呼叫的終態，不能據此開始下一步。 |
| `receipt` | 命令已完成。Qwen4 從回執後才開始擷取的新幀確認效果，可用同一幀決定下一步。 |
| `WAIT` | 不派發，下一輪讀新幀。只按指南列明的證據和上限等待。 |
| `HANDOFF` | 模型主動交回，保留其最後觀察。另記執行器攔截、預算耗盡或技術故障，勿歸因於模型主動放棄。 |
| 派發後取消、回執缺失或矛盾 | 可能已有輸入。保留呼叫、派發、停止及釋放紀錄，終止本次任務，禁止重送。需要釐清可見效果時，另開獲准的唯讀觀察。 |

## 記憶與重複限制

決策保留跨程序的操作與回執，上下文不足時先省略較舊的紀錄。缺少紀錄不能證明未曾派發。模型依新畫面和歷史決定是否重試。`limits.repeat` 已停用，執行器不提供鄰近點統計或策略建議。

省略 `limits` 時沒有操作、決策或時間上限。若有額度，成功解析的決策才計次，包括等待和被否決的提案。最後一輪可以操作，回執仍無法證明達標。

## 誰確認完成

`DONE` 和 `HANDOFF` 直接結束本輪。`assessment.json` 的 `end` 分別為 `model_done` 和 `handoff`，兩者都保留 `accepted=false`，不產生 `proof`。

Astra 按[退出後核對流程](../SKILL.md#每次退出後核對原始目標並自動接續)驗收。從 [`events.jsonl` 和對應畫面](../../../../cmd/realtime-action/README.md#read-the-result)核對提案、實際派發與結果。一般操作只回覆命令，不能預期 `reading` 另有逐幀讀值。

歷史上，計算機回放曾在兩次輸入無效後仍提議第三次點擊。分開驗收錯字修正、重試依據與最終結果。見[鍵盤輸入 97](keyboard.md)及[桌布反例](desktop.md)。
