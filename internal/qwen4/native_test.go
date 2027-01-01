//go:build darwin || linux

package qwen4

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
)

// The test binary is the only executable used in these tests. It speaks
// both real wire formats, including FIFO EOF and a delayed STOP acknowledgment.
func TestWorkerHelper(t *testing.T) {
	mode := os.Getenv("QWEN4_TEST_CHILD")
	if mode == "" {
		return
	}
	if mode == "vision" {
		fmt.Println("Q4V1 32 32 BF16 2048")
		for {
			var h [3]uint32
			err := binary.Read(os.Stdin, binary.LittleEndian, &h)
			if err == io.EOF {
				os.Exit(0)
			}
			if err != nil || h[0] != 0x31563451 || h[1]*h[2] != 1 {
				os.Exit(2)
			}
			var b [4]byte
			if _, err := io.ReadFull(os.Stdin, b[:]); err != nil {
				os.Exit(3)
			}
			if b[0] == 200 {
				os.Exit(4)
			}
			if b[0] == 150 {
				time.Sleep(60 * time.Millisecond)
			}
			if b[0] == 202 {
				time.Sleep(15 * time.Second)
			}
			if b[0] == 201 {
				fmt.Print("SVE1")
				os.Exit(5)
			}
			_ = binary.Write(os.Stdout, binary.LittleEndian, []int32{0x31455653, 1, 1, 1, 2048})
			x := make([]byte, 2048*4)
			x[0] = b[0]
			_, _ = os.Stdout.Write(x)
		}
	}
	fmt.Fprintln(os.Stderr, "strata generate: session is up (engine "+strataVersion+")")
	fmt.Fprintln(os.Stderr, "strata metal: STRATA_KQP_METAL=1 active on Apple M2 Ultra")
	fmt.Fprintln(os.Stderr, "strata metal: MTP draft layer from fixture")
	fmt.Println("READY 12288 stop hold holdb")
	var last string
	var textPin int
	limits := []string{"12274", "12273", "4057"}
	s := bufio.NewScanner(os.Stdin)
	for s.Scan() {
		f := strings.Fields(s.Text())
		want := "temperature=1.0 top_p=0.95 top_k=20 min_p=0 penalty_present=0 penalty_repeat=1"
		if mode == "sampling" {
			want = "temperature=0.4 top_p=0.8 top_k=8 min_p=0.02 penalty_present=-0.1 penalty_repeat=1.2 penalty_freq=0.3 penalty_last_n=96 seed=42 logit_bias=1:2,12:-100 logprobs=1"
		}
		end := len(f) - 4
		if end < 3 || f[0] != "GENI" || strings.Join(f[2:end], " ") != want {
			os.Exit(6)
		}
		f = append(f[:2], f[end:]...)
		if !strings.HasPrefix(f[3], "img_keys=") {
			os.Exit(6)
		}
		if mode == "limits" {
			if len(limits) == 0 || f[1] != limits[0] {
				os.Exit(9)
			}
			limits = limits[1:]
		}
		if mode == "reject" {
			fmt.Println("ERR failed before opening")
			continue
		}
		features, err := os.ReadFile(f[4])
		const recordSize = 20 + 2048*4
		if mode == "stability" && f[2] == "ckpt=0" {
			if len(features) != 4*recordSize || strings.Count(f[3], ",") != 3 ||
				strings.Count(f[5], strconv.Itoa(imagePad)) != 4 {
				os.Exit(11)
			}
			for i := range 4 {
				record := features[i*recordSize:][:recordSize]
				if string(record[:4]) != "SVE1" || record[20] != byte(i) {
					os.Exit(12)
				}
			}
			features = features[:recordSize]
		}
		if err != nil || len(features) != recordSize || string(features[:4]) != "SVE1" {
			os.Exit(7)
		}
		prompt := 1 + strings.Count(f[5], ",")
		reuse := 0
		if last == f[3] && f[2] == "pin=3" || mode == "leak" {
			reuse = 3
		}
		if mode == "alternating" && f[2] != "pin=3" {
			pin, err := strconv.Atoi(strings.TrimPrefix(f[2], "pin="))
			if err != nil || pin <= 3 || pin >= prompt {
				os.Exit(10)
			}
			reuse, textPin = textPin, pin
		}
		last = f[3]
		fmt.Println("RESUME", reuse)
		fmt.Println("PP 1 5 1 2.0")
		fmt.Println("REUSED", reuse)
		if f[1] == "200" {
			if !s.Scan() || s.Text() != "STOP" {
				os.Exit(8)
			}
			fmt.Println("T 0")
			fmt.Printf("DONE 1 %d 2.0 1.0 cancel 0 0 %d\n", prompt, reuse)
			continue
		}
		if f[1] == "1" {
			fmt.Println("T 0")
			fmt.Printf("DONE 1 %d 2.0 1.0 length 0 0 %d\n", prompt, reuse)
			continue
		}
		generated := 2
		if mode == "limits" && len(limits) == 2 {
			fmt.Print(strings.Repeat("T 3\n", 4096))
			generated += 4096
		}
		fmt.Println("T", features[20])
		if mode == "sampling" {
			fmt.Println("LP -0.3 0:-0.3")
		}
		fmt.Println("T", endMessage)
		if mode == "sampling" {
			fmt.Println("LP -0.01 248046:-0.01")
		}
		fmt.Printf("DONE %d %d 2.0 1.0 stop 1 2 %d 0 0\n", generated, prompt, reuse)
	}
	os.Exit(0)
}

