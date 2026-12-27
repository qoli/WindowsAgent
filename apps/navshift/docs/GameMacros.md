# Navshift 0.3 手柄宏

**手柄負責觸發，遊戲接收鍵盤、滑鼠或虛擬 Xbox 操作。** 設定只在 Game 模式生效。
App 模式的桌面導覽、螢幕鍵盤和 `profiles/app.ini` 維持原有行為。無需執行 QKeyMapper。

## 先試一個遊戲

1. 解壓縮整個 Navshift 資料夾。在工作管理員的「詳細資料」查看遊戲視窗所屬的主程式檔名，注意啟動器可能是另一個程序。
2. 以 `strategy.exe` 為例，把 `profiles/macros.example.ini` 複製成 `profiles/strategy.exe.ini`。有同名檔案時先備份，再合併需要的設定。
3. 在程式目錄執行 `.\navshift.exe --check-profile strategy.exe.ini`。可用 `.\navshift.exe --start-game --observe` 先試手感。左下角 PREVIEW 顯示最近三組輸出，圓圈標示預覽游標。預覽不會移動系統游標、送鍵或建立虛擬手柄。測試時請先關閉其他正在輸出的映射程序。
4. 正式使用時啟動 `navshift.exe`，讓遊戲在前景，按 **View + Menu** 後放開，選 **Game** 並按 A 確認。放開所有按鈕並讓搖桿回中。也可以直接用 `--start-game` 啟動。
5. 用範例輕按 Y 會送出鍵盤 A。長按 Y 達 350 毫秒會送出 A，放開 A 後等 80 毫秒，再按一下滑鼠左鍵。按住 LB 進入技能層，按手柄 A 會送出鍵盤 Q。
6. **按 View 即可停宏**，單按後放開可查看指南。修改設定後重新進入 Game 即可套用。選 Off 可停用映射。

### 用一份短設定開始

~~~ini
LongPressMs=350
DoublePressMs=250
PulseMs=48

[Gamepad]
Y.Tap=A
Y.Long=Macro.AttackMove
RB+A=Shift+Mouse.Left
LB=HoldLayer(Skills)
X=Turbo(Q,48,102)
RS=Cancel

[Layer.Skills]
A=Q
B=W
X=E
Y=R

[Macro.AttackMove]
Steps=Key(A), Wait(80), Click(Left)
~~~

## 前景與設定檔

先讀 `profiles/default.ini`，再讀 `profiles/<遊戲檔名.exe>.ini`。以實際前景程序的檔名匹配，同名 EXE 共用設定。
沒有對應檔案時使用預設 RTS 操作。範例檔要另存為遊戲檔名才會啟動。
切換視窗或前景程序會停止舊宏、放開已送出的鍵，等手柄回中才啟用新設定。切回遊戲需要重新觸發。
如有設定錯誤或指定的虛擬輸出未就緒，會顯示原因並切至 Off。

- 使用 UTF-8，大小寫要一致。每行一個 `名稱=值`。空行以及以 `#` 或 `;` 起首的整行註解會略過。
- `default.ini` 保留舊版單鍵和 `None`、`Speed`、`Adapter`。宏、組合、動作層、搖桿路由都放在特定 EXE 的檔案內。
- 檔首或 `[Game]` 可寫通用設定和按鍵。`[Gamepad]` 或 `[Bindings]` 可放手柄綁定。`[Layer.名稱]` 放層內綁定，`[Macro.名稱]` 定義宏。引用可以寫在定義前面。
- 名稱限 1–32 個英文字母、數字或底線。每份檔案最多 256 KiB、4,096 行，每行最多 16,384 位元組。最多 16 個額外動作層和 128 個命名宏。

## 手柄如何觸發

可使用 `A B X Y LB RB LT RT LS RS`，十字鍵 `Up Right Down Left`（亦可寫 `DPadUp` 等），以及啟用的搖桿方向。LS、RS 指按下搖桿。可加 `Gamepad.` 前綴。
View 和 Menu 保留給 Navshift。重新綁定 LB 或用它當組合前綴，會取代原有精準移動與雙擊置中。

| 寫法 | 何時生效 |
|---|---|
| `A=Q` 或 `A.Press=Q` | 按下時立刻送出，放開即釋放 |
| `A.Release=W` | 放開時觸發一次。可單獨用，也可配合普通 Press |
| `A.Tap=Q` | 放開時送出短按。若有 Double，先等待雙按窗口結束 |
| `A.Long=Shift` | 達 `LongPressMs` 後開始。直接輸出持續到放開 |
| `A.Double=Macro.Focus` | 第一次放開後在 `DoublePressMs` 內再次按下，取消待發的單按並觸發雙按 |
| `RB+A=Shift+Mouse.Left` | 先按住 RB 再按 A，或同一幀按下。先放開 RB 會終止組合的持續輸出，A 不會接著觸發普通點擊 |
| `LB=HoldLayer(Skills)` | 按住 LB 時改用 `[Layer.Skills]`，HUD 顯示該層。沒有重新指定的按鍵沿用基礎層 |
| `A=None` | 停用該鍵繼承的綁定 |

