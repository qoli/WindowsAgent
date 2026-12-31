package main

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A timeout has to refer to the current manual press in the same window.
// No clipboard writes, focus changes, failed injections, or delayed timers
// can authorize a second observation for that press.
type copyAttempt struct {
	relay, game uintptr
	pid, before uint32
	at          time.Time
}

func (c *copyAttempt) consume(now time.Time, relay, game uintptr, pid, seq uint32) bool {
	a := *c
	*c = copyAttempt{}
	elapsed := now.Sub(a.at)
	return a.relay != 0 && relay == a.relay && game != 0 && game == a.game && pid != 0 && a.pid == pid &&
		seq != 0 && a.before == seq && elapsed >= 650*time.Millisecond && elapsed <= 1500*time.Millisecond
}

type frameRequest struct {
	ID      string `json:"id"`
	At      int64  `json:"at"`
	MS      int64  `json:"atMs"`
	PID     uint32 `json:"pid"`
	League  string `json:"league"`
	Mode    string `json:"mode"`
	Trigger string `json:"trigger"`
}

// The companion projects a single high-confidence game tooltip. Never put
// OCR text into the system clipboard or treat it as an advanced item copy.
type Tooltip struct {
	Rarity    string
	Name      string
	Base      string
	Action    string
	Corrupted *bool
	Stats     []string
	Stack     int
}

var titlePattern = regexp.MustCompile(`^[\p{Han}A-Za-z0-9 .：:()（）·'’\-]{2,44}$`)
var statPattern = regexp.MustCompile(`^[\p{Han}0-9 +%.,:：()\-]{2,86}$`)
var recipeGemLevel = regexp.MustCompile(`^(技能|輔助)等級:([1-9]|1[0-9]|20)$`)

func (t *Tooltip) item(bases Catalog) (Item, bool) {
	return t.observation(bases, nil)
}

