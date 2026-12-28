package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const displayTime = 80 * time.Second
const ocrNoticeTime = 4 * time.Second

type Settings struct {
	SmartPricing     bool
	PriceCache       bool
	League           string
	RadarSlug        string
	OfficialMarket   bool
	TooltipOnTimeout bool
	DirectOCR        bool
	LogItems         bool
	LogQuotes        bool
}

func (s Settings) valid() bool {
	return len(s.League) > 0 && len(s.League) <= 100 && regexp.MustCompile("^[a-z0-9_-]{1,80}$").MatchString(s.RadarSlug)
}

type Card struct {
	appraisal                                     *appraisalView
	smartCache                                    bool
	unitD, subtotalD                              float64
	retrievedAt                                   string
	CachedFrom                                    string
	Shortcut                                      string
	Source, Title, Price, Detail, Note, Reference string
	Notice                                        bool
	Compact                                       bool
}

func pending(it Item) Card {
	return Card{Source: "剪貼簿", Title: it.title(), Price: "正在查價…", Detail: "已讀取物品，正在取得市場資料", Note: "查詢完成後顯示 80 秒"}
}
func hint(it Item, msg, why string) Card {
	return Card{Source: "查價提示", Title: it.title(), Price: msg, Detail: why, Note: "尚無可用的價格", Notice: true}
}

// All state transitions occur on the window thread. A late network result
// cannot redraw an older item or extend the lifetime of a later card.
type Session struct {
	Rarity  string
	Gen     uint64
	Active  bool
	Loading bool
	PID     uint32
	Window  uintptr
	Until   time.Time
	Card    Card
	cancel  context.CancelFunc
}

func (s *Session) clear() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.Active = false
	s.Loading = false
	s.Gen++
	s.Card = Card{}
}
func (s *Session) start(now time.Time, pid uint32, h uintptr, it Item) (uint64, context.Context) {
	s.clear()
	s.Active = true
	s.Loading = true
	s.PID = pid
	s.Window = h
	s.Rarity = it.Rarity
	s.Until = now.Add(24 * time.Second)
	s.Card = pending(it)
	ctx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
	s.cancel = cancel
	return s.Gen, ctx
}
func (s *Session) finish(now time.Time, gen uint64, result Card) bool {
	if !s.Active || !s.Loading || s.Gen != gen || !now.Before(s.Until) {
		return false
	}
	s.Card = result
	s.Loading = false
	s.Until = now.Add(displayTime)
	if result.Notice && result.Source == "畫面辨識 OCR" {
		s.Until = now.Add(ocrNoticeTime)
	}
	return true
}
func (s *Session) check(now time.Time, pid uint32, h uintptr) bool {
	if s.Active && (s.PID != pid || s.Window != h || !now.Before(s.Until)) {
		s.clear()
	}
	return s.Active
}

type Product struct {
	Name       string
	TW         string `json:"name_tw"`
	Base       string `json:"base_type"`
	BaseTW     string `json:"base_tw"`
	Kind       string
	Type       string
	Corrupted  bool
	Ex         float64 `json:"value_ex"`
	Div        float64 `json:"value_div"`
	Listings   int
	Confidence *float64
	TS         int64
	Windows    map[string][]json.RawMessage `json:"w"`
}
type Export struct {
	League string
	Latest int64 `json:"latest_ts"`
	Items  []Product
}

type Engine struct {
	queueMu    sync.Mutex
	requestMu  sync.Mutex
	Config     Settings
	Dir        string
	Bases      Catalog
	Variants   []Variant
	Jewels     jewelMods
	templates  modifierIndex
	exchangeMu sync.Mutex
	exchanges  map[string]*exchangeTable
	mu         sync.Mutex
	export     *Export
	fetched    time.Time
}

