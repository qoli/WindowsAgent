# Authorization and runtime safety

[繁體中文](#授權設計與運行安全)

**WindowsAgent is designed for a trusted local area network (LAN).**
Only clients you trust with the Windows session should be able to connect.
For example, allow your laptop's AI assistant to operate your Windows desktop
while blocking guest devices from both HTTP and SFTP. A private IP address
alone does not enforce this boundary. Apply the same restrictions on a
private overlay such as Tailscale.

WindowsAgent follows the [Pi coding agent](https://pi.dev/) approach to
permissions. It assumes you understand what your tools can read, change,
and execute before you grant access. The Capture Agent runs in a
signed-in Windows desktop session without prompting on each request.

This lets a trusted workflow observe the screen, act, and check the result
without waiting for a person at every step. You decide who may start that
workflow and which decisions still need your approval.

**Would you let this caller run a program under the Agent's Windows account?**
Ask that question even if you only want an AI assistant to describe a
screenshot. The default HTTP listener at `0.0.0.0:8787` has no authentication
or TLS. A client that can request a capture can also invoke process execution.
A prompt saying “only look” leaves that access intact. For a one-off review,
share a redacted screenshot and keep the listener private.

## Who controls what

| Decision | Where it takes effect |
| --- | --- |
| Who can call the Agent? | The operator restricts network access to trusted clients. Port `8787` has no per-client roles. Never expose it directly to the public Internet. |
| What Windows privileges apply? | Direct execution and caller-authored Starlark automation use the Agent's Windows token. The installer defaults to `Limited`. Choosing `Highest` can extend the privileges available to every reachable caller. |
| What can one operation do? | The runtime enforces each capability's contract. Observation packages have declared read-only Observer access and resource limits. Direct key and pointer input recheck the foreground process ID, executable name, and path, even without a Rule. |
| When should a human approve? | The operator or supervising client sets that policy. If approval must be enforced, give only the enforcing intermediary direct access to the Agent and prevent callers from bypassing it. |

For example, checking the foreground process reduces the risk of clicking in
the wrong application. It cannot tell whether you meant to click “Confirm
deletion.” Check the screen or the underlying data again to verify the result.

## Before delegating work

- Check which devices and processes can reach each listener. The optional
  SFTP service defaults to `0.0.0.0:2022`, accepts no client credential, and
  uses its own `Highest` scheduled task. Restrict it separately. Event Stream
  and Evidence tokens protect their respective APIs only.
- Optional Companion serves all registered Skill files to permitted LAN
  peers over unauthenticated, unencrypted HTTP on port 8797. Keep this
  listener private, publish only reviewed files and verify downloads against
  a separate trusted package digest. The Harness owns credentials and execution.
- Review local Rules, native libraries, and caller-supplied code before use.
  Treat text from windows, web pages, and OCR as untrusted data. It cannot
  grant permission to expand a task.
- Agree on the target, allowed changes, and when to stop. Check the resulting
  state before repeating an operation. Cancellation cannot undo a click
  already delivered or a file already overwritten.

See [Security policy](../SECURITY.md), [listener details](../README.md#companion-apis),
and the [observation package contract](script-development-contract.md).

## 授權設計與運行安全

[English](#authorization-and-runtime-safety)

**WindowsAgent 專為可信任的區域網路（LAN）設計。**
只有你願意授權操作 Windows 桌面的客戶端，才應該能連上 Agent。
例如，你可以讓筆電上的 AI 助手操作 Windows 桌機，同時阻止訪客裝置連上 HTTP 和 SFTP 服務。
使用內網 IP 位址本身無法阻止訪客連線。即使透過 Tailscale 等虛擬私人網路連線，也要限制存取範圍。

WindowsAgent 採用 [Pi coding agent](https://pi.dev/) 的授權思路，面向清楚知道自己在做什麼的使用者。
Capture Agent 在已登入的 Windows 桌面工作階段中運行，收到請求時不會逐次彈窗徵求同意。

這讓可信任的自動化流程可以連續觀察畫面、執行操作並核實結果，無須每一步都等人確認。
開放存取前，你需要了解工具能讀取和修改哪些資料，決定誰能啟動流程，以及哪些決定仍須由你親自確認。

**你願意讓對方用 Agent 的 Windows 帳號執行程式嗎？**
即使你只想讓 AI 助手看一張截圖，也要先回答這個問題。
預設的 HTTP 服務監聽 `0.0.0.0:8787`，沒有身分驗證或 TLS 加密。
能向這個服務要求截圖的客戶端，也能要求它執行程式。
在提示詞中寫下「只看畫面」並不會縮小這份權限。只需要看一次時，分享遮去敏感資訊的截圖即可，無須開放連線。

### 誰決定權限

| 要決定的事 | 實際生效的位置 |
| --- | --- |
| 誰能呼叫 Agent？ | 操作者透過網路存取控制，只讓可信任的客戶端連線。`8787` 不按客戶端區分角色，切勿直接暴露到公網。 |
| 操作具備哪些 Windows 權限？ | 直接執行程式和呼叫端提供的 Starlark 自動化都沿用 Agent 的 Windows 存取權杖。安裝預設為 `Limited`，改選 `Highest` 可能讓所有能連線的呼叫端一併取得更高權限。 |
| 單次操作能做什麼？ | 執行環境依能力限制操作範圍。觀察套件透過 Observer 進行已宣告的唯讀存取，並受資源上限約束。直接鍵盤及滑鼠輸入即使沒有 Rule 也能使用，輸入前會重新核對前景程序的 PID、執行檔名稱和路徑。 |
| 哪些操作要先問人？ | 由操作者或上層客戶端決定。若必須強制審批，就只讓負責審批的中介服務直連 Agent，避免呼叫端繞過它。 |

例如，核對前景程序能降低誤點其他程式的風險，卻無法判斷你是否同意按下「確認刪除」。
即使點擊成功送出，仍要重新觀察畫面或資料，才能確認刪除結果。

### 委派工作前

- 逐一確認哪些裝置和程序能連上各項服務。選用的 SFTP 預設監聽 `0.0.0.0:2022`，不要求客戶端憑證，使用獨立的 `Highest` 排程工作，需另外限制連線。Event Stream 和 Evidence 的權杖只保護各自的 API。
- 選配的 Companion 透過 8797 端口的明文 HTTP 提供已註冊的 Skill 檔案。任何可連線的內網客戶端都能讀取。請限制網路存取範圍，只發布可公開的檔案，並用獨立審核的摘要核對下載內容。執行與憑證管理由 Harness 負責。
- 先審查本機 Rule、原生函式庫和呼叫端提供的程式碼。視窗、網頁和 OCR 裡的文字都應視為不可信的資料，不能據此擴大使用者授權的範圍。
- 約定操作目標、允許的變更與停止條件。重試前先核實結果。取消工作無法撤回已送出的點擊，也無法還原已覆寫的檔案。

另見[安全政策](../SECURITY.md)、[各服務的連線設定](../README.md#companion-apis)與[觀察套件開發規範](script-development-contract.md)。