func (t *Tooltip) observation(bases Catalog, templates modifierIndex) (Item, bool) {
	if t == nil || !titlePattern.MatchString(t.Name) || !titlePattern.MatchString(t.Base) || len(t.Stats) > 14 {
		return Item{}, false
	}
	if t.Rarity == "gem" {
		if t.Action != "recipe" || t.Name != t.Base || t.Stack != 1 || t.Corrupted != nil || len(t.Stats) != 1 {
			return Item{}, false
		}
		it := Item{Class: "輔助寶石", Rarity: "gem", Name: t.Name, Base: t.Base, Stack: 1}
		if t.Stats[0] == "輔助" {
			return it, true
		}
		parts := recipeGemLevel.FindStringSubmatch(t.Stats[0])
		if parts == nil {
			return Item{}, false
		}
		level, _ := strconv.Atoi(parts[2])
		it.Class = parts[1] + "寶石"
		it.Metrics = map[string]float64{"gemLevel": float64(level)}
		return it, true
	}
	if t.Rarity == "currency" {
		_, class := trialBase(t.Name)
		if wombgiftName(t.Name) {
			class = "胎贈"
		}
		if class != "" {
			if t.Name != t.Base || t.Corrupted != nil || t.Stack != 1 || len(t.Stats) < 2 || len(t.Stats) > 3 {
				return Item{}, false
			}
			switch t.Action {
			case "stash", "shop", "inventory", "vendor":
			default:
				return Item{}, false
			}
			for _, text := range t.Stats {
				if !statPattern.MatchString(text) || text == "--------" || itemNote(text) {
					return Item{}, false
				}
			}
			parts := []string{"物品種類: " + class, "稀有度: 通貨", t.Name, "--------"}
			it, ok := parseItem(strings.Join(append(parts, t.Stats...), "\n"))
			if class == "胎贈" {
				_, verified := it.wombgiftIdentity(bases)
				return it, ok && len(t.Stats) == 2 && verified
			}
			if !ok || it.trial == nil || (len(t.Stats) == 3) != (it.trial.Hint != "") {
				return Item{}, false
			}
			_, ok = it.trialIdentity(bases)
			return it, ok
		}
		switch t.Action {
		case "uncut":
			if !uncutRE.MatchString(key(t.Name)) || t.Stack != 1 {
				return Item{}, false
			}
		case "recipe", "ground", "stash", "inventory", "vendor", "shop":
		default:
			return Item{}, false
		}
		if t.Name != t.Base || t.Stack < 1 || t.Stack > 1000000 || t.Corrupted != nil || len(t.Stats) != 0 {
			return Item{}, false
		}
		return Item{Class: "可堆疊通貨", Rarity: "currency", Name: t.Name, Base: t.Name, Stack: t.Stack}, true
	}
	single := t.Rarity == "normal" || t.Rarity == "magic"
	if t.Corrupted == nil || t.Stack != 0 || single != (key(t.Name) == key(t.Base)) {
		return Item{}, false
	}
	switch t.Action {
	case "stash", "shop", "inventory", "equipped", "vendor":
	default:
		return Item{}, false
	}
	rarity := map[string]string{"rare": "稀有", "unique": "傳奇", "normal": "普通", "magic": "魔法"}[t.Rarity]
	if rarity == "" {
		return Item{}, false
	}
	parts := []string{"物品種類: 裝備", "稀有度: " + rarity, t.Name}
	if !single {
		parts = append(parts, t.Base)
	}
	parts = append(parts, "--------")
	for _, v := range t.Stats {
		if !statPattern.MatchString(v) || strings.Contains(v, "染") || strings.Contains(v, "鑑定") {
			return Item{}, false
		}
		parts = append(parts, v)
	}
	it, ok := parseWithIndex(strings.Join(parts, "\n"), templates)
	if !ok || it.Unidentified || it.Stack != 1 || it.Advanced {
		return Item{}, false
	}
	it.Corrupted = *t.Corrupted
	if single {
		// Quality prefixes are joined to the base when OCR strips spaces.
		if it.Rarity == "normal" {
			if _, found := bases.Resolve(it); !found && it.Metrics["quality"] > 0 {
				for _, prefix := range []string{"精良的", "卓越"} {
					if base, ok := strings.CutPrefix(it.Base, prefix); ok && base != "" {
						it.Base = base
						it.Name = prefix + " " + base
						it.way.exceptional = prefix == "卓越"
						break
					}
				}
			}
		}
		base, found := bases.Resolve(it)
		if !found {
			return Item{}, false
		}
		it.projectFlask(base, t.Stats)
	}
	// The unique path performs an exact title + base + corruption join
	// with the league table in Export.match. No nearest-name search.
	if it.Rarity == "rare" {
		base, found := bases.Resolve(it)
		it.projectFlask(base, t.Stats)
		if !found || key(base.TW) != key(t.Base) || base.Group != "jewel" && len(filters(it, base)) == 0 && !(smartGroup(base.Group) && len(it.affixes) > 0) {
			return Item{}, false
		}
	}
	return it, true
}

const directTrigger = "F8-double"

