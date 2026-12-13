package poe2market

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/strictjson"
)

const tradeOrigin = "https://www.pathofexile.com"
const maxBody = 4 << 20

type provider struct {
	client  *http.Client
	mu      sync.Mutex
	blocked map[string]time.Time // accessed under the operation lock
}

func invalid() *failure  { return &failure{Status: 502, Code: "MARKET_INVALID_RESPONSE"} }
func rejected() *failure { return &failure{Status: 400, Code: "INVALID_INPUT"} }
func unavailable(err error) *failure {
	if errors.Is(err, context.DeadlineExceeded) {
		return &failure{Status: 504, Code: "MARKET_TIMEOUT"}
	}
	if errors.Is(err, context.Canceled) {
		return &failure{Status: 408, Code: "MARKET_CANCELED"}
	}
	return &failure{Status: 502, Code: "MARKET_UNAVAILABLE"}
}

func (p *provider) cooldown(bucket string) *failure {
	if d := time.Until(p.blocked[bucket]); d > 0 {
		return &failure{Status: 429, Code: "MARKET_RATE_LIMITED", RetryAfter: int((d + time.Second - 1) / time.Second)}
	}
	return nil
}

// GGG reports independent rolling windows for search, fetch and data.
// Reserve the full window if the last allowed call was spent. Never retry
// a rejected request in the background or switch identities.
func (p *provider) observeLimits(bucket string, response *http.Response) {
	h := response.Header
	now := time.Now()
	block := func(sec int) {
		if sec < 1 {
			return
		}
		until := now.Add(time.Duration(min(sec, 86400)) * time.Second)
		if until.After(p.blocked[bucket]) {
			p.blocked[bucket] = until
		}
	}
	if response.StatusCode == 429 {
		raw := h.Get("Retry-After")
		sec, err := strconv.Atoi(raw)
		if err != nil {
			if date, e := http.ParseTime(raw); e == nil {
				sec = int(date.Sub(now)/time.Second) + 1
			} else {
				sec = 60
			}
		}
		block(max(1, sec))
	}
	for _, rule := range strings.Split(h.Get("X-Rate-Limit-Rules"), ",") {
		prefix := "X-Rate-Limit-" + strings.TrimSpace(rule)
		limits := strings.Split(h.Get(prefix), ",")
		states := strings.Split(h.Get(prefix+"-State"), ",")
		for i := 0; i < min(len(limits), len(states)); i++ {
			limit, state := strings.Split(strings.TrimSpace(limits[i]), ":"), strings.Split(strings.TrimSpace(states[i]), ":")
			if len(limit) != 3 || len(state) != 3 || limit[1] != state[1] {
				continue
			}
			allowed, a := strconv.Atoi(limit[0])
			used, b := strconv.Atoi(state[0])
			window, c := strconv.Atoi(limit[1])
			penalty, d := strconv.Atoi(state[2])
			if d == nil {
				block(penalty)
			}
			if a == nil && b == nil && c == nil && allowed > 0 && used >= allowed {
				block(window)
			}
		}
	}
}

// Only internal code constructs paths and JSON for the fixed trade site.
// Do not echo response bodies or transport errors containing request URLs.
func (p *provider) request(ctx context.Context, bucket, path string, payload obj, out any) *failure {
	if f := p.cooldown(bucket); f != nil {
		return f
	}
	method := http.MethodGet
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return rejected()
		}
		method, body = http.MethodPost, bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, tradeOrigin+"/api/trade2/"+path, body)
	if err != nil {
		return rejected()
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "WindowsAgent/1.0 (contact: https://github.com/qoli/WindowsAgent)")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := p.client.Do(req)
	if err != nil {
		return unavailable(err)
	}
	defer res.Body.Close()
	p.observeLimits(bucket, res)
	switch res.StatusCode {
	case 200:
	case 400, 422:
		return &failure{Status: 400, Code: "MARKET_QUERY_REJECTED"}
	case 401, 403:
		return &failure{Status: 502, Code: "MARKET_ACCESS_DENIED"}
	case 429:
		return p.cooldown(bucket)
	default:
		return &failure{Status: 502, Code: "MARKET_HTTP_ERROR"}
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil {
		return unavailable(err)
	}
	if len(raw) > maxBody || !utf8.Valid(raw) || strictjson.Validate(raw) != nil || json.Unmarshal(raw, out) != nil {
		return invalid()
	}
	return nil
}
