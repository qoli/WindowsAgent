# Go Realtime Action 推理設定速查

## 選擇推理模式

在推理設定檔最外層指定 `mode`，也可用 `--mode` 覆寫。這個選項和模型的 `reasoning.mode` 分開。兩種模式都先讓 Stability 看四幀。它回答 `WAIT` 時立即結束本輪，回答 `READY` 時後續工具共用第四幀。

| 模式 | READY 後的推理 | 省略 episode 的 `locators` 時可選用 |
| --- | --- | --- |
| `staged`（預設） | Observe → Decide | `locate-text`、`locate-object` |
| `direct` | 一次 ACT，直接讀圖、選擇動作並給出完整參數 | `point`、`locate-text`、`locate-object` |

在 `direct` 中，只有 ACT 可用遠端模型，也可以全部在本機執行。Stability 和選用的 VLM 定位使用本機 Qwen4。下例沿用同目錄下的本機設定檔。

```json
{
  "mode": "direct",
  "tools": {
    "stability": { "profile": "inference-qwen4.json", "reasoningEffort": "off", "width": 512, "height": 288 },
    "act": {
      "api": "openai-responses", "model": "gpt-6.1-terra",
      "reasoningEffort": "medium", "maxOutputTokens": 5120,
      "width": 1920, "height": 1080
    },
    "locate": { "profile": "inference-qwen4.json", "reasoningEffort": "off" }
  }
}
```

ACT 會收到畫面、目標、指南、完成條件、可用操作、定位工具、保留的歷史與回執，以及可選的 `task.actPrompt`。它不讀 `observePrompt` 和 `decidePrompt`。需要沿用的任務指引請放入 `guide` 或 `actPrompt`。使用 `realtime-action-preview --stage act` 可離線查看提示詞，加上 `--reply` 可檢查模型回覆。

## 指標定位

episode 明列的 `locators` 會取代預設清單。只接受直接座標時可用 `["point"]`。要同時保留所有本機工具，使用 `["point","locate-text","locate-object","locate-vlm"]`。拖曳兩端可分別選不同工具。

```json
{"action":"drag","target":{"tool":"point","x":119,"y":293},"destination":{"tool":"point","x":166,"y":293},"reason":"畫面可見來源和目的地。"}
```

`point` 只適用於 ACT。以全圖左上角 (0,0)、右下角 (999,999) 為基準，向右增加 x、向下增加 y。兩軸都必須是 0 到 999 的整數。Go 分別依原生寬高換算，Inspector 在 ACT 回應下顯示原值與像素位置。換算不增加推理請求。任一端參數無效時不派發，下一輪由模型重新選擇。

在 Apple Silicon 安裝 uv 後，從倉庫根目錄執行 `go run ./tools/realtime_action/locators`。PP-OCR、SAM 3、Grounding DINO Tiny 各自使用獨立的 Python 3.12.11 虛擬環境。若模型已在自訂快取目錄，安裝時可加上 `--hf-home /絕對路徑`。可用 `--ocr-python`、`--sam-python`、`--dino-python` 個別覆寫。

文字定位必須提供 8×8 網格的單格 ROI，左上角為 [1,1]。物件定位忽略舊請求中的 `roi`。SAM 3 在全圖搜尋物件。若描述結尾明確指定中心主色，例如 `with blue center`，定位器會核對候選框中央寬、高各一半的區域。超過半數像素符合指定色相才保留。支援 red、yellow、green、cyan、blue、magenta。日誌的 `centerColor` 記錄指定顏色，`colorRejected` 保留被排除的框。物件定位必須提供非空的 `container`，由 Grounding DINO Tiny 在同一張全圖搜尋容器。可用 `--dino-python` 與 `--dino-model` 指定其 Python 環境與本機模型目錄。`container` 用英文外形名詞，`position` 填容器中心在全圖的九宮格方位，例如 `"top right"`。Go 從分數高於 0.30 的容器選擇中心最接近方位錨點的框，兩軸錨點分別為 25%、50%、75%。等距或舊請求未提供方位時取最高分。Go 保留中心落在選中框內的物件，再按 `relation` 排序。

`relation` 用 `@1` 指定第一順位，`@2` 指定第二順位。例如 `"LEFT@1, BOTTOM@2"` 取最左欄中最下方的物件，`"BOTTOM@1, LEFT@2"` 取最底排中最左方的物件。標記優先於書寫順序。只指定一個方向時可寫 `"RIGHT@1"`。舊版未標記的陣列仍依原順序執行。

