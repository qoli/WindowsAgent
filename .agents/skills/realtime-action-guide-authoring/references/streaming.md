# 交給 Realtime Action 串流執行器

此頁對應 WindowsAgent 的 [Go 執行器](../../../../cmd/realtime-action/README.md)。Astra 在串流前查看起點並交付固定指南，退出後再查看現況、核對任務。先核對既有介面能否承載指南，不得為本次任務撰寫或改裝 `Surface`、`permit`、決策迴圈或驗收器，也不得切換到逐步下令的入口。

## Windows 正式入口

Realtime Action 唯一現行路徑為 Qwen4 Streaming。原版 GPT-Realtime 入口
`python -m tools.realtime_action` 已退役，僅保留探索紀錄。若串流缺少必要能力，
明確交回，不切換至原版。

正式入口為 `cmd/realtime-action`。[Python 串流 CLI](../../../../tools/realtime_action/streaming/README.md) 僅供實驗。離線編寫可用假設情境。Harness 可用 [`--check`](../../../../cmd/realtime-action/README.md#check-and-attach) 核對完整任務文件、授權開關和本機模型資料，不連 PC 或啟動推理。這一步無法驗證焦點、按鍵效果或策略可行性。依[送審格式](worksheet.md#送審格式)展示首份指南，等使用者明確同意後才啟動首次實機任務，唯讀亦同。每輪退出後按[自動接續流程](../SKILL.md#每次退出後核對原始目標並自動接續)核對原始 Goal。為完成原始 Goal 編寫的所有接續指南，包含唯讀核實，均先展示全文，隨即遞送，無須再次授權。編寫前依[起點調查](../SKILL.md#編寫前先看起點)查看已授權的當前畫面。執行前另核對新擷取的前景身分、WindowsAgent 和已啟動的 Evidence pull v1 錄製。錄製擁有者管理錄製生命週期。

交付固定的 `task.goal`、`task.guide` 與獨立的 `task.condition`。驗收條件要能單獨成立，不引述執行模型的答案。唯讀任務不加 `--enable-input`。首份指南經同意後，Harness 在檢查和執行互動任務時使用 `--enable-input`。省略 `scope` 代表可在整個可見桌面使用現有鍵鼠操作，Qwen4 依指南自選按鍵、組合及目標。預設只交付 `task`。不得自行設定 `scope.operations`、`scope.keyboard`、`scope.modifiedClicks` 或任務額度。若使用者明確只授權特定滑鼠工具，使用 `scope.operations` 與 `"fullScreen": true`，不額外開放其他工具。除非使用者明確要求執行器強制限定滑鼠區域，否則不填 `scope.region`，也不從畫面或指南推算矩形。明列的範圍仍生效，空物件不授予任何操作。省略 `limits` 時沒有任務級次數或時間上限，模型可能持續等待，直到完成、交回、取消或發生故障。

Qwen4 持續看主螢幕可見畫面，任務文件不列程式、PID、路徑或 Rule 版本。前景切換只撤銷舊畫面的待發操作，保留指南、已派發紀錄和剩餘預算，依新幀重新決策。若目標視窗可能被遮住，指南應交代如何從可見線索找回視窗，並列入需要的操作。每次派發仍核對當前前景身分。若指定像素區域，顯示模式變更後仍按相同的實體座標計算，並受當前畫面邊界約束。

推理開始前換用最新全圖。首個 token 產生前，全圖或局部變化達到偵測門檻時可中斷 PP，並用新幀重新決策。開始生成後不再用像素差取消回答。前景失效和使用者中止仍立即生效。幀號增加本身不觸發中斷。替換畫面或中斷 PP 時若尚未產生命令，不改寫上次回饋。已解析但因唯讀或明訂授權無法送出的命令，下一輪會看到未送出的紀錄和原因。`scope.region` 只管明訂的輸入範圍，`scope.motionRegion` 只影響診斷，兩者都不能遮蔽新畫面或改變中斷條件。

工具說明只描述實際可用的命令、參數和格式，操作策略由指南與 Qwen4 決定。`TEXT` 使用單行 JSON 字串，換行和定位字元可用 `\n` 和 `\t` 傳入。Windows 接受 1–256 個 Unicode 純量值，不接受 NUL。

操作授權跟隨可見螢幕，跨程式共用。滑鼠矩形無法約束鍵盤焦點。參考[鍵盤與混合輸入](keyboard.md)核對實體鍵、重映射、焦點與糾錯。依物件身分保護或限制某項語意操作只做一次，仍須先核對能力缺口。本輪依既定操作範圍執行。接續時只沿用使用者明訂的限制，展示全文後直接遞送。

## 保留段落與換行

新寫的 `task.guide` 採用[段落式範本](worksheet.md#送審格式)。[Go 執行器](../../../../internal/realtime/decision.go)將指南全文交給每次決策。換行只用於排版，JSON 解碼後須保留標題和段落。

若開局即 `HANDOFF`，先對照已展示原文、任務文件解碼後的 `task.guide` 和實際決策提示，核對標題、空行與當前畫面的處理段落。再查首輪畫面、模型命令和交回原因，區分排版、辨識與決策問題。

1. **直接決策。** Qwen4 根據當幀畫面、任務目標、完整指南與可用執行歷史選擇下一步。沒有強制的 `READ` 請求。
2. **核對進度。** 有操作回執時，從畫面確認效果。達標就停，否則依現況選一步。
3. **同一次決策給出座標。** 指南描述可見目標，不預填座標。Qwen4 依最新全圖自行選點，直接回覆帶有全圖 0–999 正規化座標 `AT x,y` 的命令。只有描述或座標無效時，丟棄提案，不派發輸入，也不追加定位推理。

每輪只有 `DECIDE`。`GRID`、`CELL`、`ZOOM`、`NEXT`、`DETAIL` 已停用，執行器不插入 `LOCATE`、`REFINE`、`BASELINE`、`INSPECT` 或 `PROOF`。見[執行器語法](../../../../cmd/realtime-action/README.md#pointer-targets)。

`MOVE AT x,y` 只移動游標，不會點擊或搬移物件。若浮窗遮擋，描述可辨認的中性位置並在新幀確認。明確限制操作時須另列 `MOVE`。

單次左鍵拖曳用 `DRAG AT x1,y1 | AT x2,y2`。來源和落點在同一次決策給出。兩端落在同一像素時仍按原手勢按下、保持並放開，不能據此推斷物品已移動。一次派發包含按下、移動和放開。限定操作種類時列入 `DRAG`。若使用者另有明訂的矩形限制，兩端都須在該矩形內。下一幀核對兩端的預期變化，回執只證明輸入已送達。

**核對每個階段。** 在相應段落寫明對象、可見特徵、操作範圍和判斷依據。

一行一個命令的要求只適用於 Qwen4 每次決策的輸出。滑鼠可用 `CLICK AT x,y`、`RIGHT AT x,y`、`CLICK Key_LeftShift AT x,y` 或 `RIGHT Key_LeftControl+Key_LeftShift AT x,y`。鍵盤可用 `PRESS Key_Backspace`、`CHORD Key_LeftShift Key_A`、`HOLD 500 Key_W` 或 `TEXT "Hello"`。停止或等待可用 `WAIT`、`DONE`、`HANDOFF`。按[授權文件](../../../../cmd/realtime-action/README.md#explicit-input-authorization)核對實際可用命令。每次決策使用模型剩餘的上下文，不另設生成預算。若上下文耗盡，執行器回報 `QWEN4_OUTPUT_LIMIT` 並結束，不派發殘缺指令或自動重試。格式錯誤仍丟棄回答，改看新幀。

`TEXT` 的參數須為 JSON 雙引號字串，不能含控制字元或換行。實體鍵和 Unicode 文字不會互相替代。禁止輸入祕密。歷史及命令紀錄只保留文字字數，指南、讀值和截圖仍可能包含原文。

## 雙工時序與派發結果

[串流執行器](../../../../docs/design/realtime-action.md#resident-inference)在推理和輸入期間持續取幀。每次推理前取最新幀。相關區域變動可中斷 PP，撤銷舊答案，保留指南和已送達歷史。決策完成後，派發輸入前核對新幀的前景身分。畫面像素變化本身不否決操作或交回，Qwen4 從操作後的新幀確認效果並自行糾錯。提示詞與歷史只使用全圖 0–999 的 AT 座標。明訂區域也用同一尺度表達，原生像素保留於執行紀錄。歷史座標只用來核對結果，過往格表不能當作現況。鍵盤沒有定位點，同一程式內焦點轉移仍可能誤送。幀差無法證明任務進展。

因此要寫「看到什麼才繼續」，避免「過三幀就按鍵」。拉取 fps 無法推算決策頻率。長按期間也不會有下一輪決策。若任務要求看見某畫面就立刻放鍵，定時 `HOLD` 無法保證。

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

Harness 的跨輪底稿與模型在本輪看到的歷史分開處理。不要把先前 episode 的日誌、進度報告或快照讀值拼接進提示。接續時依[歷史資訊取捨](../SKILL.md#歷史資訊取捨)提煉仍影響操作的規則。

- 決策保留跨程序的操作與回執，超過上下文容量時先省略較舊的紀錄。
- 模型依指南、操作紀錄、回執和新畫面決定是否重試。執行器不注入重複次數、鄰近點統計或改變策略的建議。命令格式錯誤或畫面失效時只回報原因與派發狀態。舊的 `limits.repeat` 已無作用。未決的派發不會自動重送。
- 僅依使用者明訂要求設定操作次數、決策次數、時限或幀齡。成功解析的決策才計次。最後一輪可以操作，但操作回執無法證明目標已達成。

## 誰確認完成

Qwen4 看見全部完成條件才提議 `DONE`，若要求經歷特定流程，起點符合終局外觀仍不能宣告成功。`model_done` 只記錄模型聲明。分開核對 `events.jsonl` 內 `turn` 的 `reading` 和 `branches`，注意文字命令會隱去內容。讀值正確仍可能誤選動作、過早交回或多點一次。保留矛盾的原答，不改寫 Qwen4 的判定。唯讀必須由 Harness 禁止輸入。

每輪主提示都包含 `task.condition`。收到 `DONE` 或 `HANDOFF` 就直接退出，不額外取幀或推理。退出後由 Astra 查看現況。查看 `assessment.json` 的 `end`，區分 `model_done` 和 `handoff`。這兩種正常退出都保留 `accepted=false`，不產生 `proof`。

**退出後由 Harness 核對原始 Goal。** 在查看授權內重新擷取當前畫面，按[同尺寸看圖流程](../SKILL.md#用-qwen4-的輸入尺寸看圖)以本輪 `manifest.json` 產生並查看預覽，將現況與過程證據一起對照原始要求。例如重啟任務中，零輸入就得到 `DONE`，仍須處理未完成的重啟。若退出後已在目標倉庫頁，接續指南直接從本頁整理開始。

## 歷史反例｜計算機顯示 64

以下保留退回的滑鼠草案，供檢查重試耗盡時的行為。已通過的鍵盤回放及 Windows 混合輸入案例見[輸入 97](keyboard.md)。

在隔離的計算機測試頁上，6.3 Astra 選定「保留正確前綴、先刪掉錯誤尾碼」的策略。Qwen4 依每幀讀值決定目前缺的是哪個數字，或是否需要刪除。看見錯字就能在預算內自行修正，不必每次找 Astra。兩次輸入都沒生效則交回。本例僅適用於可逆的數字編輯。使用前確認既有介面能限制操作範圍並提供終局新幀給 Qwen4。

```text
Read the entire number in the calculator display. Digits only. Say UNKNOWN if unclear.
Goal: display 64. Only use digit buttons and Backspace in this calculator.
If missing or unclear, HANDOFF. If exactly 64, DONE.
After an input with unchanged display, WAIT once. If still unchanged, retry once. If both attempts failed, HANDOFF.
A lone 0 means empty. CLICK the first missing digit only on a correct prefix of 64. For any wrong or extra digit, CLICK Backspace once and read again. Never append to a wrong prefix.
```

以「刪掉錯誤尾碼的次數＋補齊剩餘數字的次數」衡量進度。單獨的 0 當空白。每個正確生效的編輯會讓這個數值減 1。Qwen4 在決策時核對新幀，檢查完整數字等於 64。

| 新讀值 | 無待確認輸入時的選擇 | 剩餘編輯次數 |
|---|---|---|
| 0 | 點 6 | 2 |
| 6 | 點 4 | 1 |
| 4 | 按 Backspace，不能接著點 6 | 3 |
| 46 | 按 Backspace | 4 |
| 640 | 按 Backspace | 1 |
| 64 | 完成 | 0 |

**審查結論為退回修改。** 上表是驗收預期。先前版本曾在顯示 4 時點 6，之後自行刪掉 46 再輸入 64。這版在同一畫面選對了退格。把目標改成 97，在兩次輸入都未生效的歷史下，模型卻仍提議第三次點擊。須分開記錄「局部修正」「重試耗盡時是否交回」及「最終達標」。不能因一個舊錯誤消失就判斷新版可發布。

[桌布範例](desktop.md) 展示無法保證重試限制時如何退回草案。[珠寶範例](jewels.md) 需要額外的方格與搬移能力，不能直接貼入這個串流入口。
