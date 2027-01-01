# 三色珠寶｜畫面沒有替使用者選好布局

使用者要求「藍色一堆、紅色一堆、綠色一堆，看起來舒服」。以畫面上的顏色與相鄰關係完成，不需要物品名稱、屬性、指紋、剪貼簿或額外容器。

## 哪些決策留在 6.3 Astra

「排得好看」仍把空間規劃交給執行者。「藍上紅中綠下」仍缺邊界、填充規則和阻塞解法。若把 15 對來源和落點逐一寫死，就失去了讓 Qwen4 按新畫面選擇的空間。以下用合成資料模擬 Qwen4 的初始文字報告。Astra 據此設計布局。若數量、形狀或可用空間不同，依新報告重算。

### Observation

請 Qwen4 回報左側 12 × 12 方格。行 A 至 L 由上往下，欄 1 至 12 由左往右。以中心顏色辨認藍 B、紅 R、綠 G、空格 .，看不清保留未知。左圖是模擬報告，右圖是 Astra 的方案。只列前五欄，其餘七欄皆空。

```text
   初始    方案
A  BBB.R   BBB..
B  BBB..   BBB..
C  BB..G   BBB..
D  GGGGG   BBB..
E  B....   .....
F  G.B..   RRR..
G  RR..G   RR...
H  ..R..   .....
I  BG...   GGG..
J  RB...   GGG..
K  G....   GGG..
L  G....   GG...
```

### Goal

保留 12 藍、5 紅、11 綠。每色各成一個緊密區塊，不混色、不落單，區塊間有清晰留白，其他區域不動。若初始畫面已滿足使用者目標，不為了套用另一種美觀方案而重排。

### Plan

保留左上藍色群。三堆左對齊、每排最多三顆，從上往下成排、末排靠左。E、H 行留白。按這個設計已有 13 顆在位。先處理阻塞，之後按藍、紅、綠收攏。區內的空位等價，允許中途有洞。全程不用暫存。

| 段 | 本段來源 | 落點 | 結束或跳過條件 |
|---|---|---|---|
| 1 讓位 | 佔用藍區或紅區的綠珠 | 綠區空位 | 兩區均無綠珠 |
| 2 補藍 | 藍區外的藍珠 | 藍區空位 | 藍區填滿且無外散藍珠 |
| 3 補紅 | 紅區外的紅珠 | 紅區空位 | 紅區填滿且無外散紅珠 |
| 4 收綠 | 綠區外的綠珠 | 綠區空位 | 三堆已齊且全盤符合驗收 |

### POI

藍區為 A–D 行第 1–3 欄。紅區為 F 行第 1–3 欄和 G 行第 1–2 欄。綠區為 I–K 行第 1–3 欄和 L 行第 1–2 欄。原位正確的珠寶鎖定。視窗、縮放、頁面或方格幾何變動時舊定位失效。

### Action

Qwen4 看最新畫面辨認格色和空位，自行判斷目前階段、選一顆珠寶和一個同色區的空位，每步只在左側拖一次。不得選空來源、換位、拖到已佔用位置或挪動歸位的珠寶。達成本段才可換段。

### Verification

令 M 為仍在自己目標區外的珠寶數，起點 M = 15。每次拖動後，Qwen4 看新幀確認原格變空、落點由空變為原色，其餘格的顏色與佔用不變。這樣就能證明各色總數不變且 M 減 1，無須每步重算布局。動畫或邊線變化不算進度。換段不計搬移。最後由 Qwen4 重看全盤，確認數量、分堆、留白與保留區。

### Recovery

提案尚未送出且畫面過期，丟棄並重看。若游標或動畫暫時妨礙判讀，Qwen4 最多等待兩張新幀。已派發的搬移未生效或結果仍不確定時交回，不自動重試。這個方案未授權任何後退動作。

### Handoff

有來源卻無空位、未知格影響選擇、顏色或總數異常、其他格被改動、固定觀察預算用盡，停止並回報。保留 Qwen4 的文字觀察、當段、提案、派發狀態與最後確認的進度。區分模型主動交回和執行器攔截。