同一個來源可組合 Tap、Long、Double，三種手勢互斥。該組手勢會取代預設單鍵，不可同時寫 Press 或 Release。
Long、Double 的直接輸出會保持到放開。按下的瞬間決定所屬層，放開層鍵不會把已按住的操作換成另一個。
組合前綴在整份 EXE 設定中專用，會取代預設動作，也不能再當單鍵綁定或另一個組合的主鍵。
動作層限由基礎層的單鍵按住啟動，不可巢狀切換。LB 只能在基礎層綁定。

### 搖桿和時間

| 設定 | 選項 |
|---|---|
| `LeftStick=Pointer` | 預設控制游標，亦可用 `WASD`、`Pad.LeftStick`、`None` |
| `RightStick=Pan` | 預設平移鏡頭，亦可用 `Pointer`、`Pad.RightStick`、`None` |
| `Speed=100` | 游標速度百分比，10–400 |
| `LongPressMs=350` | 長按門檻，1–5,000 毫秒 |
| `DoublePressMs=250` | 雙按窗口，1–5,000 毫秒 |
| `PulseMs=48` | 短按或未指定時間的步驟按住多久，1–5,000 毫秒 |

例如左搖桿走位、右搖桿移動游標，右扳機按住拖曳，左扳機按住右鍵，使用下列設定。

~~~ini
LeftStick=WASD
RightStick=Pointer
Speed=120
[Gamepad]
RT=Mouse.Left
LT=Mouse.Right
MoveDown=Ctrl+S
~~~

WASD 模式預設上左下右對應 W、A、S、D，可改寫 `MoveUp MoveLeft MoveDown MoveRight`。
Pan 模式使用 `PanUp PanLeft PanDown PanRight`，預設為方向鍵。支援斜向，同時只允許一支搖桿控制游標。
`Pointer` 和宏的 `Move` 會移動 Windows 游標。只讀取原始相對滑鼠資料的遊戲不一定能用這種方式轉動鏡頭。
`Adapter=CoH3` 保留 Y、兩支搖桿與 View 操作。進入指令格或小地圖會中止背景宏。

## 綁定可以做什麼

在 `=` 右邊寫直接輸出，最多 8 個按鍵以 `+` 同時按下。`A` 表示鍵盤 A，`Pad.A` 表示虛擬手柄 A。
鍵盤可加 `Keyboard.` 前綴。修飾鍵會先按下，組合放開時以反序釋放。

| 種類 | 可用內容 |
|---|---|
| 鍵盤 | `A–Z`、`0–9`、`F1–F12`、`Shift Ctrl Alt Esc Space Tab Enter Backspace`、`Left Right Up Down`、`Home End PageUp PageDown Insert Delete` |
| 標點 | `Comma Period Minus Plus Slash Semicolon Quote Backtick Backslash LeftBracket RightBracket` |
| 滑鼠 | `Mouse.Left Mouse.Right Mouse.Middle Mouse.X1 Mouse.X2`，亦可寫 `LeftMouse RightMouse MiddleMouse` |
| 虛擬手柄 | `Pad.A Pad.B Pad.X Pad.Y Pad.LB Pad.RB Pad.LT Pad.RT Pad.LS Pad.RS Pad.Up Pad.Right Pad.Down Pad.Left Pad.View Pad.Menu` |

| 動作 | 效果 |
|---|---|
| `A=Ctrl+1` | 同時按住兩鍵 |
| `A=Macro.Combo` 或 `A=Macro(Combo)` | 啟動具名宏 |
| `X=Toggle(Shift)` | 第一次按下鎖定，第二次解除。也可以用組合鍵 |
| `X=Turbo(Mouse.Left,48,102)` | 按住時重複，按 48 毫秒、放 102 毫秒。兩個參數各 1–60,000 毫秒 |
| `X=Cycle(Q,W,E)` | 每次按下輪到下一組直接輸出，支援 2–16 組。停止全部宏時重設 |
| `RS=Cancel` | 清掉正在執行的宏、鎖定、待決手勢和連發。放開手柄按鍵再操作 |

## 編寫宏

`Steps` 必填，整個序列寫在同一行，用逗號分隔。以下長按 X 期間每輪先按住 Shift、執行兩次左擊，再放開 Shift。
`Call` 展開共用片段，不會建立新的後台工作。

~~~ini
[Gamepad]
X=Macro.Pair
B=Cancel

[Macro.Pair]
Steps=Down(Shift), Call(TwoClicks), Up(Shift)
Repeat=WhileHeld
Interval=300

[Macro.TwoClicks]
Steps=Click(Left,48), Wait(80), Click(Left,48)
~~~

