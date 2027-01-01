package qwen4

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/qoli/WindowsAgent/internal/strictjson"
)

var controlTokens = map[int]string{
	endText: "<|endoftext|>", startMessage: "<|im_start|>", endMessage: "<|im_end|>", startVision: "<|vision_start|>", endVision: "<|vision_end|>", imagePad: "<|image_pad|>", startThink: "<think>", endThink: "</think>",
}

const (
	defaultReasoningEffort = "off"
	decisionLayout         = "text-history-image-v1"
	cacheSlots             = 2
	cacheMiB               = 1024
)

// Config is supplied locally at launch. No IPC request can select an
// executable, model, precision, environment or server.
type Config struct {
	Sampling                                  Sampling
	ReasoningEffort                           string
	MaxOutputTokens, TimeoutMS                int
	ModelDir, VisionExecutable, StrataProfile string
	Width, Height                             int
	// ImageOnly is for the standalone JSON API and image-only experiments.
	ImageOnly    bool
	StrataVision bool
	// SingleFrame skips the four-frame reservation for tools that never run Stability.
	SingleFrame bool
}

type Identity struct {
	ExpectedResponseModel   string `json:"expectedResponseModel,omitempty"`
	MaxTokensField          string `json:"maxTokensField,omitempty"`
	ReasoningMode           string `json:"reasoningMode,omitempty"`
	Verbosity               string `json:"verbosity,omitempty"`
	ServiceTier             string `json:"serviceTier,omitempty"`
	ImageContextCompression string `json:"imageContextCompression,omitempty"`
	PromptCacheMode         string `json:"promptCacheMode,omitempty"`
	PromptCacheTTL          string `json:"promptCacheTtl,omitempty"`
	PromptCacheRetention    string `json:"promptCacheRetention,omitempty"`
	API                     string `json:"api"`
	ImageDetail             string `json:"imageDetail,omitempty"`
	TimeoutMS               int    `json:"timeoutMs,omitempty"`
	MaxOutputTokens         int    `json:"maxOutputTokens,omitempty"`
	Model                   string `json:"model"`
	Vision                  string `json:"vision"`
	Language                string `json:"language"`
	Device                  string `json:"device"`
	Width                   int    `json:"width"`
	Height                  int    `json:"height"`
	ImageTokens             int    `json:"imageTokens"`
	PrefixTokens            int    `json:"prefixTokens"`
	DecisionLayout          string `json:"decisionLayout,omitempty"`
	CacheSlots              int    `json:"conversationCacheSlots,omitempty"`
	CacheMiB                int    `json:"conversationCacheMiB,omitempty"`
	Spec                    int    `json:"spec"`
	Context                 int    `json:"context"`
	PrefillLayers           int    `json:"prefillLayers,omitempty"`
	ReasoningEffort         string `json:"reasoningEffort"`
	Sampling                string `json:"sampling"`
	// Identifies binaries, configuration and tokenizer. Not a digest of weights.
	Configuration string `json:"configurationSha256"`
}

type Plan struct {
	workerKey        string
	strataVision     bool
	logprobs         int // -1 disables per-token scores
	identity         Identity
	tokenizer        *tokenizer
	vision, language command
}

type command struct {
	exe, dir  string
	args, env []string
}

func (p *Plan) Identity() Identity { return p.identity }

func regular(path string, limit int64) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("absolute path required")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > limit {
		return nil, errors.New("invalid or missing local artifact")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != info.Size() {
		return nil, errors.New("incomplete local artifact")
	}
	return data, nil
}

func metadata(path string, limit int64, v any) ([]byte, error) {
	b, err := regular(path, limit)
	if err != nil || strictjson.Validate(b) != nil || json.Unmarshal(b, v) != nil {
		return nil, fmt.Errorf("invalid %s metadata", filepath.Base(path))
	}
	return b, nil
}