func TestNativeSamplingOnWire(t *testing.T) {
	n := simulated(t, "sampling")
	var s Sampling
	if err := json.Unmarshal([]byte(`{"temperature":0.4,"topP":0.8,"topK":8,"minP":0.02,"presencePenalty":-0.1,"frequencyPenalty":0.3,"repetitionPenalty":1.2,"penaltyLastN":96,"logitBias":{"12":-100,"1":2},"seed":42,"topLogprobs":1}`), &s); err != nil {
		t.Fatal(err)
	}
	wire, err := s.parameters()
	if err != nil {
		t.Fatal(err)
	}
	n.plan.identity.Sampling, n.plan.logprobs = wire, *s.TopLogprobs
	var input ModelInput
	ctx := WithInputTrace(context.Background(), func(m ModelInput) { input = m })
	if err := n.prepare(ctx, 1, 1, make([]byte, 4)); err != nil {
		t.Fatal(err)
	}
	a, err := n.ask(ctx, branch{key: 1, prompt: "a", limit: 5})
	if err != nil || a.Text != "yes" || input.Sampling != wire || a.Logprobs == nil || len(a.Logprobs.Scores) != 2 ||
		a.Logprobs.Scores[0].Logprob != -0.3 || !slices.Equal(a.Logprobs.Scores[1].Top, []float64{-0.01}) {
		t.Fatal(err, a, input.Sampling)
	}
	for _, line := range []string{"", "LP nan 0:0\n", "LP -0.8 1:nan\n", "LP -0.8\n", "LP -0.8 1:-0.7\nLP -0.8 1:-0.7\n"} {
		raw := "T 0\n" + line + "DONE 1 1 1 1 stop 0 0 0\n"
		if _, _, err := readResult(bufio.NewReader(strings.NewReader(raw)), time.Now(), 1, 1, nil, 1); err == nil {
			t.Fatal("invalid token score", line)
		}
	}
}

func simulatedPlan(t *testing.T, mode string) *Plan {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	helper := func(m string) command {
		return command{exe: exe, args: []string{"-test.run=^TestWorkerHelper$"}, env: []string{"QWEN4_TEST_CHILD=" + m}}
	}
	sampling, _ := (Sampling{}).parameters()
	return &Plan{logprobs: -1, identity: Identity{Sampling: sampling, Width: 32, Height: 32, ImageTokens: 1, PrefixTokens: 3, Context: 12288}, tokenizer: &tokenizer{ranks: map[string]int{"\n": 2, "a": 3}, bytes: []string{"yes", "no", "\n", "a"}, prefix: []int{startVision, imagePad, endVision}, suffix: []int{endMessage}}, vision: helper("vision"), language: helper(mode)}
}

func simulated(t *testing.T, mode string) *Native {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	n, err := simulatedPlan(t, mode).Start(ctx, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	dir := n.pipe.dir
	t.Cleanup(func() {
		n.Close()
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Error("leaked feature pipe")
		}
	})
	return n
}

