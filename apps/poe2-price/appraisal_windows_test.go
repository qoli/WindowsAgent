package main

import (
	"flag"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/lxn/win"
)

var renderAppraisal = flag.Bool("render-appraisal", false, "write synthetic offscreen card PNGs beside the isolated test binary")

// The DIB is selected into a memory DC. This test neither creates a window
// nor touches the game, clipboard, input registration or display pixels.
func TestSmartOffscreen(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	now := time.Now()
	rates := map[string]float64{"exalted": .002814, "chaos": .04285, "regal": .002668, "vaal": .01405}
	plans := samplePlan(3)
	runs := []Response{
		{Total: 0, Offers: []Offer{}},
		{Total: 5, Offers: []Offer{{Amount: 1, Currency: "vaal"}, {Amount: 1, Currency: "chaos"}, {Amount: 2, Currency: "chaos"}, {Amount: 40, Currency: "exalted"}, {Amount: 1, Currency: "divine", Extra: true}}},
		{Total: 3902, Offers: sampleOffers("exalted", 1, 1, 1, 1, 2), Reused: true},
	}
	var v appraisalView
	for i, r := range runs {
		r.SampledAt = now.Add(-time.Duration(6*i+2) * time.Second).Unix()
		v.Rounds = append(v.Rounds, projectRound(plans[i], appraisalRoundRequest{ID: string(rune('a' + i)), Round: i + 1}, r, rates))
	}
	it := Item{Name: "測試樣本", Base: "綠寶石"}
	start := v.card(it, "", "")
	start.Source += "   ·   進階"
	writeTestBitmap(t, Session{Rarity: "rare", Card: start, Until: now.Add(displayTime)}, 111, "smart-jewel.png", now)
	if start.appraisal.SelectedRequestID != "b" {
		t.Fatal("dropped the mark roll")
	}
	loose := appraisalView{Rounds: []appraisalRound{v.Rounds[0], v.Rounds[2]}}
	loose.Rounds[1].Attempt = 2
	caution := loose.card(it, "", "")
	if !caution.Notice || caution.appraisal.SelectedRequestID != "" {
		t.Fatal("loose comparison valued")
	}
	writeTestBitmap(t, Session{Rarity: "rare", Card: caution, Until: now.Add(displayTime)}, 111, "smart-loose.png", now)
	v.Rounds[0].Detail = "力量 ≥ 14%  敏捷 ≥ 14%  智慧 ≥ 10%"
	v.Rounds[1].Detail = "力量 ≥ 13%  敏捷 ≥ 13%  智慧 ≥ 9%"
	v.Rounds[0].Change = "原值"
	v.Rounds[1].Change = "微調數值"
	v.Rounds[0] = projectRound(v.Rounds[0].appraisalStep, appraisalRoundRequest{ID: "a", Round: 1}, Response{Offers: append(sampleOffers("regal", 1, 1), sampleOffers("exalted", 1, 1, 1)...), Total: 899, SampledAt: now.Unix()}, rates)
	v.Rounds[1] = projectRound(v.Rounds[1].appraisalStep, appraisalRoundRequest{ID: "b", Round: 2}, Response{Error: "LIMIT", Wait: 11}, rates)
	v.Rounds = v.Rounds[:2]
	v.Reason = "LIMIT"
	c := v.card(Item{Name: "測試樣本", Base: "纏繞巨盔"}, "", "Radar  ·  1 蛻變石")
	c.Source += "   ·   F8 雙擊 OCR"
	writeTestBitmap(t, Session{Rarity: "unique", Card: c, Until: now.Add(displayTime)}, 85, "smart-limit.png", now)
	v.Rounds[0].Detail = strings.Repeat("強化技能的傷害≥40%  ", 4)
	v.Rounds[0].Price = "12 崇高石、13 點金石、17 混沌石、19 增幅石、10 神聖石"
	v.Rounds[0].LowD = 0
	v.Rounds[0].Reused = true
	v.Rounds = v.Rounds[:1]
	v.Reason = ""
	c = v.card(it, "", "")
	writeTestBitmap(t, Session{Rarity: "magic", Card: c, Until: now.Add(displayTime)}, 100, "smart-wrap.png", now)
	var weapon appraisalView
	for i, detail := range []string{
		"武器DPS≥123  暴擊傷害加成≥23%  攻擊元素傷害≥131%",
		"武器DPS≥115  暴擊傷害加成≥22%  攻擊元素傷害≥122%",
		"暴擊傷害加成≥22%  攻擊元素傷害≥122%",
	} {
		step := plans[i]
		step.Detail = detail
		step.Change = []string{"原值", "放寬數值", "不限武器DPS"}[i]
		offers := sampleOffers("divine", .02, .04296, .17184, .17184, 1)
		if i == 0 {
			offers = sampleOffers("divine", .1, .2148, .4296, 1, 2)
		}
		weapon.Rounds = append(weapon.Rounds, projectRound(step, appraisalRoundRequest{ID: string('a' + rune(i)), Round: i + 1},
			Response{Offers: offers, Total: []int{6, 13, 13}[i], SampledAt: now.Add(-time.Duration(2-i) * 4 * time.Second).Unix()},
			map[string]float64{"exalted": .002685}))
	}
	weaponCard := weapon.card(Item{Name: "測試樣本", Base: "複合弓"}, "", "")
	weaponCard.Source += "   ·   進階"
	writeTestBitmap(t, Session{Rarity: "magic", Card: weaponCard, Until: now.Add(displayTime)}, 111, "smart-weapon.png", now)
	exchange := Card{Title: "崇高石   × 31", Source: "通貨交易所   ·   剪貼簿", Price: "≈ 0.08723 D",
		Detail: "每個 0.002814 D   ·   1 D ≈ 355.37 個", Reference: "估值約 31 崇高石   ·   不含金幣手續費", Note: "poe.ninja   ·   00:17:28 讀取"}
	writeTestBitmap(t, Session{Rarity: "currency", Card: exchange, Until: now.Add(displayTime)}, 111, "smart-currency.png", now)
	legacy := Card{Title: "測試樣本", Source: "同類掛價   ·   進階", Price: "12 崇高石   ·   1 混沌石   ·   15 點金石\n20 增幅石   ·   10 神聖石",
		Detail: "物品等級 ≥ 82   ·   品質 ≥ 15%", Note: "官方市集  ·  取 5 / 53 筆  ·  非成交價"}
	writeTestBitmap(t, Session{Rarity: "normal", Card: legacy, Until: now.Add(displayTime)}, 100, "smart-legacy.png", now)
}

