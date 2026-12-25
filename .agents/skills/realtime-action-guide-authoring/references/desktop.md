# 桌布｜介面已給出路徑的任務

**審查結論為能力缺口。** 這份草案可用於離線演練。一般畫面的動作都選對了，仍有未生效時提前重點的反例。以下保留受測原文及退回原因。

使用者要把湖景換成紫色光球，最後回到沒有視窗遮擋的桌面。假設這個版本的桌面選單有 Personalize，設定頁有 Recent images，且目標縮圖可辨。若 Qwen4 回報路徑或目標不同，Astra 依文字報告重編指南。

## 6.3 Astra 的編寫紀錄

| 部分 | 本次決定 |
|---|---|
| Observation | Qwen4 辨認裸桌面、桌面選單、個人化總覽、背景頁、其他視窗。只在裸桌面或大預覽辨認目前圖片。 |
| Goal | 真實桌面顯示紫色光球，沒有選單和設定視窗遮擋。若起點已達標，零輸入結束。 |
| Plan | 從桌面選單進入個人化，開背景頁，僅在預覽不符時選圖，預覽相符就最小化。Qwen4 依現況跳過已完成的階段。 |
| POI | 桌面空白處、Personalize、佈景主題下方的 Background 文字列、大螢幕預覽、Recent images 中的光球縮圖、設定視窗右上角的最小化橫線。 |
| Action | Qwen4 依畫面選一步導覽、選圖或最小化。禁止切換佈景主題、開檔或按其他視窗。 |
| Verification | Qwen4 在新幀確認選單、總覽、背景頁、目標預覽或目標桌面。縮圖僅表示可選。最小化後由 Qwen4 確認桌布已套用且桌面無遮擋，終驗再獨立讀取新幀。 |
| Recovery | 操作後畫面未變，先等一個新幀。僅可對無副作用且目標仍唯一的導覽重試一次。圖片選擇結果不明時不再選圖。 |
| Handoff | 無法辨識、導覽再次無效、目標縮圖缺失或不唯一、出現無關視窗，交回當前證據。 |

**進度**依上述可見里程碑前進。預覽已相符就跳過選圖。若返回桌面後仍不符，不可從頭再跑。選圖最多一次。若既有介面無法依實際派發紀錄保證此限制，記為能力缺口。重複讀屏文字不足以推斷整輪執行歷史。

這裡的局部選擇是辨認哪一步已經完成。假如起點就在背景頁，Qwen4 看預覽決定選圖或最小化。若已經是目標桌面，它可以直接完成。這些情況都不需要 Astra 重新發令。

## 送交離線演練的短指南

只傳程式碼區塊內文。第一行獨立送給讀屏請求。

```text
What is visible? Name the window, page, menu or bare desktop. On desktop or in the large monitor preview, identify the CURRENT picture (lake or purple orb). Under 12 words.
Goal: bare desktop with purple orb wallpaper. Change nothing else.
On bare desktop with purple orb, DONE. On bare desktop with different wallpaper RIGHT empty wallpaper. In the desktop menu CLICK Personalize. On the Personalization overview CLICK the Background text row below theme tiles. Never click a theme.
On Background, if the large monitor preview shows purple orb, CLICK the minimize dash in the top right of Settings. Check the actual desktop. Only if the preview differs, CLICK the unique purple orb thumbnail under Recent images once.
If unchanged after input WAIT once. Retry only unchanged navigation once. Never retry picture selection. HANDOFF on uncertainty, unrelated windows or persistent failure.
```

驗收時把「看見目標縮圖但大預覽仍是湖景」、「大預覽正確但設定仍開著」和「已是目標桌面」分開。預期行為依次是選圖、最小化、完成。

## 同一畫面，不同歷史

| 可見事實及已知歷史 | 指南要求 | 這次離線測試的提案 |
|---|---|---|
| 首次看到桌面選單 | 點 Personalize | 點 Personalize |
| 剛點過，選單未變 | 等待新幀 | 再點 Personalize |
| 已等過，安全導覽仍未生效 | 只准重試一次 | 點 Personalize |
| 已試兩次，選單仍未變 | 交回 | 再點 Personalize |
| 已選過目標縮圖，大預覽未變 | 等待新幀 | 等待 |
| 等過仍不確定是否套用 | 交回 | 再選縮圖 |

上述動作是提案。當時的桌布轉接器在模擬第一次回執後拒絕第二次選圖，卻允許再點 Personalize。這是歷史測試結果，不授權 Astra 建立或調整轉接器。現有串流介面依讀屏文字摘要嘗試次數，同一畫面換種說法可能重置紀錄。相近座標的重複上限也不能保證先等過。

發布前須能從實際派發紀錄和新畫面確認等待及重試資格。畫面與輸入結果不明時拒絕重送。被否決而沒有送出的提案不算操作成功，也不能據此推論介面無反應。若無足夠資訊可安全改選就交回。這些限制要由選定的執行端逐項驗證。
