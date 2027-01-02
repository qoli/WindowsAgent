package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/journalstore"
)

func TestLocatorLab(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := "jr_20270101_" + strings.Repeat("a", 32)
	sha := strings.Repeat("b", 64)
	if err := os.Mkdir(filepath.Join(dir, "pixels"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pixels", sha+".png"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	events := fmt.Sprintf(`{"event":"attached","data":{"frame":"frame-id"}}
{"event":"status","data":"message"}
{"event":"inference.start","data":{"id":"t-1","stage":"observe","frame":{"sha256":"%s","sequence":99}}}
{"event":"turn","data":{"turn":{"id":"t-1","frame":{"sha256":"%s","sequence":99},"locations":[{"request":{"tool":"locate-object","object":"first"}},{"request":{"tool":"locate-object","object":"second"}}]}}}
`, sha, sha)
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(events), 0600); err != nil {
		t.Fatal(err)
	}
	lib := &library{locatorRoot: dir, items: []episode{{dir: dir, Journal: &journalstore.Metadata{ID: id}}}}
	h := lib.handler("example.com", "/base")
	check := func(step, body string, code int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/base/locator-test?step="+id+step+"&frame="+sha, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s: %d %s", step, w.Code, w.Body)
		}
		return w.Body.String()
	}
	const step = "/1/locate-object/2"
	if got := check(step, "", 200); !strings.Contains(got, "second") || strings.Contains(got, "first") {
		t.Fatal(got)
	}
	check("/1/observe", "", 200)
	check("/1/locate-object/3", "", 404)
	check("/2/observe", "", 404)
	check("/../foo", "", 400)
	check(step, `{"tool":"point","x":1,"y":2}`, 400)
	check(step, `{"tool":"locate-object","object":"slot","container":"grid","position":"left","relation":"BOTTOM@1, LEFT@1"}`, 422)
}

func TestLabSample(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1, 2))
	img.SetRGBA(0, 0, color.RGBA{1, 2, 3, 255})
	img.SetRGBA(0, 1, color.RGBA{4, 5, 6, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	p, err := labSample(bytes.NewReader(b.Bytes()))
	if err != nil || !bytes.Equal(p.Pixels, []byte{6, 5, 4, 255, 3, 2, 1, 255}) {
		t.Fatal(p, err)
	}
}