## 發布前的反例

- 假設上一步移動紅珠。請 Qwen4 分別說明來源和落點現在是空、何色或看不清，再核對移動結果。「空、紅」只符合兩格的預期。「紅、紅」有正確落點但來源未清，「空、空」缺少落點，「空、綠」顏色不符，「紅、空」未見生效。把上一步改為移動藍珠，原本的「空、紅」也不能通過。這些是測試情境，實際操作需靠 Qwen4 取得上一步紀錄和新幀。
- 即使兩格符合預期，若只能看見這兩格，其他格是否保持原樣仍未知。只在其餘條件也獲 Qwen4 確認後才記進度。只驗證一步的測試不能用來宣告全盤完成。
- 把 E1 的藍珠移到 E4，再移回 E1。兩次滑鼠操作均可成功，但 M 仍為 15，第一次就應被排除。第二段從 E1 移到 C3 則能讓 M 減 1。
- 即使 M 下降，後續仍可能被堵住。第一段有 4 顆擋位、5 個綠區空位。若先移 D4 和 D5 兩顆沒有擋位的綠珠，只剩 3 個空位，無法在換段前移走 4 顆擋位綠珠。因此 Astra 指定第一段先搬擋位者。
- D1 → I3 和 F1 → K2 都能減少一顆擋位綠珠，也都保留後續空間。讓 Qwen4 看當幀選。第一步後仍有 3 個來源和 4 個空位。Astra 不必指定哪一對先做。
- 第一段完成後藍、紅兩區各有 4、3 個空位。移走散落在綠區的藍、紅珠後，最後 4 顆綠珠都有空位。因此每段能按當下畫面自由配對。

## 短指令範例

以下是**離線設計示例**。通用串流已支援單次左鍵拖曳，模型輸出格式為 `DRAG <來源描述> | <落點描述>`（須能從畫面辨認格位）。本例還假設能比對前後整盤格位和精確等待次數，發布前須核實這些資訊是否可見。Astra 只寫固定的四段規則，不提供當前階段、來源清單或空位答案，也不為此建立方格控制器。

```text
Read the left 12x12 grid. Rows A-L top to bottom, columns 1-12 left to right. Identify colors, empty cells and occlusions.
Keep 12 blue, 5 red and 11 green jewels in three separate compact piles with blank space between them. Only move jewels in the left grid.
After a drag, first verify the source emptied, the destination gained that color and all other cells kept their contents. If obscured, WAIT up to two frames. If unresolved, unchanged or unexpected, HANDOFF. Never repeat a drag.
If the goal is already met, verify the whole grid, counts, spacing and untouched areas, then DONE without rearranging.
Use blue A-D columns 1-3, red F1-F3 and G1-G2, green I-K columns 1-3 and L1-L2.
First clear greens blocking blue or red zones. Then gather blue, red, green in that order. Skip completed stages. Keep every correctly placed jewel.
Choose one misplaced jewel in the first unfinished stage and an empty cell in its own zone. Use DRAG with a description of the source jewel and a description of the empty cell separated by |. If a tooltip hides a cell, MOVE to a clear margin and check again. No swaps. If blocked or uncertain, HANDOFF.
```

第一次有 4 × 5 種合法配對。若模型選 D1 到 I3，下一次就檢查 D1 是否空、I3 是否綠。兩處均符合，整盤只有這兩格改變，M 就從 15 降到 14。若仍見 D1 有綠珠且 I3 為空，保留「已派發、未見生效、M 仍為 15」交回，不接著重拖。

**先前枚舉只驗證布局策略。** 此合成起點可達的 786 個「階段、盤面」組合中，3,690 種合法搬移都讓 M 減 1，每條合法路徑都以 15 次搬移達標。這項檢查假設辨色和搬移符合預期，無法證明 Qwen4 已能讀準整盤或確認每步結果。換盤面要重新檢查容量和阻塞。
