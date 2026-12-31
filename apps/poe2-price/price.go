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
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

const displayTime = 80 * time.Second
const ocrNoticeTime = 4 * time.Second

type Settings struct {
	POE2Way          bool
	SmartPricing     bool
	PriceCache       bool
	League           string
	RadarSlug        string
	OfficialMarket   bool
	TooltipOnTimeout bool
	DirectOCR        bool
	MemoryTooltip    bool
	LogItems         bool
	LogQuotes        bool
}

func (s Settings) valid() bool {
	return len(s.League) > 0 && len(s.League) <= 100 && regexp.MustCompile("^[a-z0-9_-]{1,80}$").MatchString(s.RadarSlug)
}

type Card struct {
	way                                           *wayDisplay
	appraisal                                     *appraisalView
	tierReferenceID                               string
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
	wayMu      sync.Mutex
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
	Wombgift      *wombgiftSpec `json:"wombgift,omitempty"`
	Trial         *trialSpec    `json:"trial,omitempty"`
	GemLevel      int           `json:"gemLevel,omitempty"`
	Name          string        `json:"name,omitempty"`
	AnyCorruption bool          `json:"anyCorruption,omitempty"`
	ID            string        `json:"id"`
	At            int64         `json:"at"`
	League        string        `json:"league"`
	Base          string        `json:"base"`
	Rarity        string        `json:"rarity"`
	Corrupted     bool          `json:"corrupted"`
	Unidentified  bool          `json:"unidentified"`
	Filters       []Filter      `json:"filters"`
}
type Offer struct {
	Amount        float64
	Currency      string
	Extra         bool `json:"extra,omitempty"`
	OtherDomain   bool `json:"otherDomain,omitempty"`
	Repeat        bool `json:"repeat,omitempty"`
	Better        bool `json:"better,omitempty"`
	UnknownSeller bool `json:"unknownSeller,omitempty"`
}
type Response struct {
	Way       *wayQuote       `json:"way,omitempty"`
	Strategy  string          `json:"strategy,omitempty"`
	Window    int             `json:"window,omitempty"`
	Ranks     []int           `json:"ranks,omitempty"`
	NextStep  *appraisalStep  `json:"nextStep,omitempty"`
	Special   string          `json:"special,omitempty"`
	WeightsID string          `json:"weightsId,omitempty"`
	Ranking   []affixRank     `json:"ranking,omitempty"`
	Impact    *impactReceipt  `json:"impact,omitempty"`
	Plan      []appraisalStep `json:"plan,omitempty"`
	Reused    bool            `json:"reused,omitempty"`
	BusyRetry bool            `json:"busyRetry,omitempty"`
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
	return decodeMarketData(data, frame, false)
}