func exists(path string, dir bool) bool {
	s, err := os.Stat(path)
	return filepath.IsAbs(path) && err == nil && (dir && s.IsDir() || !dir && s.Mode().IsRegular() && s.Size() > 0)
}

// Inspect performs a CPU-only preflight. It never opens model tensors or
// starts either worker, so it is safe while the accelerator is reserved.
func Inspect(c Config) (*Plan, error) {
	switch c.ReasoningEffort {
	case "":
		c.ReasoningEffort = defaultReasoningEffort
	case "off", "low":
	default:
		return nil, errors.New("Qwen4 reasoningEffort must be off or low")
	}
	sampling, err := c.Sampling.parameters()
	if err != nil {
		return nil, err
	}
	if c.TimeoutMS < 0 || int64(c.TimeoutMS) > (1<<63-1)/1000000 {
		return nil, errors.New("invalid Qwen4 timeoutMs")
	}
	w, h := c.Width, c.Height
	if w < 32 || h < 32 || w%32 != 0 || h%32 != 0 || w > 2048*1024/h {
		return nil, errors.New("invalid visual grid")
	}
	path := func(file string) string { return filepath.Join(c.ModelDir, file) }
	var cfg struct {
		Type   string `json:"model_type"`
		Image  int    `json:"image_token_id"`
		Start  int    `json:"vision_start_token_id"`
		End    int    `json:"vision_end_token_id"`
		Vision struct {
			Type       string `json:"model_type"`
			Depth      int    `json:"depth"`
			Patch      int    `json:"patch_size"`
			Merge      int    `json:"spatial_merge_size"`
			Time       int    `json:"temporal_patch_size"`
			Heads      int    `json:"num_heads"`
			Hidden     int    `json:"hidden_size"`
			Out        int    `json:"out_hidden_size"`
			Activation string `json:"hidden_act"`
		} `json:"vision_config"`
	}
	config, err := metadata(path("config.json"), 1<<20, &cfg)
	if err != nil {
		return nil, err
	}
	v := cfg.Vision
	if cfg.Type != "qwen4_moe" || cfg.Image != imagePad || cfg.Start != startVision || cfg.End != endVision ||
		v.Type != "qwen4_moe_vision" || v.Depth != 27 || v.Patch != 16 || v.Merge != 2 || v.Time != 2 || v.Heads != 16 || v.Hidden != 1152 || v.Out != 2048 || v.Activation != "gelu_pytorch_tanh" {
		return nil, errors.New("unsupported Qwen4 vision layout")
	}
	var pre struct {
		Mean  []float64 `json:"image_mean"`
		Std   []float64 `json:"image_std"`
		Patch int       `json:"patch_size"`
		Merge int       `json:"merge_size"`
		Time  int       `json:"temporal_patch_size"`
	}
	processor, err := metadata(path("preprocessor_config.json"), 1<<20, &pre)
	if err != nil {
		return nil, err
	}
	norm := []float64{0.5, 0.5, 0.5}
	if !slices.Equal(pre.Mean, norm) || !slices.Equal(pre.Std, norm) || pre.Patch != v.Patch || pre.Merge != v.Merge || pre.Time != v.Time {
		return nil, errors.New("unsupported Qwen4 pixel normalization or packing")
	}
	var generation struct {
		EOS []int `json:"eos_token_id"`
	}
	generationData, err := metadata(path("generation_config.json"), 1<<20, &generation)
	if err != nil {
		return nil, err
	}
	slices.Sort(generation.EOS)
	if !slices.Equal(generation.EOS, []int{endText, endMessage}) {
		return nil, errors.New("unsupported Qwen4 stop tokens")
	}
	var indexData []byte
	var shards []string
	if !c.StrataVision {
		var index struct {
			Weights map[string]string `json:"weight_map"`
		}
		indexData, err = metadata(path("model.safetensors.index.json"), 16<<20, &index)
		if err != nil {
			return nil, err
		}

		count := 0
		seen := map[string]bool{}
		for name, file := range index.Weights {
			if !strings.HasPrefix(name, "vision_tower.") {
				continue
			}
			count++
			if seen[file] {
				continue
			}
			if filepath.Base(file) != file || filepath.Ext(file) != ".safetensors" || !exists(path(file), false) {
				return nil, errors.New("invalid vision shard")
			}
			shards = append(shards, path(file))
			seen[file] = true
		}
		if count != 333 {
			return nil, errors.New("incomplete vision tensor index")
		}
		sort.Strings(shards)
	}
	var tc struct {
		Class   string `json:"tokenizer_class"`
		Pattern string `json:"pretokenize_regex"`
		Special map[string]struct {
			Content string `json:"content"`
		} `json:"added_tokens_decoder"`
	}
	tokData, err := metadata(path("tokenizer_config.json"), 1<<20, &tc)
	if err != nil {
		return nil, err
	}
	if tc.Class != "Qwen4Tokenizer" || tc.Pattern != pattern {
		return nil, errors.New("unsupported Qwen4 tokenizer")
	}
	for id, name := range controlTokens {
		if tc.Special[strconv.Itoa(id)].Content != name {
			return nil, errors.New("unexpected Qwen4 control tokens")
		}
	}
	var tags []string
	for _, s := range tc.Special {
		if s.Content == "" {
			return nil, errors.New("empty Qwen4 control token")
		}
		tags = append(tags, s.Content)
	}
	data, err := regular(path("tiktoken.model"), 8<<20)
	if err != nil {
		return nil, err
	}
	tok, err := loadTokenizer(data, tags, w*h/1024, c.ReasoningEffort)
	if err != nil {
		return nil, err
	}
	var sp strataProfile
	profile, err := metadata(c.StrataProfile, 256<<10, &sp)
	if err != nil {
		return nil, err
	}
	layers, err := prefillLayers(sp.Env)
	if err != nil {
		return nil, err
	}
	lm, ctx, err := sp.command(c.ImageOnly)
	if err != nil {
		return nil, err
	}
	vision := command{exe: c.VisionExecutable, args: append([]string{strconv.Itoa(w), strconv.Itoa(h)}, shards...)}
	provider := "MLX 0.33.0 Metal BF16"
	if c.StrataVision {
		vision, err = sp.Vision.command(w * h / 1024)
		if err != nil {
			return nil, err
		}
		provider = "Strata Vision GPU (own)"
	}
	hash := sha256.New()
	if c.StrataVision {
		fmt.Fprintf(hash, "%s %q\n", provider, vision.args)
	}
	for _, b := range [][]byte{config, processor, generationData, indexData, tokData, profile, []byte(ranksDigest)} {
		fmt.Fprintf(hash, "%x\n", sha256.Sum256(b))
	}
	for _, exe := range []string{vision.exe, lm.exe} {
		info, err := os.Stat(exe)
		if err != nil || info.Mode().Perm()&0111 == 0 {
			return nil, errors.New("native runtime executable is missing or not executable")
		}
		b, err := regular(exe, 128<<20)
		if err != nil {
			return nil, errors.New("invalid native runtime executable")
		}
		fmt.Fprintf(hash, "%x\n", sha256.Sum256(b))
	}
	if c.MaxOutputTokens != 0 {
		prompt := tok.stabilityPrompt
		if c.SingleFrame {
			prompt = tok.prompt
		}
		minimum, err := prompt("?", 1)
		if err != nil || c.MaxOutputTokens < 1 || c.MaxOutputTokens > ctx-len(minimum)-contextReserve {
			if c.SingleFrame {
				return nil, errors.New("maxOutputTokens leaves no room for a Qwen4 frame")
			}
			return nil, errors.New("maxOutputTokens leaves no room for four Qwen4 Stability frames")
		}
	}
	workerKey := fmt.Sprintf("%x/%d/%d/%q/%q/%q", hash.Sum(nil), w, h, lm.args, c.ModelDir, vision.exe)
	fmt.Fprintf(hash, "%d %d %q %s %s", w, h, lm.args, c.ReasoningEffort, sampling)
	if c.MaxOutputTokens != 0 || c.TimeoutMS != 0 {
		fmt.Fprintf(hash, " output=%d timeout=%d", c.MaxOutputTokens, c.TimeoutMS)
	}
	if !c.ImageOnly {
		fmt.Fprintf(hash, " %s", decisionLayout)
	}
	id := Identity{
		API:             "qwen4",
		ReasoningEffort: c.ReasoningEffort, Sampling: sampling, Model: sp.Model, Vision: provider, Language: "Strata " + strataVersion + " FP16",
		MaxOutputTokens: c.MaxOutputTokens, TimeoutMS: c.TimeoutMS,
		Device: "Apple M2 Ultra", Width: w, Height: h, ImageTokens: w * h / 1024,
		PrefillLayers: layers,
		PrefixTokens:  len(tok.prefix), Spec: sp.Spec, Context: ctx, Configuration: fmt.Sprintf("%x", hash.Sum(nil)),
	}
	if !c.ImageOnly {
		id.DecisionLayout, id.CacheSlots, id.CacheMiB = decisionLayout, cacheSlots, cacheMiB
	}
	return &Plan{workerKey: workerKey, identity: id, logprobs: valueOr(c.Sampling.TopLogprobs, -1), tokenizer: tok, vision: vision, strataVision: c.StrataVision, language: lm}, nil
}