func TestNativeDecisionInterleavesWithImageCheckpoints(t *testing.T) {
	n := simulated(t, "alternating")
	n.plan.identity.DecisionLayout = decisionLayout
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := DecisionPrompt{Prefix: "aa\n", Current: "a"}
	var inputs []ModelInput
	ctx = WithInputTrace(ctx, func(in ModelInput) { inputs = append(inputs, in) })
	prior := 0
	for i := range 3 {
		if err := n.prepare(ctx, 1, 1, []byte{byte(i % 2), 0, 0, 0}); err != nil {
			t.Fatal(err)
		}
		b := branch{key: uint64(i + 1), limit: 5, prompt: "a"}
		if a, err := n.ask(ctx, b); err != nil || a.Reused != 0 || a.TextPin != 0 {
			t.Fatal("observe", a, err)
		}
		b.warm, b.decision = true, &p
		a, err := n.ask(ctx, b)
		if err != nil || a.Reused != prior || a.TextPin <= prior || a.Text != []string{"yes", "no", "yes"}[i] {
			t.Fatal("decide", a, err)
		}
		ids, pin, _ := n.plan.tokenizer.decision(p, b.limit)
		if len(inputs) != i*3+2 {
			t.Fatal("unexpected trace count", len(inputs))
		}
		in := inputs[len(inputs)-1]
		if !slices.Equal(in.IDs, ids) || in.Pin != pin || in.Limit != b.limit || !slices.Equal(in.ImageKeys, []string{strconv.Itoa(i + 1)}) ||
			in.Text != "\n"+p.Prefix+p.Current+"\n<|vision_start|><|image_pad|><|vision_end|><|im_end|>" {
			t.Fatal("wrong input", in)
		}
		prior = a.TextPin
		p.Prefix += "a\n"
		b.decision = nil
		if a, err := n.ask(ctx, b); err != nil || a.Reused != 3 || a.TextPin != 0 {
			t.Fatal("locate", a, err)
		}
	}
	// The fake worker reports the previous hit even for a changed task.
	p.Prefix = "a" + p.Prefix
	if _, err := n.ask(ctx, branch{key: 4, decision: &p, limit: 5}); !errors.Is(err, ErrPrefix) {
		t.Fatal("accepted unrelated history", err)
	}
}

func TestNativeStabilityThenSingleFrame(t *testing.T) {
	s, _, window := stabilityFixture(t)
	s.session.engine = simulated(t, "stability")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// The fixture returns the first byte of the first vision record as a
	// token. Stability starts with 0, then Observe must see only frame 3.
	a, err := s.AskStability(ctx, window, "a", 5)
	if err != nil || a.Answer.Text != "yes" || a.Answer.Reused != 0 || a.VisionMS <= 0 {
		t.Fatal(err, a.Answer)
	}
	b, err := s.Ask(ctx, "a", 5)
	if err != nil || b.Answer.Text != "a" || b.VisionMS != 0 || b.Frame != a.Frame {
		t.Fatal(err, b.Answer)
	}
}

func TestNativeBranches(t *testing.T) {
	n := simulated(t, "language")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for i := range 2 {
		if err := n.prepare(ctx, 1, 1, []byte{byte(i), 0, 0, 0}); err != nil {
			t.Fatal(err)
		}
		b := branch{key: uint64(1 + i), prompt: "a", limit: 5}
		for j := range 2 {
			b.warm = j > 0
			out, err := n.ask(ctx, b)
			if err != nil || out.Text != []string{"yes", "no"}[i] || out.Reused != 3*j || out.Tokens != 2 {
				t.Fatalf("%+v %v", out, err)
			}
		}
	}
	if out, err := n.ask(ctx, branch{key: 3, prompt: "a", limit: 1}); !errors.Is(err, ErrLimit) || out.Text != "" || out.Partial != "yes" {
		t.Fatalf("partial answer escaped %v", err)
	}
}

