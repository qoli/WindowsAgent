# 私人進度

主線自己維護，不要求玩家填表。新遊戲無須預先建檔或填入人選。長任務在首次交棒前記下目標，待確認的操作要在可能失去現場前留下可追查的識別。已有專屬角色檔、任務清單或執行回執時，只存摘要和查找線索。不要複製帳號、憑證、原始畫面、存檔或日誌。玩家要求不落盤就留在當前對話。

用 Python 3 標準庫執行 [checkpoint.py](../scripts/checkpoint.py)。指令從本 Skill 目錄執行。資料只存在本機 `~/.local/state/game-companion/progress.sqlite3`。由環境提供的 `CODEX_THREAD_ID` 隔離對話，勿改寫。主線為不同遊戲、存檔和獨立目標各取一個簡短的英文代號，可含小寫字母、數字、連字號和底線。切換遊戲不覆蓋舊進度。

## 接續

```sh
python3 scripts/checkpoint.py list
python3 scripts/checkpoint.py read voyage
```

`list` 只列本對話未完目標，`--all` 含已結束項目。已知代號時直接讀取。不存在的代號回傳 `rev: 0`。先核對玩家最新意圖、遊戲及存檔，再處理未確認效果。暫停的工作等玩家恢復。新對話只在玩家指定來源時，透過獲准的歷史查閱方式重建需要的進度。紀錄不能證明現況或授權。

## 寫入

以下為虛構的兩次寫入。只更新有變化的欄位。每次 `--rev` 用剛讀取或成功儲存回傳的版本，從標準輸入給 JSON。輸入使用安全序列化或帶引號的 heredoc，不將玩家文字當成 shell。

```sh
python3 scripts/checkpoint.py save voyage --rev 0 <<'JSON'
{"goal":"完成三站補給","done_when":"每站所需補給都已確認入艙","constraints":"保留返程燃料","next":"核對第一站貨艙"}
JSON

python3 scripts/checkpoint.py save voyage --rev 1 <<'JSON'
{"confirmed":"第一站補給已入艙","uncertain":"第二站訂單已提交，回執遺失","work":"操作子代理正在查第二站交易紀錄","control":"操作子代理","next":"等交易結果確認，再判斷還缺多少補給"}
JSON
```

- 欄位都是短字串。保留 `goal`、`done_when` 與適用的 `constraints`，玩家修改這些要求時才加 `--amend`，不必再問一次。`decisions` 記選擇及理由。`confirmed` 記已證實的累計進度及證據位置。改一欄會取代該欄全文。
- 跨任務的開發線與研究 UUID 由[私人配置](handoff.md)管理。此處的 `control` 只記當時誰在操作。舊紀錄不能直接授權接管或發訊。
- `checks` 只記完成前仍需實機驗證的項目和版本、場景、預計占用時間、所需證據。用 `python3 scripts/checkpoint.py checks` 查本對話待驗收項目，合併相容情境。驗過後逐項移除，全部完成用空字串清除。
- `uncertain` 只記影響完成的未確認操作效果。`work` 只記已交辦、仍需要專員交回的工作和追蹤線索。這兩欄或 `checks` 有內容時無法標為 `done`。核實或交還後用空字串清除對應事項，仍有其他事項就保留。無關的傳聞、沒發出的草稿都不放在這兩欄。`next` 指向原任務的續點。
- `status` 預設 `active`，暫停用 `paused`，兩者都要留 `next`。核實整體目標才設 `done`，玩家取消用 `cancelled`。兩者都要在 `outcome` 交代最終結果或中止情況。取消時保留未確認效果。寫入只記錄判斷，不會派工、停止操作或喚醒對話。

錯誤會以非零狀態結束。版本衝突時重讀合併，不能只改版號重送。太長就縮成摘要。無法讀寫或缺少對話識別時，保留當前可確認的進度，說明持久化缺口，別把缺失的紀錄當作任務從未執行。
