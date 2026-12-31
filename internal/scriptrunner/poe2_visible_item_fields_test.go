package scriptrunner_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
	"github.com/qoli/WindowsAgent/internal/scriptrunner"
)

type obj = map[string]any
type field struct {
	kind  string
	value int
}
type broker struct {
	scriptrunner.Broker
	mem          map[int]field
	calls, reads int
	change       int
}

func (b *broker) Call(ctx context.Context, ns, op string, args obj) (any, error) {
	if ns != "memory" || op != "readBatch" {
		return nil, fmt.Errorf("forbidden %s.%s", ns, op)
	}
	b.calls++
	if b.calls > 256 {
		return nil, fmt.Errorf("call budget")
	}
	rows := []any{}
	for _, r := range args["reads"].([]any) {
		q := r.(obj)
		a, err := strconv.ParseInt(q["address"].(string), 0, 64)
		if err != nil {
			return nil, err
		}
		f, ok := b.mem[int(a)]
		if !ok || f.kind != q["type"] {
			return nil, fmt.Errorf("unexpected read %x %v", a, q["type"])
		}
		size := map[string]int{"u8": 1, "u16": 2, "i32": 4, "u32": 4, "pointer": 8}[f.kind]
		rows = append(rows, obj{"address": q["address"], "type": f.kind, "value": f.value, "bytesRead": size})
		if b.change == int(a) {
			b.mem[int(a)] = field{f.kind, 0}
		}
		b.reads++
	}
	return obj{"reads": rows}, nil
}

func (b *broker) vec(a, s, n int) {
	for i, d := range []int{0, n, n} {
		b.mem[a+i*8] = field{"pointer", s + d}
	}
}

func (b *broker) str(a int, value string, wide bool) {
	for j, r := range value + "\x00" {
		if wide {
			b.mem[a+j*2] = field{"u16", int(r)}
		} else {
			b.mem[a+j] = field{"u8", int(r)}
		}
	}
}

func (b *broker) add(e, flag, roll int) {
	f := b.mem
	f[e+8] = field{"pointer", e + 256}
	f[e+296] = field{"pointer", 0x11000}
	b.vec(e+16, e+128, 24)
	b.vec(0x11028, 0x12000, 48)
	for j, name := range []string{"Stack", "Mods", "ModsExtra"} {
		a := 0x13001 + j*16
		b.str(a, name, false)
		f[0x12000+j*16] = field{"pointer", a}
		f[0x12008+j*16] = field{"u32", j}
	}
	f[e+128] = field{"pointer", e + 512}
	f[e+536] = field{"u32", 7}
	m := e + 1024
	f[e+136] = field{"pointer", m}
	b.vec(m+24, 0, 0)
	f[m+144] = field{"u32", flag}
	f[m+148] = field{"u32", 2}
	f[m+576] = field{"u32", 83}
	// Unknown flags have no readable affix fields. Any access fails the test.
	if flag != 1 {
		return
	}
	for i := 0; i < 3; i++ {
		a := e + 2048 + i*128
		b.vec(m+160+i*24, a, 64)
		b.vec(a, a+64, 8)
		f[a+64] = field{"i32", roll}
		f[a+68] = field{"i32", -3}
		f[a+40] = field{"pointer", 0x14003}
		f[0x14003] = field{"pointer", 0x15005}
		b.str(0x15005, "SyntheticId7", true)
	}
}

