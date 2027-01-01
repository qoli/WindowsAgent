package qwen4

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestTokenizer(t *testing.T) {
	tok := &tokenizer{ranks: map[string]int{"ab": 2, "bc": 1, "a": 0, "b": 3, "c": 4, "aa": 5}, bytes: []string{"a", "bc", "ab", "b", "c", "aa"}, special: []string{"<think>"}}
	for s, want := range map[string][]int{"abc": {0, 1}, "aaaaa": {5, 5, 0}, "ab": {2}} {
		got := tok.encode(nil, s)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: got %v", s, got)
		}
		if out, err := tok.decode(append(got, endMessage)); err != nil || out != s {
			t.Fatalf("%q %v", out, err)
		}
	}
	if _, err := tok.prompt(strings.Repeat("ab ", 3000), 12); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"", " ", "a<|b", "<think>", "\xff", "\x00"} {
		if _, err := tok.prompt(s, 12); err == nil {
			t.Fatalf("accepted invalid prompt")
		}
	}
	for _, ids := range [][]int{{42}, {-1}, {endMessage, 1}, {imagePad}} {
		if _, err := tok.decode(ids); err == nil {
			t.Fatalf("accepted invalid output %v", ids)
		}
	}
	if _, err := loadTokenizer([]byte("bad"), nil, 32); err == nil {
		t.Fatal("accepted invalid ranks")
	}
}

func testConfig(t *testing.T) Config {
	t.Helper()
	c := Config{ModelDir: os.Getenv("QWEN4_TEST_MODEL"), VisionExecutable: os.Getenv("QWEN4_TEST_VISION"), StrataProfile: os.Getenv("QWEN4_TEST_PROFILE"), Width: 960, Height: 544}
	if c.ModelDir == "" || c.StrataProfile == "" || c.VisionExecutable == "" {
		t.Skip("requires private checkpoint metadata, native executable and profile")
	}
	return c
}

// Captured from Qwen4's reference tiktoken encoding of the entire request.
// These tests only read local files and never start an inference process.
func TestInspectTokenizer(t *testing.T) {
	p, err := Inspect(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	if p.Identity().ReasoningEffort != "off" {
		t.Fatalf("unexpected effort %q", p.Identity().ReasoningEffort)
	}
	if p.identity.PrefixTokens != 528 || p.identity.ImageTokens != 510 {
		t.Fatal("unexpected visual prefix")
	}
	for s, want := range map[string]string{
		"Select 6, then Backspace.\n第一格是什麼？":           "ee8da3e14024d807b24ed3f279b7087bbc2c8a68be279cc7e6de87a52fddc909",
		" I'm\t  here!\r\n\n\u3000 汉語：é🙂  1934-50?  ": "2a6d9ff46150d918f6189a2d165f109cc650ed004b91cda27275124ca564b46f",
		"YES":                                 "a535fd55994b7d5d01869842e12f187b18ce2638fda705fecc9f12a096de6297",
		"  A\u00a0\u00a0B\r\t\n   $%?\t \n  ": "6da862f9c19ccb32c14a808d7f33b1519b0f76e3d37b56659294bee82833d59c",
	} {
		ids, err := p.tokenizer.prompt(s, 16)
		if err != nil {
			t.Fatal(err)
		}
		var b []byte
		for _, id := range ids {
			b = binary.LittleEndian.AppendUint32(b, uint32(id))
		}
		if fmt.Sprintf("%x", sha256.Sum256(b)) != want {
			t.Errorf("prompt drift on %q: %v", s, ids[528:])
		}
	}

	// Fixed-seed mixed-script corpus, compared with the checkpoint's
	// reference encoding. The message boundary disambiguates each sample.
	parts := []string{"Start.", "YES", "606", "退格", "開始", "Backspace", "İÇ", "Ψ", "gim", "   ", "0  9", "  ", "\t", "\r\n", "  \n", "ア", " 123.56", "数字", "क", "\u3000", "it’s", " b-", "x=5", "😊", " é   ", "'re", "$%"}
	seed := uint32(2026)
	var corpus []byte
	for range 500 {
		s := "\n"
		for range 15 {
			seed = seed*1664525 + 1013904223
			s += parts[seed%uint32(len(parts))]
		}
		for _, token := range append(p.tokenizer.encode(nil, s), endMessage) {
			corpus = binary.LittleEndian.AppendUint32(corpus, uint32(token))
		}
	}
	if fmt.Sprintf("%x", sha256.Sum256(corpus)) != "99ec1f4bee6887a032cbc79906ef424b85c894600815d93f45e07ab767feef0e" {
		t.Error("mixed-script tokenizer drift")
	}
}

func TestDirectAnswerTokens(t *testing.T) {
	if reasoningEffort != "off" {
		t.Fatal(reasoningEffort)
	}
	tok := tokenizer{bytes: []string{"WAIT"}}
	for _, stop := range []int{endMessage, endText} {
		if got, err := tok.decode([]int{0, stop}); err != nil || got != "WAIT" {
			t.Fatal(got, err)
		}
	}
	for _, ids := range [][]int{{startThink, endThink, 0}, {0, endThink, 0, endMessage}, {endThink, 0, endText}} {
		if got, err := tok.decode(ids); err == nil || got != "" {
			t.Fatalf("accepted unexpected control tokens %v", ids)
		}
	}
}