func TestNativeDrain(t *testing.T) {
	n := simulated(t, "language")
	for _, kind := range []string{"vision", "language"} {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
		var err error
		if kind == "vision" {
			err = n.prepare(ctx, 1, 1, []byte{150, 0, 0, 0})
		} else {
			_, err = n.ask(ctx, branch{key: 5, prompt: "a", limit: 200})
		}
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("%s: %v", kind, err)
		}
		after, stop := context.WithTimeout(context.Background(), time.Second)
		if err = n.prepare(after, 1, 1, []byte{1, 0, 0, 0}); err != nil {
			t.Fatal(err)
		}
		out, err := n.ask(after, branch{key: map[string]uint64{"vision": 4, "language": 6}[kind], prompt: "a", limit: 5})
		stop()
		if err != nil || out.Text != "no" {
			t.Fatalf("drain failed: %+v %v", out, err)
		}
	}
}

// Cancel exactly after a vision write, without relying on scheduler timing.
type cancelOnPixels struct {
	io.WriteCloser
	cancel context.CancelFunc
}

func (c cancelOnPixels) Write(p []byte) (int, error) {
	n, err := c.WriteCloser.Write(p)
	if len(p) == 4 {
		c.cancel()
	}
	return n, err
}

func TestNativeJoinedVisionDrain(t *testing.T) {
	for _, tc := range []struct {
		name  string
		pixel byte
	}{
		{"cancel", 150},
		{"unresponsive", 202},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := simulated(t, "language")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			n.vision.in = cancelOnPixels{n.vision.in, cancel}
			im := &visionInput{width: 1, height: 1, pixels: []byte{tc.pixel, 0, 0, 255}}
			start := time.Now()
			a, err := n.ask(ctx, branch{key: 1, prompt: "a", limit: 200, image: im})
			if a != (Answer{}) || ctx.Err() == nil {
				t.Fatalf("cancelled answer escaped: %v, %v", a, err)
			}
			if tc.name == "unresponsive" {
				if !errors.Is(err, ErrVision) || time.Since(start) > 6*time.Second {
					t.Fatalf("worker pair did not terminate promptly: %v", err)
				}
				return
			}
			if err != context.Canceled || im.elapsedMS <= 0 {
				t.Fatalf("did not join both workers: %v", err)
			}
			after, stop := context.WithTimeout(context.Background(), 2*time.Second)
			defer stop()
			next := &visionInput{width: 1, height: 1, pixels: []byte{1, 0, 0, 255}}
			a, err = n.ask(after, branch{key: 2, prompt: "a", limit: 5, image: next})
			if err != nil || a.Text != "no" || a.Reused != 0 || next.elapsedMS <= 0 {
				t.Fatalf("stale response after STOP: %+v, %v", a, err)
			}
		})
	}
}

func TestNativeJoinedVisionRejectsTornRecord(t *testing.T) {
	n := simulated(t, "language")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	im := &visionInput{width: 1, height: 1, pixels: []byte{201, 0, 0, 255}}
	a, err := n.ask(ctx, branch{key: 1, prompt: "a", limit: 5, image: im})
	if !errors.Is(err, ErrVision) || ctx.Err() != nil || a != (Answer{}) {
		t.Fatalf("vision failure at the wrong boundary: %+v, %v", a, err)
	}
}