func decodeMarketData(data []byte, frame, smart bool) (Response, error) {
	var dest Response
	var fields struct {
		Total   *int
		Partial *bool
	}
	if json.Unmarshal(data, &dest) != nil || json.Unmarshal(data, &fields) != nil || dest.Cache != nil || dest.Plan != nil || dest.WeightsID != "" || dest.Ranking != nil || dest.Way != nil || dest.Impact != nil {
		return Response{}, errors.New("invalid reply encoding")
	}
	hasPrices := fields.Total != nil || fields.Partial != nil || dest.Offers != nil
	limit := 5
	if smart && dest.Strategy == buyerStrategy {
		limit = 10
	} else if dest.Strategy != "" || dest.NextStep != nil || dest.Ranks != nil || dest.Window != 0 || dest.Special != "" {
		return Response{}, errors.New("unexpected sampling metadata")
	}
	if dest.Error != "" {
		if hasPrices || dest.Tooltip != nil || dest.Wait < 0 {
			return Response{}, errors.New("mixed error response")
		}
	} else if frame {
		if dest.Tooltip == nil || hasPrices {
			return Response{}, errors.New("invalid observation response")
		}
	} else if dest.Tooltip != nil || fields.Total == nil || fields.Partial == nil || dest.Offers == nil || dest.Total < len(dest.Offers) || len(dest.Offers) > limit {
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
		msg := map[string]string{"LOGIN": "交易登入已失效", "LIMIT": "交易查詢暫時限流", "TRADE_BUSY": "本機交易查詢忙碌", "MARKET": "交易查詢失敗", "REQUEST": "查詢條件無效", "CHALLENGE": "交易網站需要驗證"}[r.Error]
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
	s := strings.Join(parts, "\n")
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

// On Windows a newly renamed response or a query being read can still be
// locked. Retry ERROR_SHARING_VIOLATION on the same operation, and also
// ERROR_ACCESS_DENIED on replacement. A remote reader can hold query.json
// across both retirement and the next publication. Bound delays at 455 ms
// for updates and 140 ms for reads. A caller deadline always wins.
// Never rerun a lookup, republish a successful rename or create a new ID.
func queryFileOp(ctx context.Context, phase, id string, op func() error) error {
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := op()
		if err == nil || os.IsNotExist(err) {
			return err
		}
		busy := runtime.GOOS == "windows" && (errors.Is(err, syscall.Errno(32)) ||
			phase == "publish" && errors.Is(err, syscall.Errno(5)))
		if !busy || attempt >= 8 {
			log.Printf("bridge %s failed request=%s attempts=%d busy=%t", phase, id, attempt, busy)
			return err
		}
		delay := time.Duration(attempt) * 5 * time.Millisecond
		if phase == "publish" || phase == "retire" {
			delay = min((5*time.Millisecond)<<(attempt-1), 150*time.Millisecond)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

func readReply(ctx context.Context, file, id string, limit int64) ([]byte, error) {
	var data []byte
	err := queryFileOp(ctx, "read", id, func() error {
		var err error
		data, err = boundedRead(file, limit)
		return err
	})
	return data, err
}

func (e *Engine) exchange(ctx context.Context, id string, at int64, league string, q any) (Response, error) {
	lock, prefix := &e.requestMu, ""
	if _, way := q.(wayRequest); way {
		lock, prefix = &e.wayMu, "way-"
	}
	lock.Lock()
	defer lock.Unlock()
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
	tmp := filepath.Join(e.Dir, prefix+"query.tmp")
	dest := filepath.Join(e.Dir, prefix+"query.json")
	if err = os.WriteFile(tmp, raw, 0600); err != nil {
		return none, err
	}
	defer os.Remove(tmp)
	if err = queryFileOp(ctx, "publish", id, func() error { return os.Rename(tmp, dest) }); err != nil {
		return none, err
	}
	// Defers run in reverse order. Retire our query before the response
	// so the bridge can see the outstanding reply without reopening a
	// query that Windows is trying to remove.
	file := filepath.Join(e.Dir, prefix+"offer-"+id+".json")
	defer queryFileOp(context.Background(), "retire", id, func() error { return os.Remove(file) })
	// A cancelled request still needs to retire its own file. Recheck
	// ownership on each attempt while the in-process request lock is held.
	defer queryFileOp(context.Background(), "retire", id, func() error {
		cur, err := boundedRead(dest, queryLimit)
		if err != nil || !bytes.Equal(cur, raw) {
			return err
		}
		return os.Remove(dest)
	})
	_, isCache := q.(cacheRequest)
	replyLimit := int64(4096)
	if ask, ok := q.(appraisalRequest); ok && ask.Impact {
		replyLimit = 16384
	}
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
			data, err := readReply(ctx, file, id, replyLimit)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return none, err
			}
			var r Response
			switch question := q.(type) {
			case wayRequest:
				r, err = decodeWayReply(data, question, time.Now())
			case Request:
				r, err = decodeReply(data, false)
				if err == nil && question.exactProperties() && !question.validPropertyReply(r, at) {
					return none, errors.New("incomplete property evidence")
				}
			case appraisalRequest:
				r, err = decodeAppraisalPlan(data)
				for _, step := range r.Plan {
					if !question.allowsBasis(step) {
						return none, errors.New("unverified visible comparison")
					}
				}
				if err == nil && r.Impact != nil && !question.Impact {
					return none, errors.New("unexpected impact receipt")
				}
				if err == nil && len(r.Plan) == 1 && r.Plan[0].Filters[0].Key == "ilvl" &&
					(!question.Advanced || question.Source != "clipboard" || question.Rarity == "unique" ||
						r.Plan[0].Filters[0].Min != question.Metrics["ilvl"]) {
					return none, errors.New("item level does not match the verified copy")
				}
			case appraisalRoundRequest:
				r, err = decodeAppraisalRound(data)
			case cacheRequest:
				err = json.Unmarshal(data, &r)
				if r.Cache == nil || r.Error != "" || r.Tooltip != nil || r.Offers != nil || r.Total != 0 || r.Plan != nil || r.Way != nil || r.Impact != nil {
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
