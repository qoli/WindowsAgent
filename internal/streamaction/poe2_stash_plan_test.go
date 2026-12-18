package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/puredecision"
	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type plannedPoint struct {
	Index, Row, Column, X, Y, Width, Height, Similarity, ClassGap, SizeGap int
	PredictedClass                                                         string
}

func loadStashPlan(t *testing.T) *scriptpackage.Package {
	t.Helper()
	path, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/stash-plan")
	p, err := scriptpackage.Load(path, "poe2/stash-plan")
	if err != nil {
		t.Fatal(err)
	}
	if err := puredecision.Validate(p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPoE2StashModel(t *testing.T) {
	p := loadStashPlan(t)
	for _, layout := range []string{"CURRENCY", "GEMS_VISIBLE", "SOCKETABLES", "QUAD", "NORMAL"} {
		n := 144
		if layout == "NORMAL" {
			n++
		}
		invalid := make([]any, n)
		for i := range invalid {
			invalid[i] = -1
		}
		if _, err := puredecision.Run(context.Background(), p, snapshotObject{"layout": layout, "profiles": invalid}); err == nil {
			t.Fatal("unexpected layout or length", layout)
		}
	}
	// A four-row icon straddles the two quad observations. The nearby
	// signatures exercise the small colour vectors and the final cell.
	v := make([]any, 576)
	for i := range v {
		v[i] = -1
	}
	for i, code := range []int{0, 0x100206, 0x1000, 0xf0038, 0x600080, 3, 0x6181c, 0} {
		v[10*24+22+i/2*24+i%2] = code
	}
	v[0], v[24], v[1], v[25] = int64(0x145023fff83f0), int64(0x155557fffbfff), int64(0x55153fff9ffc), int64(0xaaaabfffffff)
	v[574], v[575] = -2, int64(0x807fffbfff)
	out, err := puredecision.Run(context.Background(), p, snapshotObject{"layout": "QUAD", "profiles": v})
	if err != nil {
		t.Fatal(err)
	}
	var result struct{ Origins []plannedPoint }
	if err = json.Unmarshal(out, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Origins) != 5 {
		t.Fatalf("unexpected plan %s", out)
	}
	for i, label := range []string{"生命藥劑", "魔力藥劑", "弓", "UNKNOWN", "戒指"} {
		x := result.Origins[i]
		if x.PredictedClass != label || x.Index != []int{1, 2, 263, 575, 576}[i] || x.Width != []int{1, 1, 2, 0, 1}[i] || x.Height != []int{2, 2, 4, 0, 1}[i] {
			t.Fatalf("wrong origin %d %+v", i, x)
		}
	}
	v[0] = int64(1 << 50)
	if _, err = puredecision.Run(context.Background(), p, snapshotObject{"layout": "QUAD", "profiles": v}); err == nil {
		t.Fatal("accepted oversized profile")
	}
}

func emptyDetails() [][]int64 {
	v := make([][]int64, 144)
	for i := range v {
		v[i] = []int64{}
	}
	return v
}

func TestPoE2StashModelColumns(t *testing.T) {
	p := loadStashPlan(t)
	for _, test := range []string{"valid", "short", "missing", "orphan", "unknown", "range", "quad"} {
		t.Run(test, func(t *testing.T) {
			d := emptyDetails()
			// Deliberately omit all silhouette bits from the cross. Only
			// the sampled columns identify the two small icons.
			d[0] = []int64{0xf80ffefe0f80, 0x800000e0180}
			d[12] = []int64{0xffffffffffff, 0}
			d[143] = []int64{0x6ff7ffffcff8, 0x724cf10}
			v := make([]int, 144)
			for i := range v {
				if len(d[i]) == 0 {
					v[i] = -1
				}
			}
			layout := "NORMAL"
			switch test {
			case "short":
				d = d[:143]
			case "missing":
				d[12] = []int64{}
			case "orphan":
				d[3] = d[0]
			case "unknown":
				v[12] = -2
			case "range":
				d[12][1] = 1 << 48
			case "quad":
				layout = "QUAD"
				v = make([]int, 576)
			}
			raw, err := json.Marshal(snapshotObject{"layout": layout, "profiles": v, "details": d})
			if err != nil {
				t.Fatal(err)
			}
			var in snapshotObject
			if err = json.Unmarshal(raw, &in); err != nil {
				t.Fatal(err)
			}
			out, err := puredecision.Run(context.Background(), p, in)
			if test != "valid" {
				if err == nil {
					t.Fatal("accepted invalid details")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var res struct {
				Model, Sampling string
				Origins         []plannedPoint
			}
			if err = json.Unmarshal(out, &res); err != nil {
				t.Fatal(err)
			}
			if res.Model != "poe2-cross-knn-v3" || res.Sampling != "CROSS_AND_COLUMNS" || len(res.Origins) != 2 {
				t.Fatalf("unexpected output %s", out)
			}
			for i, point := range res.Origins {
				if point.Width != 1 || point.Height != 2-i || point.Index != []int{1, 144}[i] || point.PredictedClass != []string{"生命藥劑", "戒指"}[i] || point.Similarity != 1000 {
					t.Fatalf("unexpected prediction %+v", point)
				}
			}
		})
	}
}

func TestPoE2StashModelPackedSmallItems(t *testing.T) {
	// The public icon features of these two rings and six loose stacks
	// resemble a single tower shield when scored by rectangle area.
	icons := [][3]int64{
		{0x3a4513ffe7ffc, 0x7fcffcffc1fc, 0x7406081e007c},
		{0x115d53fffbfff, 0x7fcfff7ff1fe, 0x6821b44c186},
		{0x20ab01fffeffe, 0x3f8fffffeff8, 0x1e004130ea88},
		{0xb70f07ff0bfc, 0x670fe7f0f80, 0x103e3f0f80},
		{0x155543ffffffe, 0x7ffffffff1fe, 0x79f6ff001182},
		{0x55545fff7fff, 0x7ff7feffc7f0, 0x66507a704300},
		{0x807fffbfff, 0xffcffffff1ff, 0x4384000020a2},
		{0x5000fff7fff, 0x3fc3fe3fc3f8, 0x14003a234000},
	}
	p := loadStashPlan(t)
	for _, noise := range []int64{0, 1} {
		codes, details := make([]any, 144), make([]any, 144)
		for i := range codes {
			codes[i], details[i] = -1, []any{}
		}
		for i, icon := range icons {
			k := i/2*12 + i%2
			codes[k], details[k] = icon[0], []any{icon[1] ^ noise, icon[2]}
		}
		out, err := puredecision.Run(context.Background(), p, snapshotObject{"layout": "NORMAL", "profiles": codes, "details": details})
		if err != nil {
			t.Fatal(err)
		}
		var plan struct{ Origins []plannedPoint }
		if err = json.Unmarshal(out, &plan); err != nil {
			t.Fatal(err)
		}
		if len(plan.Origins) != len(icons) {
			t.Fatalf("merged items with noise %d: %s", noise, out)
		}
		for i, point := range plan.Origins {
			label := "可堆疊通貨"
			if i == 0 || i == 6 {
				label = "戒指"
			}
			if point.Index != 1+i/2*12+i%2 || point.Width != 1 || point.Height != 1 || point.PredictedClass != label {
				t.Fatalf("incorrect packed origin with noise %d: %+v", noise, point)
			}
		}
	}
}

type planCaller struct {
	*stashCaller
	model           *scriptpackage.Package
	plans, measured int
	landing         []string
}

func (c *planCaller) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	switch id {
	case "poe2/stash-plan":
		c.plans++
		if c.moves != 0 || c.copies != 0 || c.plans != 1 {
			return nil, errors.New("plan must precede all input")
		}
		if c.fault == "service" {
			return nil, errors.New("model invocation failed")
		}
		if c.fault == "incomplete" {
			return json.RawMessage(`{"model":"poe2-cross-knn-v3","sampling":"CROSS","origins":[]}`), nil
		}
		if c.fault == "sampling" {
			return json.RawMessage(`{"model":"poe2-cross-knn-v3","sampling":"CROSS_AND_COLUMNS","origins":[]}`), nil
		}
		return puredecision.Run(ctx, c.model, in)
	case "poe2/stash-footprint":
		c.measured++
		return json.Marshal(snapshotObject{"width": 1, "height": 1, "capturedAt": fmt.Sprintf("2026-01-01T00:00:03.%03dZ", c.measured), "processId": 7})
	case "poe2/stash-move":
		if c.plans != 1 {
			return nil, errors.New("input before plan")
		}
		if fmt.Sprint(in["y"]) != "1136" {
			c.landing = append(c.landing, fmt.Sprintf("%v,%v", in["x"], in["y"]))
		}
	}
	raw, err := c.stashCaller.Call(ctx, id, in)
	if err != nil {
		return nil, err
	}
	if id == "poe2/stash-copy" {
		if c.fault == "no-update" && c.copies == 2 {
			return raw, nil
		}
		if c.fault == "merged-no-update" && c.copies == 2 {
			return json.RawMessage(`{"status":"NO_UPDATE"}`), nil
		}
		if c.fault == "merged-different" && c.copies == 2 {
			return json.Marshal(snapshotObject{"status": "FRESH", "fields": []string{"項鍊", "普通", "Sample", "-"}})
		}
		return json.Marshal(snapshotObject{"status": "FRESH", "fields": []string{"戒指", "普通", "Sample", "-"}})
	}
	if id != "poe2/stash-grid" {
		return raw, nil
	}
	var obs snapshotObject
	if err = json.Unmarshal(raw, &obs); err != nil {
		return nil, err
	}
	cells := obs["cells"].([]any)
	if in["profiles"] == true {
		if c.sweeps != 1 {
			return nil, errors.New("repeated inference")
		}
		codes := make([]any, len(cells))
		for i := range codes {
			codes[i] = -1
		}
		codes[0], codes[1] = int64(0x807fffbfff), int64(0x807fffbfff)
		if strings.HasPrefix(c.fault, "merged") {
			// The model sees a belt. Live copies reveal two distinct rings.
			codes[0], codes[1] = 0x1ff5ffc, 0x1fff9fff
		}
		times := []string{"2026-01-01T00:00:02.123Z"}
		switch c.fault {
		case "shape-only":
			// Equal class distance to two different 1x1 prototypes.
			codes[1] = 0xf00600
		case "details", "wrong-class", "bad-details":
			d := emptyDetails()
			d[0] = []int64{0x6ff7ffffcff8, 0x724cf10}
			d[1] = d[0]
			if c.fault == "wrong-class" {
				d[1] = []int64{0xe00e67e1fb, 0x2212001}
			} else if c.fault == "bad-details" {
				d = d[:143]
			}
			obs["details"] = d
		case "empty":
			codes[0], codes[1], times = -1, -1, []string{}
		case "missing":
			codes = codes[:len(codes)-1]
		case "stale-profile":
			times[0] = "2026-01-01T00:00:02Z"
		case "late-profile":
			times[0] = "2026-01-01T00:00:04.001Z"
		case "contradiction":
			codes[1] = -1
		}
		obs["profiles"], obs["profileTimes"] = codes, times
	}
	for i, slot := range cells {
		state := "EMPTY"
		if i < 2 && c.fault != "empty" {
			state = "OCCUPIED"
		}
		if (i == 1 && (c.fault == "uncertain" || c.fault == "merged-unknown")) || (i == 0 && c.fault == "merged-unknown-source") {
			state = "UNKNOWN"
		}
		slot.(snapshotObject)["state"] = state
	}
	return json.Marshal(obs)
}

func TestPoE2StashPlannedScan(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(root, "stash-scan"))
	if err != nil {
		t.Fatal(err)
	}
	model := loadStashPlan(t)
	move, err := pointeraction.Load(filepath.Join(root, "stash-move"))
	if err != nil {
		t.Fatal(err)
	}
	copyPkg, err := inputaction.Load(filepath.Join(root, "stash-copy"))
	if err != nil {
		t.Fatal(err)
	}
	faults := map[string]string{"service": "model invocation failed", "missing": "Incomplete stash profiles", "contradiction": "disagrees", "stale-profile": "Stale stash profiles", "late-profile": "Stale stash sweep", "incomplete": "Incomplete stash plan", "unbound": "schema", "gems": "schema", "currency": "schema", "copy": "schema", "foreign": "foreign clipboard"}
	faults["sampling"] = "Stash model sampling mismatch"
	faults["bad-details"] = "Invalid stash column samples"
	for _, test := range []string{"success", "grid", "empty", "uncertain", "merged", "merged-different", "merged-no-update", "merged-unknown", "merged-unknown-source",
		"service", "missing", "contradiction", "stale-profile", "late-profile", "incomplete", "unbound", "currency", "gems", "copy", "foreign", "no-update", "details", "wrong-class", "bad-details", "sampling", "shape-only"} {
		t.Run(test, func(t *testing.T) {
			c := &planCaller{stashCaller: &stashCaller{move: move, copyPkg: copyPkg, fault: test}, model: model}
			inputs := snapshotObject{"layout": "NORMAL", "mode": "ITEMS", "modifier": "CTRL", "expectedProcessId": 7, "maxProbes": 8, "expectedTab": snapshotObject{"index": 1, "count": 4}, "extentPolicy": "ML_GRID"}
			switch test {
			case "unbound":
				delete(inputs, "expectedTab")
			case "gems":
				inputs["layout"] = "GEMS_VISIBLE"
			case "copy":
				inputs = snapshotObject{"layout": "NORMAL", "mode": "COPY", "modifier": "CTRL", "extentPolicy": "ML_GRID"}
			case "grid", "currency":
				inputs = snapshotObject{"layout": "NORMAL", "mode": "GRID", "extentPolicy": "ML_GRID"}
				if test == "currency" {
					inputs["layout"] = "CURRENCY"
				}
			}
			rep := &fixtureReporter{}
			waits := map[time.Duration]int{}
			out, err := (Runner{Sleep: func(ctx context.Context, d time.Duration) error {
				waits[d]++
				return ctx.Err()
			}}).Run(context.Background(), pkg, inputs, c, rep)
			if test == "success" && (waits[90*time.Millisecond] != 2 || waits[60*time.Millisecond] != 0 || waits[140*time.Millisecond] != 0) {
				t.Fatal("normal single-cell copies did not receive their hover interval", waits)
			}
			if failure := faults[test]; failure != "" {
				if err == nil || !strings.Contains(err.Error(), failure) {
					t.Fatalf("want %s, got %v", failure, err)
				}
				if test == "foreign" && (c.copies != 1 || !c.parked || c.measured != 0) {
					t.Fatal("unexpected recovery of failed child")
				}
				if test != "late-profile" && test != "foreign" && c.moves != 0 {
					t.Fatal("unexpected input after failure")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				ExtentPolicy, Result string
				Copied               int
				Cells                []struct {
					MLExtent     bool
					ItemClass    string
					ClassWitness int
				}
				LandingPlan struct {
					Sampling string
					Points   []plannedPoint
				}
			}
			if err = json.Unmarshal(out, &result); err != nil {
				t.Fatal(err)
			}
			if c.plans != 1 || c.sweeps != 2 || result.ExtentPolicy != "ML_GRID" {
				t.Fatal("incomplete evidence")
			}
			points := result.LandingPlan.Points
			wantSampling := "CROSS"
			if test == "details" || test == "wrong-class" {
				wantSampling = "CROSS_AND_COLUMNS"
			}
			if result.LandingPlan.Sampling != wantSampling {
				t.Fatal("unexpected sampling", result.LandingPlan.Sampling)
			}
			if test == "grid" || test == "empty" {
				if c.moves != 0 || c.copies != 0 || c.measured != 0 || test == "grid" && len(points) != 2 || test == "empty" && len(points) != 0 {
					t.Fatal("read-only plan violated")
				}
				return
			}
			if c.copies != 2 || fmt.Sprint(c.landing) != "[58,203 128,203]" || !c.parked {
				t.Fatal("unexpected copy path", c.landing, c.copies)
			}
			if test == "no-update" {
				if result.Result != "PARTIAL" || result.Copied != 1 || c.measured != 1 || result.Cells[1].MLExtent {
					t.Fatal("stale header was trusted")
				}
				return
			}
			if strings.HasPrefix(test, "merged") {
				if len(points) != 1 || points[0].PredictedClass != "腰帶" || points[0].Width != 2 || result.Cells[0].MLExtent || result.Cells[1].MLExtent || result.Cells[0].ClassWitness != 0 {
					t.Fatal("prediction overrode independent observations", points)
				}
				witness, classEvents := 0, 0
				for _, payload := range rep.payloads {
					if strings.Contains(string(payload), `"CLASS_GRID"`) {
						classEvents++
					}
				}
				if test == "merged" {
					witness = 1
				}
				if c.measured != 2-witness || result.Cells[1].ClassWitness != witness || classEvents != witness {
					t.Fatal("incorrect singleton proof", c.measured, result.Cells[1], classEvents)
				}
				wantWaits := 1
				if strings.HasPrefix(test, "merged-unknown") {
					wantWaits = 0
				}
				if waits[140*time.Millisecond] != wantWaits {
					t.Fatal("unexpected wait for uncovered cell", waits)
				}
				if test == "merged-no-update" {
					if result.Result != "PARTIAL" || result.Copied != 1 || result.Cells[1].ItemClass != "" {
						t.Fatal("missing second header was trusted")
					}
					return
				}
			}
			wantClass := "戒指"
			if test == "merged-different" {
				wantClass = "項鍊"
			}
			if result.Result != "COMPLETE" || result.Copied != 2 || result.Cells[0].ItemClass != "戒指" || result.Cells[1].ItemClass != wantClass {
				t.Fatal("lost copied results")
			}
			if strings.HasPrefix(test, "merged") {
				return
			}
			wantMeasure := test == "uncertain" || test == "wrong-class"
			if !result.Cells[0].MLExtent || result.Cells[1].MLExtent == wantMeasure || c.measured != map[bool]int{false: 0, true: 1}[wantMeasure] {
				t.Fatal("wrong proof for extent")
			}
			label := "戒指"
			if test == "wrong-class" {
				label = "項鍊"
			}
			if test == "shape-only" {
				label = "UNKNOWN"
			}
			sizeProofs := 0
			for _, payload := range rep.payloads {
				var event struct{ Phase string }
				if err = json.Unmarshal(payload, &event); err != nil {
					t.Fatal(err)
				}
				if event.Phase == "ML_SIZE" {
					sizeProofs++
				}
			}
			if (test == "shape-only") != (sizeProofs == 1) || sizeProofs > 1 {
				t.Fatalf("unexpected size-only proofs %d", sizeProofs)
			}
			if len(points) != 2 || points[1].X != 128 || points[1].Y != 203 || points[1].PredictedClass != label {
				t.Fatal("incomplete plan", points)
			}
		})
	}
}

type armourScan struct {
	*stashCaller
	model *scriptpackage.Package
	reads int
}

func (c *armourScan) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	switch id {
	case "poe2/stash-plan":
		return puredecision.Run(ctx, c.model, in)
	case "poe2/stash-grid":
		raw, err := c.stashCaller.Call(ctx, id, in)
		if err != nil {
			return nil, err
		}
		var grid snapshotObject
		if err = json.Unmarshal(raw, &grid); err != nil {
			return nil, err
		}
		codes := make([]int64, 144)
		for i, x := range grid["cells"].([]any) {
			cell := x.(snapshotObject)
			cell["state"], codes[i] = "EMPTY", -1
			if i/12 >= 4 && i/12 <= 6 && i%12 >= 6 && i%12 <= 7 {
				cell["state"], codes[i] = "OCCUPIED", 0x807fffbfff
				if i == 67 {
					cell["state"] = "UNKNOWN"
				}
				if i == 66 && c.fault == "empty" {
					cell["state"], codes[i] = "EMPTY", -1
				}
			}
		}
		if in["profiles"] == true {
			grid["profiles"], grid["profileTimes"] = codes, []string{"2026-01-01T00:00:02.1Z"}
		}
		return json.Marshal(grid)
	case "poe2/stash-footprint":
		c.reads++
		if in["row"] == int64(5) && in["column"] == int64(7) && c.fault != "empty" {
			if in["probeMiddle"] != true || in["checkOrigin"] != true || in["scanRows"] != nil {
				return nil, errors.New("unguarded armour probe")
			}
			gap := 1
			if c.fault == "same" {
				gap = 2
			}
			return json.Marshal(snapshotObject{"width": 0, "height": 0, "middleGap": gap, "capturedAt": "2026-01-01T00:00:03.001Z", "processId": 7})
		}
		if in["probeMiddle"] != nil {
			return nil, errors.New("invalid candidate")
		}
		return json.Marshal(snapshotObject{"width": 0, "height": 0, "capturedAt": fmt.Sprintf("2026-01-01T00:00:03.%03dZ", c.reads), "processId": 7})
	case "poe2/snapshot-copy":
		if _, err := c.stashCaller.Call(ctx, "poe2/stash-copy", in); err != nil {
			return nil, err
		}
		if c.fault == "no-update" {
			return json.Marshal(snapshotObject{"status": "NO_UPDATE"})
		}
		kind := "胸甲"
		if c.fault == "wrong" {
			kind = "頭部"
		}
		return json.Marshal(snapshotDetail(kind, "稀有", "Sample", "Sockets: S S"))
	}
	return c.stashCaller.Call(ctx, id, in)
}

func TestPoE2ArmourScan(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(root, "stash-scan"))
	if err != nil {
		t.Fatal(err)
	}
	move, err := pointeraction.Load(filepath.Join(root, "stash-move"))
	if err != nil {
		t.Fatal(err)
	}
	cp, err := inputaction.Load(filepath.Join(root, "snapshot-copy"))
	if err != nil {
		t.Fatal(err)
	}
	model := loadStashPlan(t)
	for _, fault := range []string{"ok", "wrong", "no-update", "same", "empty"} {
		t.Run(fault, func(t *testing.T) {
			c := &armourScan{stashCaller: &stashCaller{move: move, copyPkg: cp, fault: fault}, model: model}
			input := snapshotObject{"mode": "ITEMS", "layout": "NORMAL", "itemDetails": true, "expectedProcessId": 7, "maxProbes": 8, "modifier": "CTRL", "extentPolicy": "ML_GRID", "expectedTab": snapshotObject{"index": 1, "count": 4}, "maxInteriorProbes": 4}
			rep := &fixtureReporter{}
			raw, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, input, c, rep)
			if err != nil {
				t.Fatal(err)
			}
			var report struct {
				Result          string
				Cells           []snapshotObject
				Unknown, Copied int
			}
			if err = json.Unmarshal(raw, &report); err != nil {
				t.Fatal(err)
			}
			first := report.Cells[54]
			events, _ := json.Marshal(rep.payloads)
			if report.Unknown != 1 || report.Cells[67]["state"] != "UNKNOWN" || c.sweeps != 2 || !c.parked || strings.Contains(string(events), "ARMOUR_GAP") != (fault == "ok") {
				t.Fatal("lost evidence", first, string(events))
			}
			if fault == "ok" {
				if report.Result != "COMPLETE" || first["width"] != 2. || first["height"] != 3. || c.copies != 1 || c.moves != 2 || c.reads != 1 || report.Copied != 1 {
					t.Fatal(first, c.copies, c.moves, c.reads)
				}
				checkSnapshotDetails(t, first)
			} else if report.Result != "PARTIAL" || first["unresolved"] != true || first["width"] != nil || report.Copied != 0 {
				t.Fatal("unverified armour", first)
			}
		})
	}
}
