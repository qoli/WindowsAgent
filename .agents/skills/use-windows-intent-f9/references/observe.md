## 確需後續觀察時

只有 `visualLog=true`、使用者已同意觀察範圍且現有圖片不足以回答時，才依 [use-visual-log](../../use-visual-log/SKILL.md) 核對來源。錄影可能包含換窗後的整個主螢幕。使用本技能的 `scripts/observe --batch "$BATCH" --start "$SECONDS_TO_WATCH"`，取最短必要時間（1 至 3600 秒），每批最多啟動一次。用相同批次搭配 `--next`、`--status` 或 `--frame`。日誌只能提供線索，收到 `image_path` 需用 `view_image` 開圖。目標達成、時限耗盡、錯誤或批次更換就結束，不重啟、延長或停止共用錄影。