func TestNativeRejects(t *testing.T) {
	for _, mode := range []string{"reject", "leak"} {
		t.Run(mode, func(t *testing.T) {
			n := simulated(t, mode)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := n.prepare(ctx, 1, 1, []byte{0, 0, 0, 0}); err != nil {
				t.Fatal(err)
			}
			_, err := n.ask(ctx, branch{key: 1, prompt: "a", limit: 5})
			if !(mode == "reject" && errors.Is(err, ErrLanguage) || mode == "leak" && errors.Is(err, ErrPrefix)) || ctx.Err() != nil {
				t.Fatalf("got %v", err)
			}
		})
	}
	for _, flag := range []byte{200, 201} {
		t.Run(strconv.Itoa(int(flag)), func(t *testing.T) {
			n := simulated(t, "language")
			if err := n.prepare(context.Background(), 1, 1, []byte{flag, 0, 0, 0}); !errors.Is(err, ErrVision) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestBadReplies(t *testing.T) {
	for _, s := range []string{"", "T 1\n", "T -1\n", "T 0\nT 0\n", "DONE 0 1 NaN 0 stop 0 0 0\n", "DONE 0 2 1 1 stop 0 0 0\n", "DONE 0 1 1 1 nonfinite 0 0 0\n", "RESUME 1\nREUSED 0\n", "DONE 1 1 1 1 stop 0 0 0\n", "ERR no\n", "OTHER 1\n", "DONE 0 1 1 1 stop 3 2 0\n"} {
		if _, _, err := readResult(bufio.NewReader(strings.NewReader(s)), time.Now(), 1, 1, nil, -1); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	if err := readFeatures(bytes.NewReader(make([]byte, 20)), Identity{ImageTokens: 1}, make([]byte, 8212)); err == nil {
		t.Fatal("bad feature layout")
	}
}

func TestProviderEvidence(t *testing.T) {
	var captured bytes.Buffer
	p := newProviderLog(&captured)
	for _, line := range []string{
		"strata generate: session is up (engine " + strataVersion + ")\n",
		"strata metal: STRATA_KQP_METAL=1 active on Apple M2 Ultra\n",
		"strata metal: MTP draft layer ",
	} {
		_, _ = io.WriteString(p, line)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := p.verify(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("partial MTP diagnostic accepted")
	}
	_, _ = io.WriteString(p, "from fixture\n")
	if err := p.verify(context.Background()); err != nil || !strings.HasSuffix(captured.String(), "from fixture\n") {
		t.Fatalf("startup proof missing %v", err)
	}
}

func TestPrefillNegotiation(t *testing.T) {
	for _, tc := range []struct {
		layers int
		reply  string
		ok     bool
	}{
		{0, "", true},
		{3, "pp_layers=3", true},
		{40, "pp_layers=40", true},
		{3, "", false},
		{0, "pp_layers=3", false},
		{3, "pp_layers=2", false},
		{3, "pp_layers=3 pp_layers=3", false},
	} {
		w := &worker{out: bufio.NewReader(strings.NewReader("READY 8192 stop hold holdb " + tc.reply + "\n"))}
		err := checkLanguage(w, Identity{Context: 8192, PrefillLayers: tc.layers})
		if (err == nil) != tc.ok {
			t.Fatalf("group %d reply %q: %v", tc.layers, tc.reply, err)
		}
	}
	const key = "STRATA_METAL_PP_LAYERS"
	for _, bad := range []map[string]string{
		{key: ""}, {key: "-1"}, {key: "0"}, {key: "41"}, {key: "01"}, {key: "x"},
		{key: "3", "STRATA_PROMPT_KPROF": "1"}, {key: "2", "STRATA_METAL_PROMPT": "window"},
	} {
		if _, err := prefillLayers(bad); err == nil {
			t.Errorf("accepted incompatible prefill settings %v", bad)
		}
	}
	if n, err := prefillLayers(nil); n != 0 || err != nil {
		t.Fatal("unexpected prefill opt-in")
	}
	if n, err := prefillLayers(map[string]string{key: "2"}); n != 2 || err != nil {
		t.Fatal("valid group rejected")
	}
}

func TestNativeLocalIPC(t *testing.T) {
	n := simulated(t, "language")
	n.plan.tokenizer.bytes[0], n.plan.tokenizer.bytes[1] = "YES", "NO"
	first, proof := fixtureHeader(1, 1), fixtureHeader(2, 1)
	proof.Pixels[0] = 0
	source := &fixtureReader{items: []evidencepull.Header{first, proof}}
	input, in := io.Pipe()
	out, output := io.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan error, 1)
	go func() {
		done <- n.Serve(ctx, &Source{reader: source}, input, output)
		output.Close()
		input.Close()
	}()
	defer func() {
		cancel()
		in.Close()
		out.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
		if !source.closed {
			t.Error("reader still open")
		}
	}()
	c := client{t, json.NewEncoder(in), json.NewDecoder(out), done}
	var ready struct{ Event, Mode string }
	if err := c.out.Decode(&ready); err != nil || ready.Event != "ready" || ready.Mode != "evidence" {
		t.Fatal("not ready")
	}
	c.send(Request{ID: 1, Op: "observe"})
	h := c.receive(1, nil).Frame.Handle
	for i := range 2 {
		c.send(Request{ID: int64(i) + 2, Op: "ask", Prompt: "a", Limit: 8, Frame: h})
		r := c.receive(int64(i)+2, nil)
		if r.Answer.Text != "NO" || r.Answer.Reused != 3*i {
			t.Fatalf("bad branch %+v", r)
		}
	}
	c.send(Request{ID: 4, Op: "verify", Frame: h, Condition: "A blue field is visible."})
	r := c.receive(4, nil)
	if r.Verdict != "YES" || r.Answer.Reused != 0 || r.Frame.Handle == h {
		t.Fatal("proof reused stale state")
	}
	c.send(Request{ID: 5, Op: "close"})
	c.receive(5, nil)
}

func TestOverlapSeparateBuffers(t *testing.T) {
	n := simulated(t, "language")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := n.prepare(ctx, 1, 1, []byte{0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	next := &observation{Frame: Frame{Width: 1, Height: 1}, pixels: []byte{1, 0, 0, 0}}
	dst := make([]byte, len(n.features))
	for mode := range 3 {
		a, err := runOverlap(ctx, n, branch{prompt: "a", limit: 5, key: uint64(mode + 1)}, next, dst, mode)
		if err != nil || a.Answer.Text != "yes" || n.features[20] != 0 || dst[20] != 1 {
			t.Fatalf("mode %d: %+v %v", mode, a, err)
		}
		clear(dst)
	}
	if err := n.encode(ctx, 1, 1, next.pixels, dst[:8]); !errors.Is(err, ErrVision) {
		t.Fatalf("invalid destination: %v", err)
	}
}

func TestNativeRemainingContext(t *testing.T) {
	n := simulated(t, "limits")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := n.prepare(ctx, 1, 1, []byte{0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	for i, b := range []branch{{prompt: "a", limit: RemainingContext}, {prompt: "aa", limit: RemainingContext}, {prompt: "a", limit: 4057}} {
		b.key = uint64(i + 1)
		a, err := n.ask(ctx, b)
		want := "yes"
		if i == 0 {
			want = strings.Repeat("a", 4096) + want
		}
		if err != nil || a.Text != want || (i == 0 && a.Tokens != 4098) {
			t.Fatal(i, a, err)
		}
	}
	if _, err := n.ask(ctx, branch{key: 4, prompt: "a", limit: 12275}); err != ErrPrompt {
		t.Fatal(err)
	}
}

// Opt-in smoke test with a fresh synthetic frame, no desktop or replay files.
func TestNativeFullContextGeneration(t *testing.T) {
	p, err := Inspect(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	n, err := p.Start(ctx, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err = n.prepare(ctx, 960, 544, make([]byte, 960*544*4)); err != nil {
		t.Fatal(err)
	}
	a, err := n.ask(ctx, branch{key: 1, prompt: "Write the integers from 1 through 150 in order, separated by spaces. Give only the numbers.", limit: RemainingContext})
	if err != nil || a.Finish != "stop" || a.Tokens <= 256 {
		t.Fatalf("tokens=%d finish=%s err=%v", a.Tokens, a.Finish, err)
	}
	t.Logf("prompt=%d generated=%d finish=%s", a.Prompt, a.Tokens, a.Finish)
}

func TestNativeStabilityMixedDuplicates(t *testing.T) {
	s, engine, window := stabilityFixture(t)
	s.reuseIdentical = true
	// A B A B must retain four ordered records and leave B resident.
	copy(window[0].Pixels, window[2].Pixels)
	copy(window[1].Pixels, window[3].Pixels)
	if _, err := s.AskStability(context.Background(), window, "steady?", 12); err != nil {
		t.Fatal(err)
	}
	b := engine.calls[0]
	if b.stability.duplicateOf != [3]int{2, 3, 0} {
		t.Fatal(b.stability.duplicateOf)
	}
	n := simulated(t, "language")
	size := len(n.features)
	g := generation{stability: b.stability, image: b.image, features: make([]byte, StabilityFrames*size)}
	if err := n.encodeStability(g); err != nil {
		t.Fatal(err)
	}
	for i, want := range []byte{2, 3, 2, 3} {
		if got := g.features[i*size+20]; got != want {
			t.Fatalf("record %d: got %d, want %d", i, got, want)
		}
	}
	if !bytes.Equal(n.features, g.features[3*size:]) {
		t.Fatal("fourth frame not resident")
	}
}
