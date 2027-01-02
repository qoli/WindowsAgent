package locator

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
)

type workerInput struct{ bytes.Buffer }

func (*workerInput) Close() error { return nil }

func TestObjectWorkers(t *testing.T) {
	p := new(evidencereader.Sample)
	p.Width, p.Height, p.SHA256 = 8, 8, "pinned"
	p.Pixels = bytes.Repeat([]byte{0xab}, 4*8*8)
	for _, tc := range []struct {
		name, container, sha string
		wantErr              error
	}{
		{"missing container", "", "pinned", ErrRequest}, {"both", "panel", "pinned", nil}, {"wrong container frame", "panel", "other", ErrProtocol},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sam, dino workerInput
			stub := func(w io.WriteCloser, response string) *child {
				return &child{in: w, out: bufio.NewReader(strings.NewReader(response + "\n"))}
			}
			workers := Workers{children: map[string]*child{
				Object:          stub(&sam, `{"model":"sam","sha":"pinned","seq":1,"viewports":[[0,0,8,8]],"boxes":[{"bounds":[1,1,3,3],"score":0.8}]}`),
				containerWorker: stub(&dino, `{"model":"tiny","sha":"`+tc.sha+`","seq":2,"viewports":[[0,0,8,8]],"boxes":[{"bounds":[0,0,5,5],"score":0.9}]}`),
			}}
			result, err := workers.Detect(context.Background(), p, Request{Tool: Object, Object: "tile", Container: tc.container, Position: "top right", ROI: []int{1, 1}, Relation: []string{"LEFT"}})
			if err != tc.wantErr {
				t.Fatal(err)
			}
			if err == ErrProtocol && (workers.children[containerWorker] != nil || workers.children[Object] == nil) {
				t.Fatal("failed detector retained or healthy detector evicted")
			}
			check := func(w *workerInput, want string) {
				var job struct{ Request json.RawMessage }
				line, e := w.ReadBytes('\n')
				if e != nil || json.Unmarshal(line, &job) != nil || string(job.Request) != want || !bytes.Equal(w.Bytes(), p.Pixels) {
					t.Fatalf("worker request: %s", line)
				}
			}
			if tc.container == "" {
				if sam.Len() != 0 || dino.Len() != 0 {
					t.Fatal("worker started for incomplete request")
				}
				return
			}
			check(&sam, `{"tool":"locate-object","object":"tile"}`)
			check(&dino, `{"tool":"grounding-dino-tiny","container":"panel"}`)
			if err == nil && (result.ContainerModel != "tiny" || len(result.Containers) != 1 || result.Containers[0].Bounds[2] != 5) {
				t.Fatal(result)
			}
			if err == nil && (result.Model != "sam" || len(result.Boxes) != 1 || result.Boxes[0].Bounds[2] != 3) {
				t.Fatal(result)
			}
		})
	}
}
