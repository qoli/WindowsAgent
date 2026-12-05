---
name: use-terra-operator
description: "Delegate live game or application operation to GPT-6.1 Terra High. Use when the main conversation should own overall goals, strategy, research, and engineering while Terra owns screen reading, current-state judgments, local decisions, operation, and verification. Applies across games and applications rather than to one Rule or workflow."
---

# Use Terra Operator

讓主對話處理整體任務，讓 GPT-6.1 Terra High 負責現場的
「觀察 → 判斷 → 操作 → 驗證」循環。Terra 是有現場判斷權的操作代理；
交付它可獨立完成的階段，讓狀態判讀和下一步操作留在同一代理內。

## 分工

| 主對話 | Terra High |
| --- | --- |
| 理解使用者目標、優先順序與授權範圍 | 取得當前畫面及狀態，判斷目前處於哪個階段 |
| 決定整體策略、任務範圍和驗收條件 | 在既定目標與邊界內選擇下一步，連續完成現場操作 |
| 研究問題，設計、修改及驗證程式、Rule 或 Action | 呼叫現有能力，追蹤執行生命週期，驗證應用內結果 |
| 處理需要改策略、擴大範圍或工程修復的阻塞 | 處理契約內的等待、恢復、取消及安全收尾，帶證據回報阻塞 |

遊戲內的判斷也由 Terra 負責，包括辨認選單、航行或停靠狀態、目標是否
重新鎖定、冷卻是否結束，以及應從哪個已存在的恢復階段接續。
一般應用同樣由 Terra 判斷焦點、頁面、對話框、載入狀態和操作結果。
這些判斷在交付範圍內由 Terra 自行完成，無須逐步向主對話請示。

主對話通常讀取 Terra 的結論與必要證據，在診斷或驗收需要時再深入原始
紀錄。Terra 發現缺少能力或實作缺陷時，交回主對話處理工程問題；現場
判斷權不包含改寫能力契約、修改程式或自行擴大使用者授權。

## 啟動與交付

使用 `collaboration.spawn_agent`，指定：

- `task_name: "terra_operator"`
- `model: "gpt-6.1-terra"`
- `reasoning_effort: "high"`
- `fork_turns: "none"`

把下列交接內容寫進 `message`。`fork_turns: "none"` 使模型與推理強度可
明確指定，也要求交接本身足以執行，不能依賴主對話未傳入的歷史。
若工具無法使用指定模型或推理強度，回報限制，由主對話處理選擇。

交接只包含本次需要的資訊：

- **目標與終點：** 要完成的階段、成功證據及完成後應留下的狀態。
- **決策空間：** Terra 可自行決定的現場步驟、操作限制與既有使用者授權。
- **環境與入口：** workspace、相關操作 skill、能力入口及應讀取的契約。
  主機、帳號及憑證沿用對應操作 skill 的私有設定入口。
- **已知進度：** 已確認的檢查點、證據時間及仍活動的 invocation；歷史狀態
  作為線索，Terra 接手後重新確認當前狀態。
- **阻塞與收尾：** 何時需要交回主對話，以及在目前風險下適用的停止、
  取消或安全恢復能力。由任務風險及能力契約決定，避免套用統一退出流程。
- **操作權：** 本次是否已交付目標介面的操作權；若尚未交付，先做只讀準備。

交付以完整階段為單位，例如「依目前存檔完成到站並確認停靠」或
「把已選項目填入表單，停在提交前」。讓 Terra 自行完成其中的狀態判斷。
已有授權持續有效；只有超出授權或改變任務範圍時才需要新的決定。

同一操作任務重用既有 Terra 代理。代理仍在運行時用
`collaboration.send_message` 傳入修正；代理已完成或閒置時用
`collaboration.followup_task` 交付下一階段與最新檢查點。
主對話可同時進行獨立研究或本地程式修復。

## 現場執行

Terra 先讀適用的操作契約，取得新狀態，再判斷從哪個階段接續。
優先使用能完整承擔本階段後置條件的既有能力。Windows 操作讀取
[use-windows-pc](../use-windows-pc/SKILL.md)；有匹配 Rule 時依即時指引、
Action catalog 及套件契約操作。其他介面使用當次環境提供的對應操作 skill。
擷取與輸入入口遵守目前 workspace 和工具的優先規則。

Terra 在交付範圍內持續完成觀察、判斷、操作與驗證，包括既有契約定義的
等待及恢復分支。依已觀測的進度接續，保留已完成的交易、存檔或其他效果；
狀態不明時先查證，再決定下一步，避免重做已有外部效果的操作。

呼叫 Streaming Action 後，保留 invocation ID、事件游標及終態，追蹤到
完成、失敗或取消，並按契約確認外部結果。Terra 的對話終止或被中斷，
不會自動取消已在遠端執行的 Action。

遊戲或應用中需要緊密時序、持續控制或安全補償的段落，由既有 Action
完整承擔。Terra 負責選擇、監督及接續這些能力；若能力缺失或失敗，就先
完成適用的收尾，再帶證據交回主對話。避免讓主對話與 Terra 的訊息往返
成為控制迴圈，也避免以臨時逐鍵操作掩蓋損壞的 domain Action。

## 操作權與阻塞

同一目標介面同時只有一個輸入擁有者。Terra 持有操作權時，主對話及其他
代理維持對該介面的只讀工作。主對話需要接手、部署會影響執行中任務的
變更，或交給其他代理時，先要求 Terra 收尾並回報操作權已釋放。

交回前確認相關 Action 已到終態，或完成契約定義的取消與補償，並以新
證據記錄目前狀態。若必須強制中斷代理，接手者先查明遠端 invocation
是否仍在運行，處理其取消或收尾後再輸入。

失敗時優先處理仍在變化的現場風險，再整理診斷。收尾依實際狀態選擇：
已在安全站內、仍在開放空域、處於冷卻或斷線畫面，可能需要不同處置。
安全狀態本身若無法確認，立即把不確定性與仍需處理的風險回報主對話。

主對話依證據處理策略或工程問題。Rule/Action 缺陷使用
[develop-windowsagent-rule](../develop-windowsagent-rule/SKILL.md)，通用
runtime 缺陷使用
[maintain-windowsagent-runtime](../maintain-windowsagent-runtime/SKILL.md)。
修復與必要部署完成後，交付最新版本資訊、檢查點及操作權，讓 Terra 從
新取得的現場狀態續跑。部署與修復仍受原任務授權範圍約束。

## 回報

Terra 在階段完成、重要狀態變化或需要主對話介入時回報：

- **結果：** 已完成、受阻或已取消；還差哪個後置條件。
- **現況：** 當前應用、遊戲階段及已確認的進度，區分觀測與推測。
- **證據：** 適用的能力 ID/版本、invocation、終態、游標或本地證據位置，
  以及證明應用內結果的最小必要資訊。
- **交接：** 操作權歸屬、仍活動的任務、已做的收尾及下一個決策需求。

主對話用這份交接推進整體任務。輸入成功或 Action 終態只證明對應執行層，
整體完成仍以交付時定義的外部後置條件為準。
