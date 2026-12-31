# 私人進度

主線自己維護，不要求玩家填表。新遊戲無須預先建檔或填入人選。長任務在首次交棒前記下目標，待確認的操作要在可能失去現場前留下可追查的識別。已有專屬角色檔、任務清單或執行回執時，只存摘要和查找線索。不要複製帳號、憑證、原始畫面、存檔或日誌。玩家要求不落盤就留在當前對話。

用 Python 3 標準庫執行 [checkpoint.py](../scripts/checkpoint.py)。指令從本 Skill 目錄執行。資料只存在本機 `~/.local/state/game-companion/progress.sqlite3`。由環境提供的 `CODEX_THREAD_ID` 隔離對話，勿改寫。主線為不同遊戲、存檔和獨立目標各取一個簡短的英文代號，可含小寫字母、數字、連字號和底線。切換遊戲不覆蓋舊進度。

## 接續

```sh
python3 scripts/checkpoint.py list
python3 scripts/checkpoint.py read voyage
```

`list` 只列本對話未完目標，`--all` 含已結束項目。已知代號時直接讀取。不存在的代號回傳 `rev: 0`。先核對玩家原話、最新意圖、遊戲及存檔，再處理未確認效果。接著看已確認的結果能否先回答玩家，以及還缺什麼。暫停的工作等玩家恢復。新對話只在玩家指定來源時，透過獲准的歷史查閱方式重建需要的進度。

## 寫入

以下為虛構的兩次寫入。只更新有變化的欄位。每次 `--rev` 用剛讀取或成功儲存回傳的版本，從標準輸入給 JSON。輸入使用安全序列化或帶引號的 heredoc，不將玩家文字當成 shell。

```sh
python3 scripts/checkpoint.py save voyage --rev 0 <<'JSON'
{"goal":"比較三站庫存並建議補給順序","done_when":"三站庫存均已核實並給出建議","constraints":"只讀，不下單","authorization":"玩家同意查詢並補齊本次三站庫存","next":"查詢三站"}
JSON

python3 scripts/checkpoint.py save voyage --rev 1 <<'JSON'
{"confirmed":"甲站 8 箱、丙站 3 箱，已建議兩站中先補丙站","gaps":"乙站讀取失敗，數量未知","work":"開發線修復乙站讀取","control":"玩家","next":"核對資料仍有效，只補乙站，再比較三站"}
JSON
```

- 欄位都是短字串。保留 `goal`、`done_when` 與適用的 `constraints`，玩家修改這些要求時才加 `--amend`，不必再問一次。`decisions` 記選擇及理由。改一欄會取代該欄全文。
- `authorization` 摘記玩家實際允許的範圍、依據、停止條件及已用次數。`control` 只記當時誰在操作。依[授權與操作權](handoff.md#授權與操作權)核對最新指示，紀錄本身不能授權接管、部署或發訊。
- `confirmed` 記累計成果、證據位置和已給玩家的建議。`gaps` 只記原目標仍缺的必要結果。修好工具後仍保留缺口，實際補齊才移除。別把不影響目標的可選資訊列入。
- `checks` 只記完成前仍需實機驗證的項目和版本、場景、預計占用時間、所需證據。用 `python3 scripts/checkpoint.py checks` 查本對話待驗收項目，合併相容情境。驗過後逐項移除，全部完成用空字串清除。
- `uncertain` 記影響完成的未確認操作效果，例如已下單但回執遺失。`work` 記仍待交回的工作與追蹤線索，跨任務的分工 UUID 由[私人配置](handoff.md)管理。`gaps`、`uncertain`、`work` 或 `checks` 有內容時無法標為 `done`。逐項核實後移除，整欄已清才傳空字串。
- `status` 預設 `active`，暫停用 `paused`，兩者都要留 `next`。核實整體目標才設 `done`，玩家取消用 `cancelled`。兩者都要在 `outcome` 交代最終結果或中止情況。取消時保留未確認效果。寫入只記錄判斷，不會派工、停止操作或喚醒對話。

錯誤會以非零狀態結束。版本衝突時重讀合併，不能只改版號重送。太長就縮成摘要。無法讀寫或缺少對話識別時，保留當前可確認的進度，說明持久化缺口，別把缺失的紀錄當作任務從未執行。