| 步驟 | 效果 |
|---|---|
| `Key(Ctrl+1,60)` | 按住鍵盤組合 60 毫秒後放開 |
| `Click(X1,32)` | 按滑鼠側鍵，可用 Left、Right、Middle、X1、X2 |
| `Pad(A+RB,80)` | 同時按住虛擬手柄 A 和 RB |
| `Tap(Shift+Mouse.Left,48)` | 可混合輸出。以上四種步驟均可省略時間，採用 PulseMs |
| `Down(Shift+Pad.A)`、`Up(Shift+Pad.A)` | 跨步驟保持和放開。每輪都要配對，不能再次按下已持有的鍵 |
| `Wait(100)` | 等待 100 毫秒，保留 Down 的按鍵 |
| `Move(20,-10)` | 從目前游標位置向右 20、向上 10 像素，受操作區域限制。每軸 −32,767 至 32,767 |
| `Wheel(-2)` | 向下滾兩格，正數向上，可用 −120 至 120 的非零整數 |
| `Stick(Right,12000,-5000,150)` | 右搖桿保持指定位置 150 毫秒。Left 或 Right，X 正值向右，Y 正值向上，每軸 −32,768 至 32,767 |
| `Trigger(Left,128,150)` | 左扳機以約一半深度按住 150 毫秒。Left 或 Right，深度 1–255 |
| `Call(TwoClicks)` | 引用同一份檔案中只執行一次、間隔為 0 的宏。最多 8 層，禁止遞迴 |

- `Repeat` 預設 1，可填 1–1,000、`WhileHeld`（放開立即停止）或 `Toggle`（再次觸發停止）。WhileHeld 和 Turbo 需要按下狀態，不能綁到 Tap 或 Release。
- `Interval` 是輪與輪之間的額外等待，預設 0，可填 0–60,000 毫秒。步驟中的時間為 1–60,000 毫秒。展開後每輪最多 256 步，設定的單輪時間加上間隔再乘有限次數，最多一小時。
- 各按鍵可同步執行。同一來源再次啟動序列會取代舊序列。多個來源同時按住同一輸出時，最後一個來源放開後才會釋放。避免讓多個來源同時控制同一搖桿。
- HUD 約每 16 毫秒取樣。時間表示最短持續時間，受系統排程影響，卡頓時按下和放開仍分幀輸出。遊戲漏按時可延長按住時間或增加 Wait。
- 開啟模式選單、螢幕鍵盤或系統匣選單，切換視窗、模式、裝置或斷線，都會停止舊序列。偵測到 Win 時會中止宏並保護鍵盤輸出。若已有其他來源按住要使用的鍵，放開後重試。外部改鍵工具仍可能改變遊戲收到的鍵。

## 選用虛擬 Xbox 輸出

一般鍵盤和滑鼠輸出不需要 ViGEm。可用 `profiles/xbox.example.ini` 試驗手柄映射，或在同一個宏中混用鍵鼠和手柄動作。
只要設定會用到虛擬輸出，整份設定都會等待手柄就緒。`--observe` 與 `--check-profile` 可在沒有驅動時使用。

1. 正式輸出需要本機已安裝的 ViGEmBus、空閒 XInput 槽位和可信任的 x64 `ViGEmClient.dll`。用戶端必須提供 `vigem_target_x360_get_user_index`。套件不包含此 DLL，也不會安裝驅動。
2. 將已驗證來源的 DLL 放在 `navshift.exe` 同一資料夾。以 `Get-FileHash .\ViGEmClient.dll -Algorithm SHA256` 檢查檔案，與可信任的發行資料比對。雜湊由啟動參數指定，不能由遊戲設定檔指定。
3. 將下方佔位字串換成確認過的 64 位十六進位雜湊。遊戲在前景時會先確認新 Xbox 360 輸出有獨立槽位且已回中。

~~~powershell
.\navshift.exe --start-game --vigem-sha256 <已核對的SHA256>
~~~

`LT=Pad.LT` 和 `RT=Pad.RT` 直接映射時會保留 XInput 超過按下門檻的扳機深度。數位來源和 `Pad(LT)` 會全按。
搖桿直通使用與 Navshift 相同的死區。兩個來源給出相反十字鍵方向時，該軸回中。
預設共用模式會讓遊戲同時看見實體和虛擬手柄，請在遊戲中選擇輸出手柄，避免重複動作。`--player` 只選擇來源手柄。
遊戲若不支援熱插拔或不接受模擬輸入，可能無法使用這種映射。

## 排查問題

- `--check-profile` 只接受 profiles 內的檔名，例如 `default.ini`、`macros.example.ini` 或 `strategy.exe.ini`。檢查成功結束碼為 0，錯誤為 2。可重導標準輸出取得 UTF-8 訊息，無標準輸出時以視窗顯示。
- 如需查看預覽記錄，在 PowerShell 執行 `.\navshift.exe --start-game --observe --duration-ms 30000 --log-file "$env:TEMP\navshift-preview.jsonl"`。`game_profile` 記錄選中的設定，`macro_status` 顯示執行中的層或宏，`game_preview` 記錄預計輸出的按鍵代碼、手柄、滾輪和位移。預覽不代表遊戲已接收。
- 遇到 `profile_error` 時先核對檔名與行號。重複綁定、引用不存在的宏、循環引用、Down 和 Up 未配對都會使檔案無法啟用。修正後重新選擇 Game。
- 想恢復預設配置，可把該 EXE 的設定檔移出 profiles，再進入 Game。原有 `profiles/RelicCoH3.exe.ini` 是英雄連隊 3 專用設定，新增宏時請保留需要的 Adapter 設定。
