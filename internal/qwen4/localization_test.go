package qwen4

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Replay is deliberately separate from live Evidence acceptance. The labels
// below are only for scoring. Only the target description reaches Qwen4.
type locationCase struct {
	File, Target, SHA256 string
	Box                  []int
}

var strictPair = regexp.MustCompile(`^([0-9]{1,3}),\s*([0-9]{1,3})$`)

func (c locationCase) prompt() string {
	return "Locate the center of " + c.Target + " in this screenshot. Return just X,Y in normalized coordinates 0 to 999. X increases from left to right, Y from top to bottom. No other text."
}

func (c locationCase) score(answer string, width, height int) (valid, hit bool) {
	match := strictPair.FindStringSubmatch(strings.TrimSpace(answer))
	if match == nil {
		return false, false
	}
	x, _ := strconv.Atoi(match[1])
	y, _ := strconv.Atoi(match[2])
	// Exactly the historical scorer. Do not round, clamp, or change the
	// accepted grammar after seeing a result. This never produces input.
	return true, x*width >= c.Box[0]*999 && y*height >= c.Box[1]*999 &&
		x*width <= c.Box[2]*999 && y*height <= c.Box[3]*999
}

func loadCases(root string) ([]locationCase, error) {
	var cases []locationCase
	if _, err := metadata(filepath.Join(root, "cases.json"), 1<<20, &cases); err != nil {
		return nil, err
	}
	if len(cases) != 18 {
		return nil, fmt.Errorf("expected 18 trials, got %d", len(cases))
	}
	for i, c := range cases {
		image, err := replay(root, c.File)
		if err != nil || len(c.Box) != 4 || strings.TrimSpace(c.Target) == "" ||
			c.Box[0] < 0 || c.Box[1] < 0 || c.Box[0] >= c.Box[2] || c.Box[1] >= c.Box[3] ||
			c.Box[2] > image.Width || c.Box[3] > image.Height {
			return nil, fmt.Errorf("invalid case %d", i)
		}
		data, err := regular(filepath.Join(root, c.File), 48<<20)
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != c.SHA256 {
			return nil, fmt.Errorf("case %d failed file integrity check", i)
		}
	}
	return cases, nil
}

func TestLocalizationScore(t *testing.T) {
	c := locationCase{Box: []int{490, 490, 510, 510}}
	for _, row := range []struct {
		answer     string
		valid, hit bool
	}{
		{" 490, 510\n", true, true}, {"489,500", true, false}, {"[500,500]", false, false},
		{"500,500\n500,500", false, false}, {"1000,999", false, false}, {"999,999", true, false},
	} {
		v, h := c.score(row.answer, 999, 999)
		if v != row.valid || h != row.hit {
			t.Fatalf("wrong score for %q", row.answer)
		}
	}
}

func TestNativeQwen4Localization(t *testing.T) {
	root := os.Getenv("QWEN4_LOCALIZATION_DIR")
	if os.Getenv("QWEN4_NATIVE_ACCEPTANCE") != "1" || root == "" {
		t.Skip("requires a private 18-target replay and exclusive M2 Ultra inference window")
	}
	cases, err := loadCases(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t)
	plan, err := Inspect(cfg)
	if err != nil {
		t.Fatal(err)
	}
	src, err := Replay(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	start := time.Now()
	native, err := plan.Start(ctx, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	defer native.Close()
	t.Logf("ready in %.1f ms, %+v", elapsed(start), plan.Identity())
	s, err := newSession(src, native)
	if err != nil {
		t.Fatal(err)
	}
	var times []float64
	hits, valid := 0, 0
	for n := -1; n < 2*len(cases); n++ {
		i := 0
		if n >= 0 {
			i = (n*5 + n/len(cases)) % len(cases)
		}
		c := cases[i]
		prompt := c.prompt()
		start := time.Now()
		obs := s.run(ctx, Request{Op: "observe", File: c.File}, nil)
		if obs.Code != "" || obs.Frame == nil {
			t.Fatalf("observe %d: %+v", i, obs)
		}
		r := s.run(ctx, Request{Op: "ask", Frame: obs.Frame.Handle, Prompt: prompt, Limit: maxIPCOutputTokens}, nil)
		ms := elapsed(start)
		if r.Code != "" || r.Answer == nil || r.Answer.Reused != 0 || r.VisionMS <= 0 {
			t.Fatalf("ask %d: %+v", i, r)
		}
		v, h := c.score(r.Answer.Text, r.Frame.Width, r.Frame.Height)
		row, _ := json.Marshal(map[string]any{"trial": n, "case": i, "valid": v, "hit": h, "digest": obs.Frame.Digest, "totalMs": ms, "observeMs": obs.ObserveMS, "visionMs": r.VisionMS, "answer": r.Answer})
		t.Logf("localization %s", row)
		if n < 0 {
			continue
		}
		times = append(times, ms)
		if v {
			valid++
		}
		if h {
			hits++
		}
	}
	slices.Sort(times)
	t.Logf("strict valid %d/36, hits %d/36, total p50 %.1f ms p95 %.1f ms", valid, hits, (times[17]+times[18])/2, times[34])
	if hits < 34 {
		t.Fatal("below the 34/36 strict reference on the fixed replay")
	}
}

func TestNativeQwen4Framing(t *testing.T) {
	if os.Getenv("QWEN4_NATIVE_ACCEPTANCE") != "1" {
		t.Skip("requires the native vision worker and checkpoint")
	}
	plan, err := Inspect(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	spec := plan.vision
	for _, tc := range []struct{ name, wire, failure string }{
		{"clean", "", ""},
		{"header", "Q4V", "invalid Q4V1 frame"},
		{"geometry", "Q4V1\x00\x00\x00\x00\x01\x00\x00\x00", "invalid Q4V1 frame"},
		{"pixels", "Q4V1\x01\x00\x00\x00\x01\x00\x00\x00abc", "truncated Q4V1 pixels"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, spec.exe, spec.args...)
			cmd.Dir = spec.dir
			cmd.Stdin = strings.NewReader(tc.wire)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			data, err := cmd.Output()
			if (err != nil) != (tc.failure != "") || !strings.Contains(stderr.String(), tc.failure) ||
				string(data) != "Q4V1 960 544 BF16 2048\n" {
				t.Fatalf("wrong terminal behavior: %v, %s", err, stderr.String())
			}
		})
	}
}