兩軸同級時，例如 `"TOP@1, RIGHT@1"` 或 `"RIGHT@2, TOP@2"`，選擇中心最靠近容器右上角的物件。水平與垂直距離分別除以容器寬、高後計算歐氏距離。距離相同時取信心分數較高者。

要用 VLM，請在 episode 頂層的 `locators` 清單中加入 `locate-vlm`。
下文推理設定的 `tools.locate` 只指定 VLM 的模型與參數，不會啟用它。
詳見[定位工具與依賴](README.md#pointer-targets)。

用 `--config` 載入一份 JSON。最外層定義預設值，`tools` 可逐一指定推理工具的設定。各工具可以繼承共用欄位，也可以各自指定完整的模型設定。啟動後修改檔案，要到下次啟動才會生效。

列出目前編譯版本的欄位、分組、型別、命令列參數、適用後端與用途，無須金鑰或啟動推理。

```sh
.build/qwen4/realtime-action --list-config
.build/qwen4/realtime-action --list-config --api qwen4 | jq -r '.[] | [.group,.field,.type,.flag,.usage] | @tsv'
```

## 設定分組

原有的平面 JSON 仍可使用。主檔、引用檔和工具覆寫都接受相同分組。每一層的同一欄位只能出現一次。以下範例示範讓兩個工具共用低強度推理和較大的輸出上限。

```json
{
  "language": {
    "api": "qwen4", "model": "/private/example/checkpoint",
    "strataProfile": "/private/example/strata.json",
    "width": 1312, "height": 768
  },
  "sampling": { "temperature": 0.8, "topP": 0.95, "topK": 20 },
  "reasoning": { "effort": "off" },
  "tools": {
    "observe": { "reasoning": { "effort": "low" }, "maxOutputTokens": 5120 },
    "decide": { "reasoning": { "effort": "low" }, "maxOutputTokens": 5120 },
    "locate": { "maxOutputTokens": 4096 }
  }
}
```

`language` 包含模型、協定、請求尺寸、額度、端點和其他請求選項。`sampling` 包含採樣、懲罰和 logprobs。`reasoning.effort` 與 `reasoning.mode` 分別對應 `reasoningEffort` 與 `reasoningMode`。Vision 由上游模型處理。Go 啟動設定沒有獨立的 Vision 分組，畫面尺寸仍可逐工具調整。本機 Qwen4 的 Stability 預設為 512 × 288，若需要其他尺寸，在該工具或它引用的檔案明寫寬高。

## 每個工具獨立設定

下例讓 Stability 用較小的四幀判斷畫面是否穩定，Observe 用較大的圖讀取細節，Decide 另選 Realtime 模型，Locate 用高解析度找中心點。這些數值只用於示範。

```json
{
  "api": "openai-responses",
  "model": "gpt-6.1-terra",
  "reasoningEffort": "low",
  "width": 960,
  "height": 544,
  "maxOutputTokens": 1500,
  "tools": {
    "stability": {
      "width": 640, "height": 360,
      "reasoningEffort": "none", "maxOutputTokens": 128
    },
    "observe": {
      "width": 1280, "height": 720,
      "imageDetail": "high", "maxOutputTokens": 2048
    },
    "decide": {
      "api": "openai-realtime", "model": "gpt-realtime-2.1",
      "reasoningEffort": "medium", "timeoutMs": 60000
    },
    "locate": {
      "width": 1536, "height": 864,
      "reasoningEffort": "low", "maxOutputTokens": 1024
    }
  }
}
```

Stability 收到按時間排列的四幀。若回覆 `READY`，Observe、Decide 和 Locate 共用第四幀，分別從原生像素取得指定尺寸。不同解析度不改變定位的 0–999 座標或原生派發範圍。`MOVE`、`CLICK` 等操作由 Decide 選擇，需要座標時再呼叫 Locate。

`tools` 接受 `stability`、`observe`、`decide`、`act` 和 `locate`。舊檔請移除[已退役的工具](../../docs/design/realtime-action-tools-retired.md)。

### 沿用現有模型設定檔

若已有單一模型的 JSON，可將上例中的 `tools` 換成下列物件。每個 `profile` 指向一份完整設定檔，可用絕對路徑，或相對於主設定檔的路徑。引用檔須有 `api` 和 `model`，不能再含頂層 `tools` 或 `mode`。

```json
{
  "stability": { "profile": "inference-qwen4.json", "width": 640, "height": 384, "maxOutputTokens": 128 },
  "observe": { "profile": "inference-lan-chat.json", "width": 1280, "height": 720 },
  "decide": { "profile": "inference-openai-realtime.json", "reasoningEffort": "medium" },
  "locate": { "width": 1536, "height": 864, "maxOutputTokens": 2048 }
}
```

1. 解析順序為最外層設定檔、最外層命令列、檔案內的工具設定、命令列 `--tools`。後者逐欄覆寫前者。`--replace-tools` 會先清空檔案內的工具表。
2. 工具先採用其 `profile` 的完整設定與預設值。沒指定 `profile` 時才繼承最外層設定。用 `--tools` 重選 `profile` 會清除該工具舊有的覆寫。`logitBias` 等物件整份替換。
3. 切換 `api` 時須同時提供 `model` 和新協定的必填欄位。只繼承寬、高、輸出上限和逾時。變更 `endpoint` 時清除原先的金鑰來源，變更端點或模型時清除原先的 `expectedResponseModel`。如需別名驗證，請在該工具重新指定。
4. 工具內用 `null` 清除繼承的選項，最外層用 `--unset temperature,topP`。清除後採用該後端的預設行為，必要參數仍須提供。模型、協定、端點、金鑰來源與 Strata 設定檔不能用這種方式清除。明寫 `0` 會保留該數值。
5. 各工具可用的參數依後端而定，例如 Qwen4 可設 `topK` 和 `reasoningEffort`。工具設定不相容時檢查會失敗。執行中請求失敗也不會改用其他模型。

本機 Qwen4 預設關閉推理。若要只在 Observe 與 Decide 開啟低強度推理，可以在本機設定檔的 `tools` 中加入以下兩項。每次請求各有 5120 個 token，包含推理與最終答案。紀錄中的 `reasoningTokens` 已計入 `generatedTokens`，不會記錄推理文字。

```json
{
  "observe": { "reasoningEffort": "low", "maxOutputTokens": 5120 },
  "decide": { "reasoningEffort": "low", "maxOutputTokens": 5120 }
}
```

啟動時會驗證本輪模式啟用的工具，第一次使用時才啟動對應的推理程序或讀取 API 金鑰。相同模型、執行設定與尺寸的本機 Qwen4 可共用程序。不同模型或尺寸可能同時常駐，需預留額外記憶體。請逐一確認每個遠端服務都獲准接收相應的畫面、提示詞及上下文。

## 如何選參數

- 比較同一張圖的多次辨識，先固定模型、圖像尺寸與提示詞。Qwen4 可用正整數 `seed` 固定每次請求的隨機種子。相同種子仍可能因硬體、精度或輸入差異得到不同結果。
- 減少輸出變化，Qwen4 可用 `temperature: 0` 選最高分 token。此時隨機採樣的 `seed`、`topP`、`topK` 和 `minP` 不再決定選詞。
- 檢查模型對相似字詞的取捨，可開 `topLogprobs`。紀錄保留數值，不能據此判定畫面辨識正確率。
- 排查重複點擊時，先看跨輪畫面和回執。詞元懲罰作用於生成文字，無法阻止下一輪再次選擇同一個動作。
- 比較單圖和墊圖時，保持採樣值不變，並記錄影像尺寸和 `imageDetail`。若研究圖片壓縮對辨識的影響，再單獨變更 `imageContextCompression`。

## 四個後端共用

| JSON 欄位 | 用途與預設值 |
| --- | --- |
| `api` | 每個工具解析後必須有協定。`qwen4`、`openai-realtime`、`openai-responses` 或 `openai-chat-completions`。舊式 CLI 預設為本機 Qwen4。 |
| `model` | 每個工具解析後必須有模型。本機填模型目錄絕對路徑，遠端填模型 ID。 |
| `reasoningEffort` | 本機可選 `off`（預設）或 `low`。Realtime 和 Responses 必填。Chat Completions 省略時由服務決定。Realtime 推理模型可選 `minimal/low/medium/high/xhigh`，無推理模型用 `off`。Responses 按模型選 `none/minimal/low/medium/high/xhigh/max`。 |
| `width`、`height` | 模型接收的整幅影像尺寸，預設 960 × 544。本機長寬都須為 32 的正整數倍，總像素上限 2,097,152。 |
| `maxOutputTokens` | 每次請求預設 1500，包含推理用量。Realtime 數字範圍為 1–4096。本機須為圖片和提示詞留出上下文。 |
| `timeoutMs` | 單次請求逾時，正整數毫秒。省略時遠端 90000，本機沿用整輪期限。整輪期限始終有效。 |

取得四幀後，推理、解析、定位或派發前檢查發生錯誤時，Go 將原因寫入 `discard`，丟棄本輪未送出的提案。這也適用於斷線、服務拒絕、單次請求逾時和輸出截斷。下一個 turn 重新擷取四幀，從 Stability 開始。沿用同一個 episode、模型設定、操作歷史和回執，不重送舊請求。已解析的決策仍計入預算。

若錯誤持續且未達整場上限，Go 會繼續開新 turn，直到收到 STOP。啟動設定無效、畫面串流失效、日誌寫入失敗、整場取消或到期、輸入已送出但回執不明時，仍會停止。

## 用設定檔選擇 Chat Completions

`api` 決定請求格式和回應解析方式。即使兩個端點使用相同的模型名，Go 也只使用選定的協定，不會切換協定重送。

```json
{
  "api": "openai-chat-completions",
  "endpoint": "https://gateway.example/v1/chat/completions",
  "apiKeyEnv": "GATEWAY_API_KEY",
  "model": "provider/vision",
  "expectedResponseModel": "vision-release",
  "maxTokensField": "max_tokens",
  "maxOutputTokens": 8192
}
```

- `endpoint` 填完整 URL。省略時使用官方 Chat Completions 端點。建議用 HTTPS。只有私有或回環 IP 及 `localhost` 可用明文 HTTP，這時 Go 直接連線，金鑰和圖片未加密。
- `apiKeyFile` 可指向現有的單行金鑰檔絕對路徑。使用時省略 `apiKeyEnv` 和 `envFile`。自訂端點使用專屬金鑰。
- `expectedResponseModel` 適用於閘道回報不同模型 ID 的情況。設定後每次回覆都須完全符合。省略時只接受請求模型或其日期版本，並鎖定首次回傳的 ID。
- `maxTokensField` 預設為 `max_completion_tokens`。舊式閘道可改成 `max_tokens`。若回覆因長度被截斷，Go 不會採用部分內容。
- `reasoningEffort` 可選 `none/minimal/low/medium/high/xhigh`。若服務不接受就省略。Go 只讀完成的 assistant 文字，不把推理欄位或工具呼叫交給決策解析器。
- `temperature`、`topP`、`topLogprobs` 範圍同 Responses。另可設定 `presencePenalty`、`frequencyPenalty`（−2 至 2）、`logitBias`（−100 至 100）及 `seed`（0 至 2⁶³−1）。省略時不送出。Chat Completions 明確設定 `seed` 為 0 時會送出 0，效果由提供者決定。

## 採樣與診斷

| JSON 欄位 | Qwen4 | OpenAI Responses |
| --- | --- | --- |
| `temperature` | 預設 1，非負。調低會使選詞集中。 | 0–2 |
| `topP` | 預設 0.95，大於 0 且不超過 1。依累計機率挑選候選詞。 | 0–1 |
| `topK` | 預設 20，保留 1–64 個最高分候選詞。 | 不支援 |
| `minP` | 預設 0，範圍 0–1。以最高機率乘上這個比例作為下限。 | 不支援 |
| `seed` | 預設 0，每次請求重新取種子。正整數可指定 uint64 種子。 | 不支援 |
| `penaltyLastN` | 預設 0 關閉懲罰。啟用下列三種懲罰時必須填 1–4096。 | 不支援 |
| `presencePenalty` | 預設 0，依詞元是否出現過扣分。 | 不支援 |
| `frequencyPenalty` | 預設 0，依詞元出現次數扣分。 | 不支援 |
| `repetitionPenalty` | 預設 1，必須為正數。大於 1 抑制重複。 | 不支援 |
| `logitBias` | 預設省略。十進位 token ID 對應 −100 到 100 的權重，−100 排除該詞元。 | 不支援 |
| `topLogprobs` | 預設省略。0 記下所選詞元的對數機率，1–20 額外保留前幾名分數。含結束詞元，採樣前計算。 | 0–20，限支援的模型，僅輸出文字。 |

[Realtime 的 response.create](https://developers.openai.com/api/reference/resources/realtime/client-events#response.create) 沒有這組採樣參數。Go 會拒絕在 Realtime 設定它們，包含明確填入 0。Responses 省略欄位時，Go 不會代填。實際支援情況也取決於[模型和推理強度](https://developers.openai.com/api/docs/guides/reasoning#reasoning-effort)。一次只改一項較容易比較結果。

## 後端專用

| 適用 | JSON 欄位 | 用途與預設值 |
| --- | --- | --- |
| Qwen4 | `strataProfile` | 必填。使用 Strata 設定檔內的 `vision` 區塊，須有 `exe`、`model`、`mmproj` 的絕對路徑和 `gpu: true`。舊版精簡設定檔須從相符的原始設定補回這個區塊。 |
| 三種 API | `imageDetail` | 預設 `high`，可選 `auto/low/high`。部分 Responses 模型另可用 `original`。 |
| 三種 API | `endpoint` | 省略使用官方端點。自訂時提供完整 `wss` 或 `https` URL，不含憑證、查詢字串或片段。 |
| 三種 API | `apiKeyEnv`、`envFile` | 官方預設從程序的 `OPENAI_API_KEY` 取值。指定檔案後只讀該檔。自訂端點使用專用變數名，Chat Completions 另可用 `apiKeyFile`。 |
| Responses | `verbosity` | 輸出詳略程度 `low/medium/high`。 |
| Responses | `reasoningMode` | 執行模式 `standard/pro`。與強度分開，依模型支援而定。 |
| Responses | `imageContextCompression` | 模型端圖片上下文壓縮 `auto/enabled/disabled`。 |
| Responses | `serviceTier` | `auto/default/flex/fast/priority/ultrafast`。影響延遲與費用，需有對應權限。 |
| Responses | `promptCacheMode` | `implicit/explicit`。目前不插入明確快取斷點，使用 `explicit` 會停用隱式快取。 |
| Responses | `promptCacheTtl` | 快取最低保留時間 `30m/12h`，與 `explicit` 擇一。可能改變費用。 |
| Responses | `promptCacheRetention` | 舊版快取保留策略 `in_memory/24h`，新模型優先參考 `promptCacheTtl`。 |

Responses 專用欄位預設全部省略。詳見 [Responses 官方參數](https://developers.openai.com/api/reference/resources/responses/methods/create)。

## 如何確認設定

只調整 Locate 尺寸並查看來源，可先離線執行以下命令。

```sh
.build/qwen4/realtime-action --check --config "$INFERENCE_CONFIG" \
  --tools '{"locate":{"width":1024,"height":576}}' \
  | jq '{event, error, warnings: .configuration.warnings, locate: .configuration.fields["tools.locate"], tools}'

.build/qwen4/realtime-action --check-all --config "$INFERENCE_CONFIG"
```

- `--check` 檢查 `configuration.activeTools` 列出的工具、FPS 和影像重用條件。只要工具各自有完整設定，就不用另外啟動或驗證未使用的全域模型。加上 `--episode` 可一併驗證任務，結果標示為 `episodeChecked`。
- `--check-all` 額外驗證已宣告的全域模型，以及檔案中被命令列覆蓋的設定與引用檔。兩種檢查都會拒絕拼錯的欄位、重複鍵與未知工具，都不讀取 API 金鑰、不送圖，也無法驗證帳號權限。
- `configuration.fields` 的 `source` 表示取值來源，`value` 表示有效值，`resetBy` 標記清除來源。路徑、端點和金鑰來源會遮蔽。驗證失敗時程序回傳非零退出碼，`event` 為 `rejected`，`error` 說明原因。若已解析到工具層，可從 `configuration.rejections` 分別查閱各工具的錯誤。
- 檢查結果和 `manifest.json` 內的 `mode` 標示推理模式，`runtimeSource` 指出 `runtime`、`maxTokens` 來自 `decide` 或 `act`。請用 `tools` 核對各工具的實際值。執行時可對照 `inference.start` 的 `runtime` 與 API 回傳的 `answer.resolvedModel`。

任務指南、操作授權、串流 FPS、回合限制與推理設定分開。停止詞由現有回覆格式與模型結束符號控制。工具選擇、跨回合記憶、截斷策略、回應儲存和自動切換後端都不開放在設定檔中覆寫。
