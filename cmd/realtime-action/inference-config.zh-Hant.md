# Go Realtime Action 推理設定速查

用 `--config` 載入一份 JSON。最外層定義預設值，`tools` 可逐一指定推理工具的設定。省略 `tools` 時，所有工具沿用同一份設定。啟動後修改檔案，要到下次啟動才會生效。

列出目前編譯版本的欄位、命令列參數、適用後端與用途，無須金鑰或啟動推理。

```sh
.build/qwen4/realtime-action --list-config
.build/qwen4/realtime-action --list-config --api qwen4 | jq -r '.[] | [.field,.flag,.usage] | @tsv'
```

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

另可指定 `refine`、`inspect`、`baseline`、`zoom` 和 `proof`。填入這些設定不會開啟實驗功能或改變執行流程。

### 沿用現有模型設定檔

若已有單一模型的 JSON，可將上例中的 `tools` 換成下列物件。每個 `profile` 指向一份完整設定檔，可用絕對路徑，或相對於主設定檔的路徑。引用檔須有 `api` 和 `model`，不能再含 `tools`。

```json
{
  "stability": { "profile": "inference-qwen4.json", "width": 640, "height": 384, "maxOutputTokens": 128 },
  "observe": { "profile": "inference-lan-chat.json", "width": 1280, "height": 720 },
  "decide": { "profile": "inference-openai-realtime.json", "reasoningEffort": "medium" },
  "locate": { "width": 1536, "height": 864, "maxOutputTokens": 2048 }
}
```

1. 最外層同名欄位以命令列優先，其次是設定檔，再採用內建預設值。`--tools` 接受 JSON 物件並整份替換檔案內的 `tools`。
2. 工具先採用其 `profile` 的完整設定與預設值。沒指定 `profile` 時才繼承最外層設定。工具內明寫的欄位最後生效，`logitBias` 等物件整份替換。
3. 在工具內切換 `api` 時須同時提供 `model` 和新協定的必填欄位。只繼承寬、高、輸出上限和逾時。變更 `endpoint` 時清除原先的金鑰來源，變更端點或模型時清除原先的 `expectedResponseModel`。如需別名驗證，請在該工具重新指定。
4. 各工具可用的參數依後端而定，例如 Qwen4 可設 `topK` 和 `reasoningEffort`。工具設定不相容時檢查會失敗。執行中請求失敗也不會改用其他模型。

本機 Qwen4 預設關閉推理。若要只在 Observe 與 Decide 開啟低強度推理，可以在本機設定檔的 `tools` 中加入以下兩項。每次請求各有 5120 個 token，包含推理與最終答案。紀錄中的 `reasoningTokens` 已計入 `generatedTokens`，不會記錄推理文字。

```json
{
  "observe": { "reasoningEffort": "low", "maxOutputTokens": 5120 },
  "decide": { "reasoningEffort": "low", "maxOutputTokens": 5120 }
}
```

啟動時會驗證所有工具，第一次使用時才啟動對應的推理程序或讀取 API 金鑰。相同模型、執行設定與尺寸的本機 Qwen4 可共用程序。不同模型或尺寸可能同時常駐，需預留額外記憶體。請逐一確認每個遠端服務都獲准接收相應的畫面、提示詞及上下文。

## 如何選參數

- 比較同一張圖的多次辨識，先固定模型、圖像尺寸與提示詞。Qwen4 可用正整數 `seed` 固定每次請求的隨機種子。相同種子仍可能因硬體、精度或輸入差異得到不同結果。
- 減少輸出變化，Qwen4 可用 `temperature: 0` 選最高分 token。此時隨機採樣的 `seed`、`topP`、`topK` 和 `minP` 不再決定選詞。
- 檢查模型對相似字詞的取捨，可開 `topLogprobs`。紀錄保留數值，不能據此判定畫面辨識正確率。
- 排查重複點擊時，先看跨輪畫面和回執。詞元懲罰作用於生成文字，無法阻止下一輪再次選擇同一個動作。
- 比較單圖和墊圖時，保持採樣值不變，並記錄影像尺寸和 `imageDetail`。若研究圖片壓縮對辨識的影響，再單獨變更 `imageContextCompression`。

## 四個後端共用

| JSON 欄位 | 用途與預設值 |
| --- | --- |
| `api` | 檔案必填。`qwen4`、`openai-realtime`、`openai-responses` 或 `openai-chat-completions`。舊式 CLI 預設為本機 Qwen4。 |
| `model` | 檔案必填。本機填模型目錄絕對路徑，遠端填模型 ID。 |
| `reasoningEffort` | 本機可選 `off`（預設）或 `low`。Realtime 和 Responses 必填。Chat Completions 省略時由服務決定。Realtime 推理模型可選 `minimal/low/medium/high/xhigh`，無推理模型用 `off`。Responses 按模型選 `none/minimal/low/medium/high/xhigh/max`。 |
| `width`、`height` | 模型接收的整幅影像尺寸，預設 960 × 544。本機長寬都須為 32 的倍數。 |
| `maxOutputTokens` | 每次請求預設 1500，包含推理用量。Realtime 數字範圍為 1–4096。本機須為圖片和提示詞留出上下文。 |
| `timeoutMs` | 單次請求逾時，正整數毫秒。省略時遠端 90000，本機沿用整輪期限。整輪期限始終有效。 |

## 用設定檔選擇 Chat Completions

`api` 決定請求格式和回應解析方式。即使兩個端點使用相同的模型名，Go 也只使用選定的協定。請求失敗就結束，不會切換協定重送。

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
| Qwen4 | `strataProfile` | 必填。預設使用 Strata 設定檔內的 `vision` 區塊，須有 `exe`、`model`、`mmproj` 的絕對路徑和 `gpu: true`。舊版精簡設定檔須從相符的原始設定補回這個區塊。 |
| Qwen4 | `customVision` | 預設 `false`。設為 `true` 或加上 `--custom-vision` 才啟動自訂 MLX。用 `--custom-vision=false` 可覆寫設定檔。 |
| Qwen4 | `vision` | 只在啟用自訂視覺時必填，值為 `qwen4-vision` 的絕對路徑。單獨提供路徑不會啟用。啟動失敗時不會自動切換。 |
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

```sh
.build/qwen4/realtime-action --check --episode "$EPISODE" --config "$INFERENCE_CONFIG" \
  | jq '{runtime, tools: (.tools | if . then map_values({api, model, width, height, reasoningEffort, maxOutputTokens, timeoutMs, sampling}) else null end)}'
```

`--check` 只驗證本機能判斷的條件，不讀 API 金鑰、不送圖，也無法驗證帳號權限。`runtime` 和 `maxTokens` 表示全域設定。啟用分工具設定後，檢查結果與 `manifest.json` 的 `tools` 會列出各工具套用繼承後的值。執行時可從 `inference.start` 事件的 `runtime` 查看當次設定，再和 API 實際回傳的 `answer.resolvedModel` 及選配的 `answer.logprobs.scores` 核對。

任務指南、操作授權、串流 FPS、回合限制與推理設定分開。停止詞由現有回覆格式與模型結束符號控制。工具選擇、跨回合記憶、截斷策略、回應儲存和自動切換後端都不開放在設定檔中覆寫。