func load(t *testing.T) *scriptpackage.Package {
	t.Helper()
	read := func(name string) string {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	dir, err := os.MkdirTemp("", "synthetic-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	script := read("../../Rules/PathOfExileSteam.exe/Actions/stash-page-memory/main.star")
	helpers := script[strings.Index(script, "def require("):strings.Index(script, "def pointer(")]
	var schema struct {
		Properties map[string]struct{ Items json.RawMessage }
	}
	if err := json.Unmarshal([]byte(read("../../Rules/PathOfExileSteam.exe/Actions/stash-page-memory/output.schema.json")), &schema); err != nil {
		t.Fatal(err)
	}
	itemSchema := schema.Properties["items"].Items
	for file, data := range map[string]string{
		"TASK.md":            "Synthetic visible item decoder only.",
		"manifest.json":      `{"schemaVersion":2,"version":1,"title":"Synthetic fields","entrypoint":"main.star","taskDocument":"TASK.md","inputSchema":"input.schema.json","outputSchema":"output.schema.json","files":["main.star","TASK.md","input.schema.json","output.schema.json"],"permissions":{"memory":{"target":"rule/current-process","operations":["readBatch"],"maxCalls":256,"maxBytesRead":1048576}},"limits":{"wallTimeMs":10000,"maxSteps":15000000,"maxResultBytes":1000000,"maxLogBytes":512}}`,
		"input.schema.json":  `{"type":"object","required":["count"],"properties":{"count":{"type":"integer","minimum":0,"maximum":577}},"additionalProperties":false}`,
		"output.schema.json": `{"type":"object","properties":{"items":{"type":"array","items":` + string(itemSchema) + `}},"required":["items"],"additionalProperties":false}`,
		"main.star": helpers + "\n" + script[strings.Index(script, "def item_address("):strings.Index(script, "def special_")] + `
def main(ctx):
    if item_tip_lines(["星 夜\r\n裝備","[Corrupted|已汙染]","[Other|已汙染]"])!=["星 夜","裝備","已汙染","[Other|已汙染]"]:
        fail("tip lines")
    for raw,expected in [("已汙染",True),("破裂之物\n[Corrupted|已腐化]",True),("<corrupted>{Corrupted}",True),("破裂之物",False),("未汙染",False),("<corrupted>{+20%}",False),("對已汙染物品",False),("",False)]:
        probe=dict(identification="IDENTIFIED",missing=["price","corrupted"])
        item_corruption(probe,item_tip_lines([raw]))
        if probe.get("corrupted")!=(True if expected else None) or ("corrupted" in probe["missing"])==expected or "price" not in probe["missing"]:
            fail("corruption evidence")
    labels=["裝備","+23力量","-3消耗"]
    if not item_tip_evidence(labels,"裝備") or any([item_tip_evidence(v,"裝備") for v in [[],labels[1:],labels+["未鑑定"],labels[:2]+labels[1:2],labels+["裝備"]]]):
        fail("tip evidence")
    for key,title,level in [("Gem/X","技能甲",None),("Gems/Y","未切割的技能寶石（等級 18）",18),("Gem/Z","未切割的技能寶石（等級 0）",None)]:
        probe=dict(baseName=title)
        item_label(probe,key,False)
        if probe.get("skillLevel")!=level or probe.get("name")!=title:
            fail("gem field")
    probe=dict(baseName="裝備",rarity="MAGIC",stackCount=1)
    item_label(probe,"Equipment/X",True)
    if "name" in probe:
        fail("magic name")
    entities = [0x20000+4096*i for i in range(ctx.inputs["count"])]
    items = item_fields(entities, ["Test/Same" for _ in entities])
    return dict(items=[dict(it,row=i//24+1,column=i%24+1,width=1,height=1,metadataKey="Test/Same") for i,it in enumerate(items)])
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	abs, _ := filepath.Abs(dir)
	p, err := scriptpackage.Load(abs, "poe2/synthetic-items")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestVisibleFields(t *testing.T) {
	p := load(t)
	for _, tc := range []struct {
		name    string
		n, flag int
		failure string
	}{
		{"base", 4, 1, ""}, {"fracture", 2, 65537, ""},
		{"corruption-flip", 1, 1, "ITEM_CORRUPTION_CHANGED"},
		{"mixed", 3, 1, ""}, {"same-base", 2, 1, ""},
		{"hidden", 1, 0, ""},
		{"combined", 1, 65537, ""},
		{"absent", 1, 0, ""},
		{"unknown", 1, 1, ""},
		{"no-id", 1, 1, ""},
		{"empty", 0, 0, ""},
		{"full", 576, 1, ""},
		{"vector", 1, 1, "ITEM_VECTOR"},
		{"index", 1, 1, "ITEM_COMPONENT_INDEX"},
		{"flip", 1, 1, "ITEM_IDENTIFICATION_CHANGED"},
		{"too-many", 577, 0, "ITEM_COUNT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &broker{mem: map[int]field{}}
			const e = 0x20000
			for i := 0; i < tc.n; i++ {
				b.add(e+4096*i, tc.flag, i+1)
			}
			switch tc.name {
			case "base", "fracture", "corruption-flip", "full":
				b.str(0x13021, "Base", false)
				for i := 0; i < tc.n; i++ {
					entity := e + 4096*i
					base := entity + 3072
					b.mem[entity+144] = field{"pointer", base}
					b.mem[base+16] = field{"pointer", 0}
					b.mem[base+199] = field{"u8", (i % 4) ^ 1}
				}
				if tc.name == "corruption-flip" {
					b.change = e + 3072 + 199
				}
			case "mixed":
				b.mem[e+4096+1024+144] = field{"u32", 65537}
				delete(b.mem, e+4096+1024+160)
			case "absent":
				b.vec(0x11028, 0, 0)
			case "unknown":
				b.mem[e+536] = field{"u32", 0}
				b.mem[e+1024+148] = field{"u32", 99}
				b.mem[e+1024+576] = field{"u32", 0}
			case "no-id":
				b.mem[e+2048+40] = field{"pointer", 0}
				delete(b.mem, e+2048+64)
			case "vector":
				b.vec(e+2048, e+2112, 33)
			case "index":
				b.mem[0x12018] = field{"u32", 3}
			case "flip":
				b.change = e + 1024 + 144
			}
			r, err := scriptrunner.New(b)
			if err != nil {
				t.Fatal(err)
			}
			data, err := r.Run(context.Background(), p, obj{"count": tc.n})
			if tc.failure != "" {
				if err == nil || !strings.Contains(err.Error(), tc.failure) {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var out struct{ Items []obj }
			if err = json.Unmarshal(data, &out); err != nil || len(out.Items) != tc.n {
				t.Fatal(err)
			}
			t.Logf("%d calls, %d fields, %d output bytes", b.calls, b.reads, len(data))
			for i, it := range out.Items {
				if tc.name == "base" || tc.name == "fracture" || tc.name == "full" {
					if it["corrupted"] != (i%2 == 0) || strings.Contains(fmt.Sprint(it["missing"]), "corrupted") {
						t.Fatal(it)
					}
				} else if it["corrupted"] != nil || !strings.Contains(fmt.Sprint(it["missing"]), "corrupted") {
					t.Fatal(it)
				}
				if tc.name == "absent" || tc.name == "unknown" {
					if it["stackCount"] != nil || it["rarity"] != nil || it["itemLevel"] != nil {
						t.Fatal(it)
					}
				} else if it["stackCount"] != 7.0 || it["rarity"] != "RARE" || it["itemLevel"] != 83.0 {
					t.Fatal(it)
				}
				if tc.flag != 1 || tc.name == "no-id" || (tc.name == "mixed" && i == 1) {
					if it["affixes"] != nil || !strings.Contains(fmt.Sprint(it["missing"]), "affixes") {
						t.Fatal(it)
					}
					if tc.name == "combined" && it["identification"] != "UNKNOWN" || tc.name == "hidden" && it["identification"] != "UNIDENTIFIED" {
						t.Fatal(it)
					}
					continue
				}
				mods := it["affixes"].([]any)
				if len(mods) != 3 || it["identification"] != "IDENTIFIED" {
					t.Fatal(it)
				}
				for j, group := range []string{"implicit", "explicit", "enchant"} {
					a := mods[j].(obj)
					v := a["rolls"].([]any)
					if a["id"] != "SyntheticId7" || a["group"] != group || len(v) != 2 || v[0] != float64(i+1) || v[1] != -3.0 {
						t.Fatal(a)
					}
				}
			}
		})
	}
}