func (e *Engine) radar(ctx context.Context) (*Export, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.export != nil && time.Since(e.fetched) < 10*time.Minute {
		return e.export, nil
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://www.poe2-radar.abrdns.com/data/"+e.Config.RadarSlug+"/items.json", nil)
	if err != nil {
		return nil, err
	}
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", r.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 12<<20))
	if err != nil {
		return nil, err
	}
	var data Export
	if json.Unmarshal(raw, &data) != nil || len(data.Items) < 1 || data.League != e.Config.League || data.Latest <= 0 {
		return nil, errors.New("unexpected market export")
	}
	e.export = &data
	e.fetched = time.Now()
	return &data, nil
}
func (x *Export) match(it Item) (Product, int) {
	var p Product
	n := 0
	name, base := key(it.Name), key(it.Base)
	for _, q := range x.Items {
		if name != key(q.Name) && name != key(q.TW) {
			continue
		}
		if it.Rarity == "unique" {
			if !strings.HasPrefix(q.Type, "Unique") || q.Kind != "stash" || q.Corrupted != it.Corrupted || it.Name == it.Base {
				continue
			}
			if base != key(q.Base) && base != key(q.BaseTW) {
				continue
			}
		} else if q.Kind != "exchange" {
			continue
		}
		p = q
		n++
	}
	return p, n
}
func (x *Export) price(it Item, now time.Time) Card {
	p, n := x.match(it)
	if n == 0 {
		return hint(it, "沒有相符的行情", "未收錄此版本，或名稱、基底與汙染狀態不符")
	}
	if n != 1 {
		return hint(it, "無法確定版本", "找到多個行情，已略過估算")
	}
	at := time.Unix(p.TS, 0)
	if p.TS <= 0 || p.TS > x.Latest+300 || at.After(now.Add(5*time.Minute)) || now.Sub(at) > 48*time.Hour || p.Ex <= 0 || p.Div <= 0 || p.Ex >= 1e9 || p.Div >= 1e9 {
		return hint(it, "缺少近期報價", "來源沒有有效價格，或報價已超過 48 小時")
	}
	unit := fmtNum(p.Ex) + " 崇高石"
	if p.Div >= .001 {
		unit += "  ≈  " + fmtNum(p.Div) + " 神聖石"
	}
	c := Card{Title: it.title(), Price: unit, Source: "交換行情",
		unitD: p.Div, subtotalD: p.Div * float64(max(1, it.Stack)), retrievedAt: at.Format(time.RFC3339)}
	details := []string{}
	if it.Stack > 1 {
		c.Price = fmtNum(p.Ex*float64(it.Stack)) + " 崇高石"
		if p.Div*float64(it.Stack) >= .001 {
			c.Price += "  ≈  " + fmtNum(p.Div*float64(it.Stack)) + " 神聖石"
		}
		details = append(details, fmt.Sprintf("共 %d 個，每個 %s 崇高石", it.Stack, fmtNum(p.Ex)))
	} else if p.Kind == "stash" {
		c.Source = "傳奇估價"
		s := "未汙染"
		if p.Corrupted {
			s = "已汙染"
		}
		details = append(details, s)
		if p.Listings > 0 {
			details = append(details, fmt.Sprintf("%d 筆掛單", p.Listings))
		}
	} else {
		details = append(details, "每個")
	}
	if w := p.Windows["24h"]; len(w) > 0 && string(w[0]) != "null" {
		var ratio float64
		if json.Unmarshal(w[0], &ratio) == nil && math.Abs(ratio) < 100 {
			details = append(details, fmt.Sprintf("24h %+.1f%%", ratio*100))
		}
	}
	if p.Confidence != nil && *p.Confidence < .8 {
		details = append(details, "低信心")
	}
	c.Detail = strings.Join(details, "  ·  ")
	c.Note = "Radar  ·  " + at.Local().Format("01/02 15:04") + "  ·  " + x.League
	return c
}

type Request struct {
	Trial         *trialSpec `json:"trial,omitempty"`
	GemLevel      int        `json:"gemLevel,omitempty"`
	Name          string     `json:"name,omitempty"`
	AnyCorruption bool       `json:"anyCorruption,omitempty"`
	ID            string     `json:"id"`
	At            int64      `json:"at"`
	League        string     `json:"league"`
	Base          string     `json:"base"`
	Rarity        string     `json:"rarity"`
	Corrupted     bool       `json:"corrupted"`
	Unidentified  bool       `json:"unidentified"`
	Filters       []Filter   `json:"filters"`
}
type Offer struct {
	Amount   float64
	Currency string
	Extra    bool `json:"extra,omitempty"`
}
type Response struct {
	Plan      []appraisalStep `json:"plan,omitempty"`
	Reused    bool            `json:"reused,omitempty"`
	SampledAt int64           `json:"sampledAt,omitempty"`
	Cache     *cachedPrice
	ID        string
	League    string
	Total     int
	Examined  int `json:"examined,omitempty"`
	Offers    []Offer
	Partial   bool
	Error     string
	At        int64
	Wait      int
	Tooltip   *Tooltip
}

// Success is a complete typed payload. The zero values left by a missing
// field must not turn a bad response into permission to widen a search.
func decodeReply(data []byte, frame bool) (Response, error) {
	var dest Response
	var fields struct {
		Total   *int
		Partial *bool
	}
	if json.Unmarshal(data, &dest) != nil || json.Unmarshal(data, &fields) != nil || dest.Cache != nil || dest.Plan != nil {
		return Response{}, errors.New("invalid reply encoding")
	}
	hasPrices := fields.Total != nil || fields.Partial != nil || dest.Offers != nil
	if dest.Error != "" {
		if hasPrices || dest.Tooltip != nil || dest.Wait < 0 {
			return Response{}, errors.New("mixed error response")
		}
	} else if frame {
		if dest.Tooltip == nil || hasPrices {
			return Response{}, errors.New("invalid observation response")
		}
	} else if dest.Tooltip != nil || fields.Total == nil || fields.Partial == nil || dest.Offers == nil || dest.Total < len(dest.Offers) || len(dest.Offers) > 5 {
		return Response{}, errors.New("incomplete market response")
	}
	return dest, nil
}

var currencyNames = map[string]string{
	"exalted": "崇高石", "divine": "神聖石", "chaos": "混沌石", "regal": "富豪石", "alchemy": "點金石", "transmutation": "蛻變石", "transmute": "蛻變石", "augmentation": "增幅石", "aug": "增幅石", "vaal": "瓦爾寶珠", "alch": "點金石", "mirror": "魔鏡", "annul": "剝離石", "artificers": "工匠石", "chance": "機會石",
}

func currencyName(s string) string {
	if name := currencyNames[s]; name != "" {
		return name
	}
	return s
}
func (r Response) price(it Item, blurb string) Card {
	if r.Error != "" {
		msg := map[string]string{"LOGIN": "交易登入已失效", "LIMIT": "交易查詢暫時限流", "MARKET": "交易查詢失敗", "REQUEST": "查詢條件無效", "CHALLENGE": "交易網站需要驗證"}[r.Error]
		if msg == "" {
			msg = "暫時無法連線市場"
		}
		if r.Wait > 0 && r.Wait < 86400 {
			msg += fmt.Sprintf("，%d 秒後再試", r.Wait)
		}
		return hint(it, msg, blurb)
	}
	if r.Total == 0 && len(r.Offers) == 0 && !r.Partial {
		return hint(it, "這組條件沒有掛單", blurb)
	}
	if len(r.Offers) == 0 || len(r.Offers) > 5 || r.Total < len(r.Offers) {
		return hint(it, "無可用掛價", blurb)
	}
	for _, o := range r.Offers {
		if o.Amount <= 0 || o.Amount >= 1e10 || !validCurrency.MatchString(o.Currency) {
			return hint(it, "無效掛價", blurb)
		}
	}
	parts := summarize(r.Offers)
	const delim = "   ·   "
	s := strings.Join(parts, delim)
	if len(parts) > 3 || len(parts) > 1 && len([]rune(s)) > 43 {
		middle := (len(parts) + 1) / 2
		s = strings.Join(parts[:middle], delim) + "\n" + strings.Join(parts[middle:], delim)
	}
	note := fmt.Sprintf("官方市集  ·  取 %d / %d 筆  ·  非成交價", len(r.Offers), r.Total)
	if r.Partial {
		note += "  ·  樣本不全"
	}
	return Card{Source: "同類掛價", Title: it.title(), Price: s, Detail: blurb, Note: note}
}

var validCurrency = regexp.MustCompile("^[a-z0-9-]{1,38}$")

func requestID() (string, error) {
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return "", err
	}
	return hex.EncodeToString(id), nil
}