func TestSmartPriceAlignment(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	now := time.Now()
	v := appraisalView{Rounds: []appraisalRound{
		{RequestID: "a", Attempt: 1, Price: "≈ 0.21–1 D", Comparable: 5, Sampled: 5, Total: 6, SampledAt: now.Unix()},
		{RequestID: "b", Attempt: 2, Price: "≈ 1 E", Comparable: 5, Sampled: 5, Total: 10, SampledAt: now.Unix(), Reused: true},
	}}
	for i := range v.Rounds {
		v.Rounds[i].Change, v.Rounds[i].Detail = "原值", "閃電傷害≥12%"
	}
	card := v.card(Item{Name: "測試樣本", Base: "綠寶石"}, "", "")
	s := Session{Rarity: "rare", Card: card, Until: now.Add(displayTime)}
	for _, pct := range []int32{78, 85, 100, 111, 165} {
		// Inspect the rendered glyphs, not just the nominal GDI rectangles.
		img := writeTestBitmap(t, s, pct, "", now)
		c := canvas{pct: pct}
		edge := int(c.u(textRight))
		inkBounds := func(y, height int32) image.Rectangle {
			var bounds image.Rectangle
			for j := int(c.u(y)); j < int(c.u(y+height)); j++ {
				for x := int(c.u(textRight - 100)); x < img.Bounds().Max.X; x++ {
					p := img.RGBAAt(x, j)
					if p.R > 145 && p.G > 145 && p.B > 145 {
						bounds = bounds.Union(image.Rect(x, j, x+1, j+1))
					}
				}
			}
			if bounds.Empty() || bounds.Max.X < edge-int(c.u(6)) || bounds.Max.X > edge+1 {
				t.Fatalf("%d%%: no right-aligned text at y=%d, bounds=%v, expected edge=%d", pct, y, bounds, edge)
			}
			return bounds
		}
		y := int32(firstRow)
		for i, row := range v.Rounds {
			l := row.layout(i == 0)
			price := inkBounds(y, l.priceHeight)
			stamp := inkBounds(y+l.priceHeight, 27)
			if price.Dy() <= stamp.Dy() || price.Dy() < int(c.u(l.priceSize*3/5)) {
				t.Fatalf("%d%%: price shrank: %v vs %v", pct, price, stamp)
			}
			y += l.height()
		}
		inkBounds(y+3, 43)
	}
}

