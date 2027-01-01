package qwen4

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func decisionTokenizer() *tokenizer {
	t := &tokenizer{prefix: []int{startMessage, startVision, imagePad, endVision}, suffix: []int{endMessage}, special: []string{"<think>"}, ranks: map[string]int{}}
	for i := 0; i < 256; i++ {
		t.ranks[string([]byte{byte(i)})] = i
	}
	return t
}

func TestDecisionTextBeforeCurrentImage(t *testing.T) {
	tk := decisionTokenizer()
	p := DecisionPrompt{Prefix: "goal\n", Current: "read", AfterImage: "?"}
	ids, cut, err := tk.decision(p, 12)
	if err != nil || cut != 7 || !slices.Equal(ids, []int{startMessage, '\n', 'g', 'o', 'a', 'l', '\n', 'r', 'e', 'a', 'd', '\n', startVision, imagePad, endVision, '?', endMessage}) {
		t.Fatalf("cut %d ids %v err %v", cut, ids, err)
	}
	p.Prefix += "history\n"
	p.Current = "changed"
	next, more, err := tk.decision(p, 12)
	if err != nil || more <= cut || !slices.Equal(ids[:cut], next[:cut]) || slices.Contains(next[:more], imagePad) {
		t.Fatal(more, next, err)
	}
	for _, bad := range []DecisionPrompt{{"", "no boundary", "read", ""}, {"", "\n", "read", ""}, {"", "goal\n", "", ""}, {"", "<think>\n", "read", ""}, {"", "goal\n", "<|image_pad|>", ""}, {"", "goal\n", "\x00", ""}, {"", "goal\n", "read", "<think>"}} {
		if _, _, err := tk.decision(bad, 12); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	s, _, _, _ := testStream(t)
	n := &Native{plan: &Plan{tokenizer: tk, identity: Identity{DecisionLayout: decisionLayout, Context: len(next) + 12 + contextReserve}}}
	s.session.engine = n
	if !s.FitsDecision(p, 12) || s.FitsDecision(p, 13) {
		t.Fatal("output reservation differs from native prompt")
	}
}

func TestTextCheckpointValidatesTokenIdentity(t *testing.T) {
	ids := []int{11, 12, 13, 14, 15}
	n := &Native{}
	n.rememberTextPin(ids[:3])
	if !n.validTextResume(ids, 3) || !n.validTextResume(ids, 0) {
		t.Fatal("missing valid text hit or cold read")
	}
	for _, bad := range []int{-1, 2, 4, 6} {
		if n.validTextResume(ids, bad) {
			t.Fatal("unexpected checkpoint", bad)
		}
	}
	ids[1]++
	if n.validTextResume(ids, 3) {
		t.Fatal("accepted a different prefix of the same length")
	}
	n.rememberTextPin(ids[:3])
	ids[1]--
	if !n.validTextResume(ids, 3) {
		t.Fatal("lost a parked prefix with the same length")
	}
	for i := range 20 {
		n.rememberTextPin([]int{i, 22, 33})
	}
	if len(n.textPins[3]) > cacheSlots+1 {
		t.Fatal("unbounded checkpoint metadata")
	}
}

func TestDecisionSharesHandleAndHonorsRevocation(t *testing.T) {
	s, m, e, _ := testStream(t)
	ctx := context.Background()
	p := DecisionPrompt{Prefix: "task\n", Current: "now"}
	o, err := s.Ask(ctx, "observe", 12)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.AskDecision(ctx, p, 12)
	if err != nil || d.Frame.Handle != o.Frame.Handle || d.ReusedImage != 0 || e.encodes != 1 || e.calls[1].decision == nil || *e.calls[1].decision != p || e.calls[1].key != e.calls[0].key {
		t.Fatal(err, d)
	}
	l, err := s.Ask(ctx, "locate", 12)
	if err != nil || l.Frame.Handle != o.Frame.Handle || e.calls[2].decision != nil || e.encodes != 1 {
		t.Fatal(err, l)
	}
	close(m.invalid)
	if _, err = s.AskDecision(ctx, p, 12); !errors.Is(err, ErrChanged) || len(e.calls) != 3 {
		t.Fatal("stale decision", err)
	}
}

func TestDecisionCachePlan(t *testing.T) {
	cfg := testConfig(t)
	plan, err := Inspect(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ImageOnly = true
	image, err := Inspect(cfg)
	if err != nil {
		t.Fatal(err)
	}
	id := plan.Identity()
	if id.CacheSlots != 2 || id.CacheMiB != 1024 || id.DecisionLayout != decisionLayout || image.identity.CacheSlots != 0 || image.identity.DecisionLayout != "" || id.Configuration == image.identity.Configuration {
		t.Fatal("cache policy missing", id)
	}
	for _, tc := range []struct {
		p     *Plan
		slots string
	}{{plan, "2"}, {image, "0"}} {
		args := tc.p.language.args
		k := slices.Index(args, "--conversation-cache-slots")
		if k < 0 || args[k+1] != tc.slots {
			t.Fatal("missing cache slots")
		}
		i := slices.Index(args, "--conversation-cache-mib")
		if tc.p == plan && (i < 0 || args[i+1] != "1024") || tc.p == image && i >= 0 {
			t.Fatal("wrong cache budget")
		}
	}
}

func TestDecisionSystemRole(t *testing.T) {
	tk := decisionTokenizer()
	tk.prefix = []int{startMessage, 's', endMessage, startMessage, 'u', startVision, imagePad, endVision}
	p := DecisionPrompt{System: "role", Prefix: "goal\n", Current: "read", AfterImage: "?"}
	ids, _, err := tk.decision(p, 128)
	if err != nil || !slices.Equal(ids, []int{startMessage, 's', '\n', 'r', 'o', 'l', 'e', endMessage, startMessage, 'u', '\n', 'g', 'o', 'a', 'l', '\n', 'r', 'e', 'a', 'd', '\n', startVision, imagePad, endVision, '?', endMessage}) || tk.prefix[2] != endMessage {
		t.Fatal(ids, err)
	}
	p.System = "<think>"
	if _, _, err = tk.decision(p, 128); err == nil {
		t.Fatal("accepted control token")
	}
}