func (e *Engine) ask(ctx context.Context, q Request) (Response, error) {
	return e.exchange(ctx, q.ID, q.At, q.League, q)
}

func (e *Engine) exchange(ctx context.Context, id string, at int64, league string, q any) (Response, error) {
	e.requestMu.Lock()
	defer e.requestMu.Unlock()
	var none Response
	raw, err := json.Marshal(q)
	if err != nil {
		return none, err
	}
	const queryLimit = 16384
	if len(raw) > queryLimit {
		return none, errors.New("bridge query too large")
	}
	if ctx.Err() != nil {
		return none, ctx.Err()
	}
	tmp := filepath.Join(e.Dir, "query.tmp")
	dest := filepath.Join(e.Dir, "query.json")
	if err = os.WriteFile(tmp, raw, 0600); err != nil {
		return none, err
	}
	defer os.Remove(tmp)
	if err = os.Rename(tmp, dest); err != nil {
		return none, err
	}
	defer func() {
		if cur, err := boundedRead(dest, queryLimit); err == nil && bytes.Equal(cur, raw) {
			os.Remove(dest)
		}
	}()
	file := filepath.Join(e.Dir, "offer-"+id+".json")
	defer os.Remove(file)
	_, isCache := q.(cacheRequest)
	delay := 100 * time.Millisecond
	if isCache {
		delay = 45 * time.Millisecond
	}
	tick := time.NewTicker(delay)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return none, ctx.Err()
		case <-tick.C:
			data, err := boundedRead(file, 4096)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return none, err
			}
			var r Response
			switch question := q.(type) {
			case Request:
				r, err = decodeReply(data, false)
				if err == nil && question.Trial != nil && !question.Trial.validReply(r, at) {
					return none, errors.New("incomplete trial evidence")
				}
			case appraisalRequest:
				r, err = decodeAppraisalPlan(data)
			case appraisalRoundRequest:
				r, err = decodeAppraisalRound(data)
			case cacheRequest:
				err = json.Unmarshal(data, &r)
				if r.Cache == nil || r.Error != "" || r.Tooltip != nil || r.Offers != nil || r.Total != 0 || r.Plan != nil {
					return none, errors.New("invalid cache response")
				}
			default:
				_, frame := q.(frameRequest)
				r, err = decodeReply(data, frame)
			}
			if err != nil || r.ID != id || r.League != league || r.At < at-4 || r.At > time.Now().Unix()+5 {
				return none, errors.New("response mismatch")
			}
			return r, nil
		}
	}
}
func boundedRead(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(body)) > limit {
		return nil, errors.New("excess data")
	}
	return body, err
}
