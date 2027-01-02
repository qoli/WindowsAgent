package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/locator"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

var stepID = regexp.MustCompile(`^(jr_[0-9]{8}_[a-f0-9]{32})/([1-9][0-9]*)/([a-z0-9_-]+)(?:/([1-9][0-9]*))?$`)

type labFrame struct {
	Journal  string          `json:"journal"`
	SHA      string          `json:"sha256"`
	Sequence int64           `json:"sequence"`
	Request  json.RawMessage `json:"request,omitempty"`
}

// Read only the requested journal, stopping at the matching step. Trace
// ordinals count calls of the same tool, not the drag endpoint index.
func (e episode) lookupStep(ctx context.Context, parts []string) (labFrame, error) {
	var frame labFrame
	f, err := e.open("events.jsonl")
	if err != nil {
		return frame, err
	}
	defer f.Close()
	want := 1
	if parts[4] != "" {
		want, err = strconv.Atoi(parts[4])
		if err != nil {
			return frame, err
		}
	}
	var pinned labFrame
	var pinnedID string
	calls := 0
	scan := bufio.NewScanner(f)
	scan.Buffer(nil, 32<<20)
	for scan.Scan() {
		if ctx.Err() != nil {
			return frame, ctx.Err()
		}
		var row struct {
			Event string
			Data  json.RawMessage
		}
		if err := json.Unmarshal(scan.Bytes(), &row); err != nil {
			return frame, err
		}
		// Other event types may have string payloads or non-image frame fields.
		if row.Event != "inference.start" && row.Event != "locator.start" && row.Event != "turn" {
			continue
		}
		var d struct {
			ID, Stage string
			Request   json.RawMessage
			Frame     labFrame
			Turn      struct {
				ID        string
				Frame     labFrame
				Locations []struct{ Request json.RawMessage }
			}
		}
		if err := json.Unmarshal(row.Data, &d); err != nil {
			return frame, err
		}
		if row.Event == "inference.start" && strings.HasSuffix(d.ID, "-"+parts[2]) {
			pinnedID, pinned = d.ID, d.Frame
			if d.Stage == parts[3] {
				calls++
				if calls == want {
					frame = d.Frame
					break
				}
			}
		}
		// Live may have emitted the locator call but not the completed turn.
		if row.Event == "locator.start" && pinnedID != "" && d.ID == pinnedID {
			var req struct{ Tool string }
			if json.Unmarshal(d.Request, &req) == nil && req.Tool == parts[3] {
				calls++
				if calls == want {
					frame = pinned
					if req.Tool == locator.Object {
						frame.Request = d.Request
					}
					break
				}
			}
		}
		if row.Event != "turn" || !strings.HasSuffix(d.Turn.ID, "-"+parts[2]) {
			continue
		}
		for _, loc := range d.Turn.Locations {
			var req struct{ Tool string }
			if json.Unmarshal(loc.Request, &req) != nil || req.Tool != parts[3] {
				continue
			}
			want--
			if want == 0 {
				frame = d.Turn.Frame
				if req.Tool == locator.Object {
					frame.Request = loc.Request
				}
				break
			}
		}
		break
	}
	if err := scan.Err(); err != nil {
		return frame, err
	}
	if !digest.MatchString(frame.SHA) {
		return frame, errors.New("step unavailable")
	}
	frame.Journal = parts[1]
	return frame, nil
}

// Invert Journal.picture's row and channel order. PNG omits the unused X
// byte, so hash the reconstructed worker payload independently.
func labSample(f io.ReadSeeker) (*evidencereader.Sample, error) {
	cfg, err := png.DecodeConfig(f)
	if err != nil || cfg.Height < 1 || cfg.Width < 1 || cfg.Width > videocapture.MaxNativePixels/cfg.Height {
		return nil, errors.New("invalid PNG dimensions")
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	src, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	img := image.NewNRGBA(src.Bounds())
	draw.Draw(img, img.Bounds(), src, image.Point{}, draw.Src)
	p := new(evidencereader.Sample)
	p.Width, p.Height = cfg.Width, cfg.Height
	p.Pixels = make([]byte, len(img.Pix))
	for y := range p.Height {
		row := img.Pix[y*img.Stride : (y+1)*img.Stride]
		dst := p.Pixels[(p.Height-y-1)*img.Stride:]
		for x := 0; x < len(row); x += 4 {
			dst[x], dst[x+1], dst[x+2], dst[x+3] = row[x+2], row[x+1], row[x], 255
		}
	}
	p.SHA256 = fmt.Sprintf("%x", sha256.Sum256(p.Pixels))
	return p, nil
}

type locatorLab struct {
	library *library
	workers locator.Workers
	mu      sync.Mutex
	idle    *time.Timer
}

func (l *locatorLab) serve(w http.ResponseWriter, r *http.Request) {
	parts := stepID.FindStringSubmatch(r.URL.Query().Get("step"))
	if parts == nil {
		http.Error(w, "請輸入完整的 Journal step ID", 400)
		return
	}
	lib := l.library
	lib.Lock()
	lib.ensureIndex()
	i, ok := lib.byKey[parts[1]]
	var e episode
	if ok {
		e = lib.items[i]
	}
	lib.Unlock()
	if !ok {
		http.Error(w, "找不到 Journal", 404)
		return
	}
	frame, err := e.lookupStep(r.Context(), parts)
	if err != nil {
		http.Error(w, "無法讀取此步驟的影像紀錄", 404)
		return
	}
	f, err := e.open(filepath.Join("pixels", frame.SHA+".png"))
	if err != nil {
		http.Error(w, "此步驟的原圖尚未保存或已遺失", 404)
		return
	}
	defer f.Close()
	if r.Method != http.MethodPost {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(frame)
		return
	}
	if r.Header.Get("Content-Type") != "application/json" || r.URL.Query().Get("frame") != frame.SHA {
		http.Error(w, "請重新載入步驟", 400)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil {
		http.Error(w, "請求過大或無法讀取", 400)
		return
	}
	req, err := (locator.Tools{locator.Object}).Parse(string(data))
	if err != nil {
		http.Error(w, err.Error()+" · 請檢查 locate-object 參數", 400)
		return
	}
	if l.workers.Root == "" {
		http.Error(w, "未設定定位器目錄 -locator-root", 503)
		return
	}
	if !l.mu.TryLock() {
		http.Error(w, "定位器忙碌中，請稍後再試", 429)
		return
	}
	defer l.mu.Unlock()
	p, err := labSample(f)
	if err != nil {
		http.Error(w, "原圖格式或尺寸無效", 422)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	if l.idle != nil {
		l.idle.Stop()
	}
	defer func() {
		var timer *time.Timer
		timer = time.AfterFunc(90*time.Second, func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.idle == timer {
				l.workers.Close()
				l.idle = nil
			}
		})
		l.idle = timer
	}()
	start := time.Now()
	result, err := l.workers.Detect(ctx, p, req)
	if err != nil {
		log.Printf("locator test: %v", err)
		http.Error(w, "定位器執行失敗，請檢查 SAM3 和 DINO 環境", 502)
		return
	}
	x, y, err := req.Resolve(&result, p.Width, p.Height)
	out := map[string]any{"request": req, "result": result, "elapsedMs": time.Since(start).Milliseconds(), "frame": frame.SHA}
	var miss locator.Miss
	if errors.As(err, &miss) {
		out["failure"] = miss.Error()
	} else if err != nil {
		http.Error(w, "定位結果無效", 502)
		return
	} else {
		out["point"] = map[string]int{"x": x, "y": y}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}