func TestTrialOffscreen(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	now := time.Now()
	for _, example := range []struct {
		raw, file string
		total     int
		offers    []Offer
	}{
		{coinText, "trial-coin.png", 3235, append(sampleOffers("regal", 1), sampleOffers("exalted", 1, 1, 1, 1)...)},
		{ultimatumText, "trial-ultimatum.png", 348, sampleOffers("exalted", 1, 1, 1, 2, 2)},
	} {
		e := trialEngine(t)
		it, ok := parseItem(example.raw)
		if !ok {
			t.Fatal("trial sample")
		}
		request := e.plan(it)[0].request
		request.ID = "trial"
		card := propertyQuote(it, request, Response{SampledAt: now.Unix(), Total: example.total, Examined: 5, Offers: example.offers}, map[string]any{"rates": map[string]float64{"exalted": .0025, "regal": .0022}})
		card.Source += "   ·   剪貼簿"
		writeTestBitmap(t, Session{Rarity: it.Rarity, Card: card, Until: now.Add(displayTime)}, 111, example.file, now)
	}
}

func TestSmartReferenceSides(t *testing.T) {
	for _, tc := range [][3]string{
		{"Radar  ·  1 崇高石", "Radar", "1 崇高石"},
		{"Radar   1 崇高石   ·   12/28 01:15", "Radar  ·  12/28 01:15", "1 崇高石"},
		{"估值約 31 崇高石   ·   不含金幣手續費", "不含金幣手續費", "估值約 31 崇高石"},
		{"快取  ·  12/28 01:15  ·  ≈ 1 D", "快取  ·  12/28 01:15", "≈ 1 D"},
		{"Radar 更新於 12/28 01:15", "Radar 更新於 12/28 01:15", ""},
	} {
		if left, right := referenceParts(tc[0]); left != tc[1] || right != tc[2] {
			t.Errorf("%s: left %q right %q", tc[0], left, right)
		}
	}
}

func writeTestBitmap(t *testing.T, s Session, pct int32, name string, now time.Time) *image.RGBA {
	t.Helper()
	c := canvas{dc: win.CreateCompatibleDC(0), pct: pct}
	if c.dc == 0 {
		t.Fatal("memory DC")
	}
	defer win.DeleteDC(c.dc)
	w, h := dimensions(s)
	w, h = c.u(w), c.u(h)
	var pixels unsafe.Pointer
	var header win.BITMAPINFOHEADER
	header.BiSize = uint32(unsafe.Sizeof(header))
	header.BiWidth, header.BiHeight = w, -h
	header.BiPlanes, header.BiBitCount, header.BiCompression = 1, 32, win.BI_RGB
	bmp := win.CreateDIBSection(c.dc, &header, win.DIB_RGB_COLORS, &pixels, 0, 0)
	if bmp == 0 || pixels == nil {
		t.Fatal("DIB allocation")
	}
	defer win.DeleteObject(win.HGDIOBJ(bmp))
	prev := win.SelectObject(c.dc, win.HGDIOBJ(bmp))
	defer win.SelectObject(c.dc, prev)
	c.draw(s, now)
	if !win.GdiFlush() {
		t.Fatal("GDI flush failed")
	}
	raw := unsafe.Slice((*byte)(pixels), int(w*h)*4)
	out := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	ink := 0
	for i := 0; i < len(raw); i += 4 {
		out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = raw[i+2], raw[i+1], raw[i], 255
		if raw[i] > 150 && raw[i+1] > 150 && raw[i+2] > 150 {
			ink++
		}
	}
	if ink < 1000 {
		t.Fatal("expected visible text in offscreen card")
	}
	t.Logf("%s %dx%d ink=%d", name, w, h, ink)
	if !*renderAppraisal || name == "" {
		return out
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(filepath.Dir(exe), name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(f, out)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	return out
}