func frameMiss(reason string, direct bool) Card {
	title, key := "剪貼簿沒有更新", "PL"
	if direct {
		title, key = "F8  畫面查價", "F8 兩下"
	}
	msg := "無法確認選中物品"
	detail := "請讓物品說明完整顯示，再按 " + key
	switch reason {
	case "BRIDGE":
		msg = "畫面辨識未回應"
		detail = "請確認 Mac 查價程式已啟動"
	case "MODEL", "DIRECTML":
		msg = "DirectML 辨識不可用"
		detail = "請檢查 WindowsAgent 和 PP-OCR 服務"
	case "OCR_BUSY":
		msg = "畫面辨識忙碌中"
		detail = "請稍後再按 " + key
	case "OCR_PRESET":
		msg = "查價濾鏡不可用"
		detail = "請檢查 POE2 的 Rule 與 OCR 版本"
	case "OCR_EVIDENCE":
		msg = "辨識結果未通過驗證"
		detail = "畫面或模型資訊不符，已停止查價"
	case "READER":
		msg = "物品面板讀取失敗"
		detail = "請檢查 Mac 查價程式的影像處理環境"
	case "PROFILE":
		msg = "暫不支援這個畫面"
		detail = "需使用 2560 × 1440 繁中手柄介面"
	case "CAPTURE":
		msg = "無法取得當前畫面"
		detail = "請檢查 WindowsAgent 的擷取狀態"
	case "STALE":
		msg = "畫面已過期"
		detail = "請在物品上停留，重新按 " + key
	case "UNSURE":
		detail = "名稱、數量或物品條件不確定，請再試一次"
	case "RECIPE_ROW":
		msg = "配方選中列讀取不完整"
		detail = "等清單捲動停止後，再按 " + key
	case "RECIPE_TITLE":
		msg = "無法核對配方獎勵"
		detail = "請讓左側配方和右側物品說明都完整顯示"
	case "GEM_LEVEL":
		msg = "無法核對寶石等級"
		detail = "請展開右側等級說明，再按 " + key
	case "RECIPE_INDEX":
		msg = "配方獎勵沒有唯一的市集品項"
		detail = "請檢查查價字典是否支援此物品"
	case "FOCUS":
		msg = "遊戲已切換"
		detail = "已略過這次辨識"
	}
	return Card{Source: "畫面辨識 OCR", Title: title, Price: msg, Detail: detail, Note: "未送出物品查價", Notice: true}
}

func (e *Engine) readFrame(ctx context.Context, pid uint32, trigger, checkID string) (Item, string) {
	if pid == 0 || !(trigger == directTrigger && e.Config.DirectOCR || trigger == "timeout" && e.Config.TooltipOnTimeout) {
		return Item{}, "PROFILE"
	}
	// Exactly one frame belongs to an OCR check. Its existing random check
	// ID also identifies the bridge request, even if Windows rejects the
	// returned item. Unlogged checks still need a unique transport ID.
	if checkID == "" {
		var err error
		checkID, err = requestID()
		if err != nil {
			return Item{}, "BRIDGE"
		}
	} else if !recordID.MatchString(checkID) {
		return Item{}, "BRIDGE"
	}
	now := time.Now()
	req := frameRequest{checkID, now.Unix(), now.UnixMilli(), pid, e.Config.League, "tooltip", trigger}
	short, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	r, err := e.exchange(short, req.ID, req.At, req.League, req)
	if err != nil || len(r.Offers) != 0 || r.Total != 0 {
		return Item{}, "BRIDGE"
	}
	switch r.Error {
	case "":
	case "BRIDGE", "MODEL", "DIRECTML", "OCR_EVIDENCE", "OCR_BUSY", "OCR_PRESET", "READER", "PROFILE", "CAPTURE", "STALE", "UNSURE", "FOCUS", "MISSING", "RECIPE_ROW", "RECIPE_TITLE", "GEM_LEVEL":
		return Item{}, r.Error
	default:
		return Item{}, "UNSURE"
	}
	it, ok := r.Tooltip.observation(e.Bases, e.templates)
	if ok && (it.Rarity == "magic" || it.Rarity == "rare") {
		e.identifyJewel(&it, r.Tooltip.Stats)
		if base, found := e.Bases.Resolve(it); found && it.Rarity == "rare" && len(filters(it, base)) == 0 && !(smartGroup(base.Group) && len(it.affixes) > 0) {
			ok = false
		}
	}
	if ok && ((it.Rarity == "currency" && it.trial == nil && it.wombgift == nil) || it.Rarity == "unique" || it.Rarity == "gem") {
		var v Variant
		v, ok = e.variant(it)
		if !ok && r.Tooltip.Action == "recipe" {
			return Item{}, "RECIPE_INDEX"
		}
		if ok && (it.Rarity == "currency" || it.Rarity == "gem") && v.BaseTW != "" {
			it.Name, it.Base = v.BaseTW, v.BaseTW
		}
	}
	if !ok {
		return Item{}, "UNSURE"
	}
	it.itemKey = r.Tooltip.digest()
	it.location = r.Tooltip.Action
	it.visibleStats = r.Tooltip.Stats
	return it, ""
}
