# 安潔 T15 底材篩選器 v2

適用《流亡黯道 2》1.0.1 的 Conquerors of Wraeclast 一般交易聯盟。這是獨立的本機工具，使用 Python 3.10 以上和系統 curl。執行時不需啟動遊戲或登入帳號。

## 安裝與切回

直接使用 [Ange-T15-Bases-v2.filter](Ange-T15-Bases-v2.filter) 即可。隨附的基準版使用 2026-12-30 UTC 擷取的公開行情。需要更新時依下節產生工具包。

將篩選器放在 Windows 文件下的 `My Games\Path of Exile 2`，保留原檔與 OnlineFilters。進入遊戲「選項 → 介面」重新整理，選擇 **Ange-T15-Bases-v2** 並確認沒有載入錯誤。每次換檔後重新載入。要切回時選原本的篩選器。工具不會替你切換選擇或訂閱。

## 從原始碼產生工具包

在原始碼目錄執行以下指令。Windows 可用 `py -3` 取代 `python3`。選擇儲存庫外的新目錄，既有目錄不會被覆寫。

```sh
python3 verify.py
python3 audit.py
python3 make_kit.py "$HOME/Ange-T15-v2"
cd "$HOME/Ange-T15-v2"
```

產生器只讀取公開的 [名稱與分類](catalog.json) 及 [行情基準資料](market.json)，核對重建的篩選器和隨附版逐位元組相同。它會產生互動手冊 `Guide.html`、門檻表 `Thresholds-26E.csv`、版本摘要 `Last-update.json`、差異表 `Latest-changes.csv` 與空白日誌頁 `Update-history.html`。行情基準只保留重建及驗證所用的彙整資料，沒有帳號、倉庫、查價歷史或遊戲設定。

## 更新與日誌

在產生的工具包目錄執行。備份、更新結果與日誌保留在該目錄。

| 指令 | 功能 |
| --- | --- |
| `python3 update.py --status` | 唯讀查看行情時間和下次到期時間 |
| `python3 update.py` | 檢查一次。距上次行情滿 14,400 秒才抓價，沒有背景排程 |
| `python3 update.py --now` | 立即抓價並重新產生篩選器及手冊 |
| `python3 update.py --rollback` | 使用 previous 內前一份行情重建 |
| `python3 update.py --log` | 清理過期紀錄並顯示最近 72 小時的更新摘要 |
| `python3 verify.py` | 離線驗證語法子集、遮蔽、可見性和實際檔案 |
| `python3 audit.py` | 離線測試價格與時間邊界、錯誤處理、還原和日誌保留期限 |

每次更新或執行 `--log` 都會移除已滿 72 小時的事件。開啟日誌頁會過濾過期內容，程式閒置時磁碟上的舊資料要等下次執行才會清除。結構化事件保存在 `Update-log.jsonl`。失敗時記錄步驟與錯誤代碼，省略原始回應和本機路徑。

更新時核對聯盟、資料完整性、日期、價格單位及離線回放，下載或驗證失敗時保留上版。工具拒絕覆蓋手動修改過的篩選器。更新成功後將新檔複製到遊戲目錄並重新載入。

可選的 `--pc` 只供已設定好 SFTP 的環境使用。環境變數 `POE2_FILTER_SFTP` 需指向接受 `-q -b -` 且已指定目的地的批次用戶端執行檔絕對路徑。遠端須有唯一一份 `Ange-T15-Market-v1.filter` 作為目錄定位依據。只傳送驗證過的 v2，已存在的內容須符合本版或上一版。傳送後回讀核對，未到期時也可以補傳。不會改動 v1 或遊戲設定。

## 撿取圖例

- 全部通貨、碎片及堆疊可見。紅星和金底優先，細金字可湊量。特殊類別、進度物品與珠寶另行保護。
- 區域等級 65 起，按英文底材名稱、物等、洞數及品質判定。普通、魔法、稀有裝備的已知底材低於 **26 崇高石** 隱藏，等於 26 或以上顯示。缺價保留小標籤。
- 青色六角為達標白底，細青框表示行情較薄。藍框應鑑定再查價。未鑑定物品的實際詞綴無法預知，便宜底材仍可能出現昂貴成品。
- 傳奇全見。紫星或紫鑽代表同底有多種可能，例如重革腰帶，先撿再查全名。粉星代表高價候選，橙鑽要看數值，橙星或橙圈應查價。灰框小銅字才是機會石碎片候選，分解前核對實物與 NPC 預覽。

## 行情與版本

一般底材採 [POE2WAY 基底市價](https://www.poe2way.com/market/bases) 普通分頁中位數，物等分為低於 75、75–79、80、81、82、83+。常規洞數使用合併行情。額外洞和品質 21% 以上使用 [MrW](https://poe2.mrwproject.com/exceptional/) 的 79–81、82+ 分組。兩種特殊條件同時出現時，兩個報價都低於門檻才隱藏。市場掛價不能保證成交。

通貨依 [poe.ninja](https://poe.ninja/poe2/economy) 價量調整提示。傳奇參考 [POE2 Radar](https://www.poe2-radar.abrdns.com/data/conquerorsofwraeclast/items.json) 及 [ExileSmith／PoE2Scout](https://exilesmith.com/en/prices/unique-armour)。碎片分類要求單一已知結果、兩方低價、近期穩定、未汙染、至少 500 掛且信心值至少 0.90。

依 [官方語法](https://www.pathofexile.com/item-filter/about) 和 [NeverSink 4 Very Strict](https://pathofexile2.com/en/item-filter/nN3jOauR) 1.0.3b.2026.364.13 的名稱與分組編寫，另參考 [1.0.3a](https://github.com/NeverSinkDev/NeverSink-Filter-for-PoE2/tree/1.0.3a)。[MIT 授權](LICENSE-NeverSink.txt) 已保留在篩選器檔頭。換季或遊戲改版後需重新核對名稱、類別、來源及傳奇映射。離線測試僅涵蓋工具使用的語法，遊戲載入仍需實機確認。
