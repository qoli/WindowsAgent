# QKeyMapper 與 Navshift 的宏引擎選型

2026-12-27 · QKeyMapper 部分為上游原始碼靜態分析。Navshift 0.3 的使用方式見[手柄宏指南](GameMacros.md)。

研究基準為 [QKeyMapper 8f607ad](https://github.com/Zalafina/QKeyMapper/tree/8f607ad89bbc027f9195a2e1eb917d44ffd200cc)
及 Navshift 042f9c6。下列連結固定到這次檢視的上游版本。

## 決策

Navshift 在 Game 模式使用原生宏執行器，觸發來源限於手柄。鍵盤、滑鼠和虛擬手柄都屬於輸出。
App 模式保留原有行為。QKeyMapper 提供行為參考，無須執行上游程序。

| 路線 | 能直接沿用的部分 | 必須解決的問題 |
|---|---|---|
| 原版 QKeyMapper 獨立運行 | 裝置、編輯器、宏、輸出 | 兩套輸入擁有者。需要互斥配置，不能由 Navshift 精確取消單次宏 |
| 維護 QKeyMapper 分支 | 保留 Qt 執行環境，增設逐次執行接口 | 關閉重複取樣，建立取消和完成回報，處理斷線、輸出所有權、版本及發行授權 |
| 抽出 Worker | 部分映射、計時、輸出程式碼 | 必須拆出視窗、全域資料、Qt 執行緒、裝置及輸出依賴。沒有現成獨立庫 |
| Navshift 原生執行器 | 沿用現有手柄路由、模式、輸出保護和 HUD | 在每個遊戲的設定檔編譯宏、排程、管理共享按鍵及可選虛擬手柄輸出 |

上游採 [GPLv3](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/LICENSE)。
若保留現行 MIT 發行方式，建議獨立實作。若計畫散布含上游程式碼的版本，先釐清授權義務或取得其他授權。
分開程序本身不足以判定授權相容性。本文件沒有移植上游程式碼。

## 從按鍵到輸出

以上游 QKeyMapper 的「手柄 Y、鍵盤 F1、鼠標側鍵各自觸發同一個攻擊移動宏」為例。
以下是依原始碼整理的呼叫關係，屬於靜態分析。

1. **收集來源。** [鍵盤](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L18440)、[鼠標](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L19075)
   各有低階 Hook。手柄按鈕經 [SDL 事件處理](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L15279)
   和 [來源持有表](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L14988-L15036) 進入 JoyStickKeysProc。
   多個來源對同一邏輯手柄鍵只送第一次按下和最後一次放開。裝置移除時按來源清理。
   這是手柄輸入端的行為，不能由此推論所有輸出都有引用計數。
2. **辨識觸發條件。** [手柄派發](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L23112-L23239)
   會檢查連發與鎖定、更新按下集合、判定組合及派發。
   [組合鍵匹配](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L20851-L20994) 同時保留含裝置編號及省略編號的快照，
   可檢查按下次序。[長按](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L21630)和[雙擊](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L22034)
   各有計時與清除流程。不能假設任意跨裝置組合都能攔截原鍵。
3. **選取映射。** [MAP_KEYDATA](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.h#L138-L175) 同時保存來源、
   按下與放開兩組序列、送出時機、連發按住時間和間隔、重複模式及 UI 屬性。
   Navshift 可讓多個手柄按鈕指向同一份動作定義，執行進度各自獨立。
4. **排程。** [入口](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L5030-L5068) 以原始鍵選擇控制器，
   [每個池限制一個工作執行緒](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L1711)。
   同來源序列化，不同來源可以交錯。這種安排仍需協調兩條宏同時使用 Shift 的情況。
5. **展開。** [發送前](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L5107-L5139)先展開命名宏，再展開重複段並檢查總長度。
   [展開器](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L25756-L25864)區分目前設定與全域宏，追蹤遞迴路徑。
   某些找不到的引用與循環會跳過，其他步驟仍可能送出。
   Navshift 應在啟用設定前解析所有引用、計算展開後步數和時間上限，拒絕整份無效設定並指出行號。
   對有限重複使用計數器，避免建立龐大的展開清單。
6. **執行及中止。** [序列上下文](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.h#L815-L838)保留取消旗標、持有鍵、來源及快照。
   [等待](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L7373-L7385)可以被[取消喚醒](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L22461-L22539)。
   [工作開始時](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L25918-L25955)會檢查代次、取消和目前序列身份，
   並對被取代的序列做[補償清理](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L24660-L24713)。
   映射列有快照，但宏展開仍會讀取全域宏表，不能把它視為完全獨立的執行計畫。
7. **停止。** [Worker](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L13107-L13143)檢查待處理輸入、發送工作、執行緒池及後端。
   [主視窗](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper.cpp#L18847-L18885)還要確認各執行緒完成此前事件並收尾。
   逾時後繼續觀察，避免重送停止動作。停止請求、排程清空、輸出釋放成功是三個不同狀態。

錄製另有[停止操作過濾](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L20396-L20447)。
Navshift 使用明確撰寫的設定檔，不安裝鍵鼠 Hook 或錄製桌面操作。

## 兩個整合邊界

**外部控制。** [MCP 方法清單](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/automation/qkm_session_server.cpp#L20-L36)
提供查詢、匯出、預覽、套用及啟停映射。沒有逐次執行命名宏、按執行 ID 取消或讀取每一步的接口。
[啟停契約](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/automation/qkm_mapping_changes.cpp#L4895-L4911)要求目前來源、版本和分頁，
限制自動切換設定。接受啟動監聽也不保證某條映射已生效。
因此不能用 MCP 每次代按，或用全域停止模擬取消其中一條宏。

**程序內嵌。** [建置目標](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/QKeyMapper.pro#L7-L16)為 Qt Widgets 應用。
[啟動流程](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/main.cpp#L556-L623)分別安排 Hook、Worker 及條件式 Interception 執行緒。
[輸出路徑](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper_worker.cpp#L5734-L5753)讀主視窗的目標及同標題視窗設定。
單獨匯入 worker.cpp 無法提供可用的無視窗引擎。若堅持直接復用，較合理的驗證是獨立分支
增加本機受限接口，限定已驗證的宏 ID 和目標，提供開始、取消、狀態與斷線清理。
須先決定哪一方獨佔輸出。兩邊都送鍵會破壞釋放和焦點保護。

## Navshift 實作

- [Controls](../src/controls.cpp) 先處理模式、選單、鍵盤、CoH3 和 View 保留操作。
  [手柄宏引擎](../src/macro_engine.cpp)在按下時鎖定所屬層，放開時沿用。
- [設定編譯器](../src/game_mapping.cpp)解析每個 EXE 的定義和引用，提前拒絕循環、手勢衝突和不匹配的按下與放開。
  [假時鐘測試](../tests/macro_tests.cpp)包含 Y 觸發 A 按住 32ms、放開、等 80ms、左擊 32ms，並檢查改變模式和斷線清理。
- [HUD 主循環](../src/hud_window.cpp)目前每 16ms 採樣。宏以單調時鐘排程，保存有序按下和放開事件，
  不可把兩次採樣間的動作壓成最後狀態。短步驟從實際送出時起算最小按住時間，延遲後避免集中補發連擊。
- 將普通映射、宏和遊戲 Adapter 的意圖交給同一個輸出管理器。
  [WindowsInput](../src/windows_input.cpp)目前維護 held 差異並另送 tap。
  每幀計算各個手柄按鍵與宏持有的輸出聯集，避免 tap 放掉另一個來源持有的按鍵。CoH3 保留原有 Ctrl 標記。
- [虛擬 Xbox 輸出](../src/virtual_pad.cpp)分開檢查目標槽位、初始回中和輸入排除。
  [上游虛擬裝置判定](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/gamepad/qkm_gamepad_manager.cpp#L1930-L1938)與
  [實體手柄攔截限制](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/qkeymapper.cpp#L8365-L8376)是兩件事。
  [本倉庫的測試工具](../../../tools/gamepad/README.md)可作輸入驗收，不是正式發行的輸出後端。

## 驗收門檻

| 場景 | 應觀察到的結果 |
|---|---|
| 多個手柄按鍵各自觸發同一個宏 | 每次只有一輪有序事件，無回觸，HUD 顯示正確來源 |
| RB + A 輸出 Shift 和滑鼠左鍵，先放 RB | 不誤發基礎映射，最終無殘留 |
| 兩條宏共用 Shift，取消其中之一 | 另一條仍持有，最後一個來源退出才釋放 |
| 等待期間切出遊戲、開選單、斷線、切 Off 或換設定 | 舊代次不再按下，補償釋放，回到遊戲不自動續播 |
| Win 鍵保護或部分發送失敗 | 停止整條受影響宏，後續點擊不執行，釋放失敗可見 |
| 連發停止與下一次開始重疊 | 舊計時器不再送出，舊放開事件不影響新一輪 |
| 手柄輸出後重新枚舉裝置 | 自有虛擬輸出不被再次採樣，接收端只見預期設備及動作 |
| 無效引用或循環 | 啟用前拒絕，零輸出 |

先使用假時鐘和可記錄失敗的輸出端，再在登入中的 Windows 測試視窗獨立記錄接收事件。
上游可對照[精確匹配測試](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/tests/key_matching/qkm_key_matching_test.cpp#L139-L159)和
[連發停止測試](https://github.com/Zalafina/QKeyMapper/blob/8f607ad89bbc027f9195a2e1eb917d44ffd200cc/QKeyMapper/tests/sendinput_lifecycle/qkm_sendinput_lifecycle_test.cpp#L2176)。
記錄執行 ID、設定代次、步驟、取消原因和釋放結果。避免持久記錄一般鍵盤輸入。