// Only the dedicated Strata build advertises this extension. Ordinary
// profiles keep the engine's original command buffer and READY record.
func prefillLayers(env map[string]string) (int, error) {
	raw, ok := env["STRATA_METAL_PP_LAYERS"]
	if !ok {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	_, profiling := env["STRATA_PROMPT_KPROF"]
	if err != nil || n < 1 || n > 40 || strconv.Itoa(n) != raw || profiling || env["STRATA_METAL_PROMPT"] == "window" {
		return 0, errors.New("invalid Strata Metal prefill group or incompatible prompt mode")
	}
	return n, nil
}

// Only a local Strata Metal stdio profile is supported. Do not use the
// profile's host, port, log, UI, or the state of any running service.
type strataProfile struct {
	Vision                             strataVisionProfile
	Exe, Cwd, Arch, Backend, Tokenizer string
	Model                              string `json:"model_name"`
	MTP                                string `json:"qwen4_mtp"`
	Mode                               string `json:"qwen4_mtp_mode"`
	Spec                               int    `json:"qwen4_mtp_spec"`
	Args                               []string
	Env                                map[string]string
}

func (p strataProfile) command(imageOnly bool) (command, int, error) {
	// Service profiles may already append the switch supplied below.
	if n := len(p.Args); n%2 == 1 && p.Args[n-1] == "--vision" {
		p.Args = p.Args[:n-1]
	}
	bad := errors.New("unsupported Strata Qwen4 Metal profile")
	trunk := map[string]string{
		"qwen4-35b-a3b-ud-iq4_xs":      "trunk40-UD-IQ4_XS.gguf",
		"qwen4-35b-a3b-ud-q6_k_xl":     "trunk40-UD-Q6_K_XL.gguf",
		"qwen4-35b-a3b-gsq-rco-q4_k_s": "trunk40-GSQ-RCO-Q4_K_S.gguf",
	}[p.Model]
	if p.Arch != "qwen4exp_q4_lite" || p.Backend != "metal" || trunk == "" ||
		p.Mode != "on" || p.Spec < 2 || p.Spec > 8 || p.Env["STRATA_KQP_METAL"] != "1" || p.Env["STRATA_METAL_F16"] != "1" ||
		!exists(p.Cwd, true) || !exists(p.MTP, true) || !exists(p.Exe, false) || len(p.Args)%2 != 0 {
		return command{}, 0, bad
	}
	vocab, err := regular(filepath.Join(p.Tokenizer, "vocab.json"), 8<<20)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(vocab)) != "4ba64f0332abcfb0b600b7df1537d1e836e68009d5fb7cdb77339738dc6365c4" {
		return command{}, 0, errors.New("incompatible Strata Qwen4 vocabulary")
	}
	cmd := command{exe: p.Exe, dir: p.Cwd, args: []string{"--serve"}}
	seen := map[string]bool{}
	var native string
	var ctx int
	for i := 0; i < len(p.Args); i += 2 {
		k, v := p.Args[i], p.Args[i+1]
		if seen[k] || v == "" {
			return command{}, 0, bad
		}
		seen[k] = true
		switch k {
		case "--native", "--native-dense-gguf", "--ple-gguf", "--expert-profile", "--pack":
			if !exists(v, k == "--pack") {
				return command{}, 0, bad
			}
			if p.Model == "qwen4-35b-a3b-ud-q6_k_xl" && !q6XLAsset(k, v) {
				return command{}, 0, bad
			}
			if k == "--native" || k == "--native-dense-gguf" {
				if filepath.Base(v) != trunk || native != "" && native != v {
					return command{}, 0, bad
				}
				native = v
			}
			if k == "--pack" && (!exists(filepath.Join(v, "native_experts.txt"), false) || !exists(filepath.Join(v, "index.txt"), false)) {
				return command{}, 0, bad
			}
		case "--expert-cache":
			if v != "auto" {
				return command{}, 0, bad
			}
		case "--prefill", "--vram-reserve-mib", "--spec", "--max-context":
			n, err := strconv.Atoi(v)
			if err != nil || n <= 0 {
				return command{}, 0, bad
			}
			if k == "--max-context" {
				ctx = n
			}
			if k == "--spec" {
				continue
			} // use the profile's explicit MTP window
		default:
			return command{}, 0, bad
		}
		cmd.args = append(cmd.args, k, v)
	}
	if ctx < 8192 || !seen["--native"] || !seen["--native-dense-gguf"] || !seen["--pack"] || !seen["--ple-gguf"] || !seen["--expert-profile"] {
		return command{}, 0, bad
	}
	slots := 0
	if !imageOnly {
		slots = cacheSlots
	}
	cmd.args = append(cmd.args, "--short-read", "0", "--mtp", p.MTP, "--spec", strconv.Itoa(p.Spec), "--spec-min-p", "0.5", "--vision", "--prompt-cache", "3", "--conversation-cache-slots", strconv.Itoa(slots), "--turn-token", "-1", "--prompt-cache-root", "0", "--prompt-cache-every", "0")
	if !imageOnly {
		cmd.args = append(cmd.args, "--conversation-cache-mib", strconv.Itoa(cacheMiB))
	}
	for k, v := range p.Env {
		if !strings.HasPrefix(k, "STRATA_") || strings.ContainsAny(k, "=\x00") || strings.ContainsRune(v, 0) {
			return command{}, 0, bad
		}
		cmd.env = append(cmd.env, k+"="+v)
	}
	sort.Strings(cmd.env)
	return cmd, ctx, nil
}

// The XL worker expects the Q8_0 PLE shard and all 40 routed layers in Q6_K.
// A pack left over from another quantization contains different byte offsets.
func q6XLAsset(flag, path string) bool {
	switch flag {
	case "--ple-gguf":
		return filepath.Base(path) == "Qwen4-35B-A3B-UD-Q6_K_XL-00002-of-00002.gguf"
	case "--pack":
		data, err := regular(filepath.Join(path, "native_experts.txt"), 1<<20)
		if err != nil {
			return false
		}
		layers := 0
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
				continue
			}
			// GGML type 14 is Q6_K for both gate/up and down.
			if len(fields) < 8 || fields[0] != strconv.Itoa(layers) || fields[1] != "14" || fields[2] != "14" {
				return false
			}
			layers++
		}
		return layers == 40
	}
	return true
}
