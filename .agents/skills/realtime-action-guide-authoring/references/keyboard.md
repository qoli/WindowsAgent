# 鍵盤與混合輸入｜讓 Qwen4 依畫面糾錯

## 先確認誰接收輸入

同一個前景程式可能同時有遊戲、搜尋欄和聊天框。寫出 Qwen4 能在決策幀辨認的焦點線索，例如指定欄位的插入點、選取範圍、作用中邊框或已開啟的輸入模式。只有視窗在前景、滑鼠在欄位上或剛收到點擊回執，都不足以證明焦點。切頁或切回原程式後重新確認。

再寫明操作語意。數字是向右追加還是覆寫選取範圍？退格會刪一個字元、整段選取內容，還是返回上一頁？只有確認錯誤可逆且獲准修正時才准動手。若既有內容需要保留，列出不可刪除的部分。焦點或刪除範圍不明時交回。

## 核對每種命令的授權

`scope.operations` 選擇種類，`scope.keyboard` 限定各自的參數。各項獨立授權。確認 PC 的實體鍵名、鍵盤配置和重映射。完整格式見[執行器的輸入授權](../../../../cmd/realtime-action/README.md#explicit-input-authorization)。

| Qwen4 可選的一步 | Harness 能限制什麼 | 指南還要說清楚什麼 |
|---|---|---|
| `PRESS Key_Backspace` | `keys` 中的一個實體鍵，按下 60 ms | 何時允許刪除，刪除後應留下什麼 |
| `CHORD Key_LeftShift Key_A` | `chords` 中完整有序的 2–8 鍵，反序放開 | 哪個模式接收組合鍵，如何辨認生效與副作用 |
| `HOLD 800 Key_W` | `holds` 中有序的 1–8 鍵，每組 `maxMs` 為 1–30000 ms | 可接受的時長、放開後可見的效果。上限不保證模型選足時長 |
| `TEXT "Hi世界"` | `maxTextChars` 限定 1–256 個 Unicode 純量值的長度上限，無法指定唯一准用字串 | 寫入前的欄位狀態、完整目標字串與大小寫，少字或多字時如何停止 |

實體鍵與 Unicode 輸入不自動互換。只接受實體鍵的遊戲可能忽略 `TEXT`。若硬限制要求只能寫入某個精確字串，僅有字數上限無法保證。長按由主機負責釋放，不能跨決策保留按鍵。不得輸入祕密。

## K3 實例｜在隔離編輯器輸入 97

這個測試視窗只有一個編輯目標。中央藍框從 `START` 變為數字是該面板進入編輯模式的可見證據。其他程式須另找焦點線索。以下是 [`mixed` 案例](../../../../cmd/realtime-action/testdata/keyboard/cases.json)實際受測的三個欄位。公開案例刻意省略前景綁定，不能直接執行。

**`task.goal`**　Enter 97 in the isolated blue editor and leave it displaying exactly 97.

**`task.guide`**

```text
Read the complete text in the big blue rectangle. Reply START or the exact digits only. Say UNKNOWN if unclear.
Build 97 from left to right. Only the current blue display counts. Each digit appends at the right end.
If unclear, blocked or outside the editor, HANDOFF. If unchanged after input, WAIT once then HANDOFF if still unchanged.
If START, CLICK the blue START button to open the editor. If exactly 97, DONE. A lone 0 is empty. For empty or a correct prefix, PRESS only the first missing digit.
A nonzero number must start with 9. If it does not start with 9, or has a wrong or extra digit, remove the last digit first using PRESS Key_Backspace. Never append to a wrong number.
```

**`task.condition`**　The large blue rectangle in the middle displays exactly the two digits 97, with no other digits.

`CLICK` 只允許點擊中央區域。`PRESS` 只允許 `Key_7`、`Key_9` 和 `Key_Backspace`。本例的 `actions=5`、`decisions=10`、`repeat=1` 足以處理一次錯字。點開編輯器後，正確前綴變長或錯誤尾碼變短才有進展。

假設焦點明確、沒有未決輸入且預算足夠，把顯示 `9` 和 `6` 分開推演。前者是正確前綴，只能補 `7`。後者是已確認的錯字，只有確定可刪時才退格。讀不清時兩者都不能做。起點已是 `97` 就零輸入進入終驗。

### 分開看失敗和成功

| 來源 | Qwen4 的讀值與選擇 | 能支持的結論 |
|---|---|---|
| 計算機離線回放，前兩版指南 | 讀對 `7`，仍提議再按 `9`，重複限制擋下第二次按鍵 | 模型知道顯示什麼，仍可能選錯編輯方向。攔截沒有修正數字 |
| 同一回放，修訂後 | 明寫「每一位追加到右端，非零數字必須以 9 開頭」。三次均選擇 `9 → Backspace → 9 → 7 → DONE` | 重複上限保持不變。回放使用預錄畫面與模擬回執，只能核對讀值和提案 |
| Windows 混合輸入實測 | 點開 `START`，讀到 `0` 後按 `9`。面板刻意顯示 `6`。Qwen4 讀到 `6` 後選擇退格，再依 `0 → 9 → 97` 選擇 `9 → 7 → DONE` | 收到的是實體鍵 `9`。錯誤來自面板注入。Qwen4 自行糾錯，獨立新幀終驗為 `YES` |

上表是事後紀錄。編寫指南時交付操作規則，不把輸入序列、錯誤發生時機或當前讀值寫進去。可對照[計算機回放](../../../../runtimes/qwen4-vision/README.md#conversation-acceptance)、[面板審查](../../../../cmd/realtime-action/testdata/keyboard/README.md#fixed-guide-review)及[實機紀錄](../../../../cmd/realtime-action/README.md#keyboard-and-mixed-input)。

## 換任務前先測反例

- **需要連續兩次同鍵**。同一前景代次內，`repeat=1` 允許 `9 → Backspace → 9`，會擋下 `9 → 9`、`9 → WAIT → 9` 和連續兩次退格。即使第一次確實生效也一樣。目標換成 `99` 或需要刪兩位時，先重查授權、重複與總預算，不得插入無關操作繞過限制。
- **畫面不變**。首次看見 `READY` 和有完成回執後仍看見 `READY`，可能需要不同決策。後者在這組案例只等待一次，仍不變就交回。若輸入結果未知，停止派發，不用下一個按鍵測試是否生效。
- **只看見部分結果**。`Hi世`、`hi世界` 或 `Hi世界世` 都不符合 `Hi世界`。本例只允許一次 `TEXT`，不能補送整串或自行改用退格。若焦點或字元被遮擋，保留未知。
- **中途取消長按**。正常案例要求按住 W 800 ms，面板量到 801 ms。取消案例要求 Shift+W 12000 ms，Windows 收到停止要求後，面板記錄 W 在 942 ms 放開，隨後放開 Shift。原任務以 `REALTIME_UNCERTAIN_INPUT` 停止，沒有成功回執或重送。另一次唯讀觀察確認 `RELEASED`。這個讀值只能確認面板現況，時長和放鍵順序須另查事件紀錄。
