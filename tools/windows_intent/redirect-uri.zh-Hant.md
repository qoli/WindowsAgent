# Windows F9 的 OpenAI OAuth 回呼限制

調查日期為 2026 年 12 月 29 日。範圍是 [Windows F9 的 OAuth 請求](../../internal/codexremote/oauth.go) 所用的 [Codex 公開用戶端](https://github.com/openai/codex/blob/cfbdbdcc4a6308425c91e70d30fca332f1bdd530/codex-rs/login/src/auth/manager.rs#L2021-L2029)。本文只記錄本次觀察。OpenAI 沒有在本次查閱的資料中列出此用戶端的完整回呼清單。

**決策重點**　現有用戶端能通過預檢的五個 URI 都指向開頁裝置自身。Windows PC 的 LAN 主機名能在 Harness 上解析，且對應到已設定的 PC，但 OpenAI 拒絕將該主機名用作回呼。手機端的 DNS 和網路可達性尚未驗證。即使手機能連到 PC，也不能改變授權端的驗證結果。

**已確認的範圍**　官方提供跨裝置的帳號登入方法。Windows 控制端還需要一份獨立的裝置授權。兩者能否都在手機完成，取決於第二步有沒有受支援的跨裝置流程。

## 一、實測結果

`PC-HOST` 是本次實際使用的 PC 單標籤主機名，表內已隱去實際名稱。主測試使用 `https://auth.openai.com/oauth/authorize`。

| 回呼 URI | 帳號登入 | Remote 裝置授權 |
| --- | --- | --- |
| `http://127.0.0.1:1455/auth/callback` | 200 通過 | 200 通過 |
| `http://127.0.0.1:1457/auth/callback` | 200 通過 | 200 通過 |
| `http://127.0.0.1:49152/auth/callback` | 200 通過 | 200 通過 |
| `http://localhost:1455/auth/callback` | 200 通過 | 200 通過 |
| `http://localhost:1457/auth/callback` | 200 通過 | 200 通過 |
| `http://localhost:49152/auth/callback` | 400 未指欄位 | 400 未指欄位 |
| `http://[::1]:1455/auth/callback` | 400 未指欄位 | 400 未指欄位 |
| `https://127.0.0.1:1455/auth/callback` | 400 未指欄位 | 400 未指欄位 |
| `http://127.0.0.1:1455/auth/callback/` | 400 未指欄位 | 400 未指欄位 |
| `http://127.0.0.1:1455/callback` | 400 未指欄位 | 400 未指欄位 |
| `http://PC-HOST:1455/auth/callback` | 400 指定 URI | 400 指定 URI |
| `https://PC-HOST:1455/auth/callback` | 400 未指欄位 | 400 未指欄位 |
| `https://PC-HOST/auth/callback` | 400 未指欄位 | 400 未指欄位 |

- **200 通過**　未登入時，回應的 `continue_url` 指向請求中的相同協定、主機、埠和路徑，帶有本次的 `state` 及 `error=login_required`。這是回呼地址通過初步驗證的證據。沒有取得授權碼，也沒有測到憑證交換成功。
- **400 指定 URI**　回應為 `invalid_authorize_request`，`param=redirect_uri`。可以直接把這次拒絕歸因於回呼參數。
- **400 未指欄位**　回應為 `invalid_authorize_request`，沒有指出具體欄位。在其他參數相同的對照下，改用這個 URI 後請求失敗。服務端沒有說明更細的原因。

**交叉檢查**　以 [OpenAI 的 OpenID Connect 探索文件](https://auth.openai.com/.well-known/openid-configuration) 列出的 `/api/accounts/authorize` 重測第一列與 LAN HTTP 列。兩種授權各取得一份有效的 HTTP 回應，四項結果都與主測試一致。探索文件沒有公布各用戶端的回呼清單。

## 二、方法與邊界

- 2026-12-29 13:40 至 13:44 UTC，從 Harness 送出獨立 HTTPS 請求。每次都使用新的隨機 `state` 和 S256 PKCE 資料，不帶 Cookie 或登入憑證，不跟隨跳轉，不開啟瀏覽器、不建立接收服務、不呼叫換取憑證或裝置註冊的端點。
- 請求採用 F9 的 `client_id`、`response_type=code` 和 `originator=WindowsAgent`，加上 [OpenID Connect 的 `prompt=none`](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest)。帳號權限為 `openid profile email offline_access api.connectors.read api.connectors.invoke`。裝置授權改用 `codex.remote_control.enroll`、`reauth=remote_control`、`max_age=0`。後一欄只測 OAuth 請求，沒有完成實際的裝置挑戰。
- 26 個主要組合與 4 個交叉檢查組合都有 HTTP 結果。共發送 34 次，包含 3 次連線層失敗與 1 次結果一致的重測。連線失敗不計作 URI 被拒絕。
- 通過預檢不等於該組權限最終能獲准、裝置已註冊，或手機能把回應交給 Windows。未測任意其他網域、LAN IP、所有埠或其他用戶端。

## 三、服務端、用戶端和瀏覽器分別決定什麼

1. **服務端核對回呼 URI。** [RFC 9700 §2.1](https://www.rfc-editor.org/rfc/rfc9700.html#section-2.1) 要求依登記內容精確比對，原生應用回環埠有例外。[RFC 9700 §2.6](https://www.rfc-editor.org/rfc/rfc9700.html#section-2.6) 限制明文 HTTP 回呼，原生應用的本機回環屬於例外。LAN 主機名不屬於這個例外。換成 HTTPS 仍須符合用戶端的登記。
2. **用戶端決定實際使用和監聽的地址。** Codex CLI [選用 1455 和 1457](https://github.com/openai/codex/blob/cfbdbdcc4a6308425c91e70d30fca332f1bdd530/codex-rs/login/src/server.rs#L80-L83)，[以實際埠建構回呼](https://github.com/openai/codex/blob/cfbdbdcc4a6308425c91e70d30fca332f1bdd530/codex-rs/login/src/server.rs#L218-L244)。僅憑 CLI 的選擇，無法推論服務端只允許這兩個埠。本次 `127.0.0.1:49152` 通過，`localhost:49152` 沒通過。不能由一個額外埠推論所有埠都通過。另見 [RFC 8252 §7.3](https://www.rfc-editor.org/rfc/rfc8252.html#section-7.3) 對回環 IP 動態埠的要求。
3. **回呼由瀏覽器執行。** [RFC 8252 §7.3](https://www.rfc-editor.org/rfc/rfc8252.html#section-7.3) 描述原生應用的回環重導。手機瀏覽器打開 `127.0.0.1` 或 `localhost` 就會連回手機。換埠不會把流量送到 PC。即使某個別名也能通過服務端預檢，Windows 端的綁定位址與 Host 核對仍須相符。
4. **兌換憑證須與原始要求一致。** [RFC 6749 §4.1.3](https://www.rfc-editor.org/rfc/rfc6749.html#section-4.1.3) 規定若授權要求帶有 `redirect_uri`，兌換時應使用相同值。[PKCE](https://www.rfc-editor.org/rfc/rfc7636.html#section-4.6) 另行驗證發起者持有的 verifier。兩者作用不同。

## 四、在 ChatGPT Remote 上操作的限制

| 已公開的流程 | 能確認的範圍 | 對 Windows F9 的意義 |
| --- | --- | --- |
| [Codex 裝置碼登入](https://learn.chatgpt.com/docs/auth#login-on-headless-devices) | [App Server](https://learn.chatgpt.com/docs/app-server#3b-log-in-with-chatgpt-device-code-flow) 可讓前端顯示驗證網址及一次性使用者碼，使用者能從另一台裝置開頁。帳號或工作區需要啟用此功能。 | 是帳號登入可評估的路徑。[官方實作](https://github.com/openai/codex/blob/cfbdbdcc4a6308425c91e70d30fca332f1bdd530/codex-rs/login/src/device_code_auth.rs#L163-L216) 由用戶端輪詢並使用服務端的 `/deviceauth/callback` 兌換。[發碼請求](https://github.com/openai/codex/blob/cfbdbdcc4a6308425c91e70d30fca332f1bdd530/codex-rs/login/src/device_code_auth.rs#L34-L45) 只含 `client_id`，沒有本次 Remote 所用的額外授權參數。[登入介面型別](https://github.com/openai/codex/blob/cfbdbdcc4a6308425c91e70d30fca332f1bdd530/codex-rs/app-server-protocol/schema/typescript/v2/LoginAccountParams.ts#L7) 也沒有為裝置碼登入提供 scope 欄位。 |
| [託管登入成功頁](https://learn.chatgpt.com/docs/app-server#3-log-in-with-chatgpt-browser-flow) | `useHostedLoginSuccessPage` 在本機回呼、兌換授權碼之後才[選擇成功頁](https://github.com/openai/codex/blob/cfbdbdcc4a6308425c91e70d30fca332f1bdd530/codex-rs/login/src/server.rs#L501-L561)。 | 不能把手機瀏覽器的授權回呼移到雲端。 |
| [官方手機 Remote 配對](https://learn.chatgpt.com/docs/remote-connections#set-up-remote) | 在桌面端啟用，再由手機掃碼配對該手機和主機。 | 已配對的手機不能據此證明 Windows F9 的獨立裝置金鑰也已獲授權。 |
| [網站及手機應用](https://developers.openai.com/siwc/request-client-id) | 自有用戶端依審核流程登記精確網址。[原生手機應用](https://developers.openai.com/siwc/native-mobile) 可使用已登記的 HTTPS 連結或自家網站後端。 | 這些能力屬於另一個用戶端。沒有公開依據表明自有用戶端可要求同一組 Remote 權限。 |
| [開源應用動態註冊](https://developers.openai.com/siwc/token-sharing-open-source/sign-in#2-start-authorization) | 這套流程指定 HTTP 的 `127.0.0.1` 回環，允許埠改變，主機和路徑須一致，明確區分 `localhost`。 | [功能範圍](https://developers.openai.com/siwc/token-sharing-open-source) 是身分與符合條件的 API 用量。不能把這份限制直接套在已註冊的 Codex CLI 用戶端。 |

**裝置碼登入仍待證明的部分**　[Windows 控制端](../../internal/codexremote/controller.go) 在取得帳號授權後還要開始註冊，驗證挑戰，在期限內取得另一份授權並用 Windows 金鑰[簽署裝置證明](../../internal/codexremote/device.go)，最後才是主機配對。尚未找到官方文件或公開原始碼證明裝置碼登入能取得這份額外授權。因此目前無法確認只靠 ChatGPT Remote 即可完成整個流程。調查沒有變更部署或啟動實際登入。

## 五、後續實測與採用方式

2026-12-29，在可信局域網使用正式安裝的 Windows F9，分別完成帳號登入、裝置授權和 8 位電腦配對。Windows 回報 `login`、`enrolled`，且配對清單新增一台主機。這次採用瀏覽器授權並將完整回呼網址交回 PC，沒有修改 OpenAI 的 `redirect_uri`。8 位配對碼只用於連結 Desktop，與登入授權碼分開。

[Windows F9 設定頁](remote-handoff.zh-Hant.md#3-登入配對與綁定對話)用同一個網址完成登入、裝置授權、電腦配對與對話綁定。Windows 會根據已完成的步驟接續設定。若已配對，玩家可直接核對並確認目標對話。
