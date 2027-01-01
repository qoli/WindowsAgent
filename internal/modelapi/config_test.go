package modelapi

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(api string) Config {
	c := Config{API: api, Model: "gpt-realtime-2.1", ReasoningEffort: "medium", Width: 2, Height: 2, MaxOutputTokens: 125, APIKeyEnv: "TEST_MODEL_API_KEY"}
	if api == Responses {
		c.Model = "gpt-5.4"
		c.ReasoningEffort = "none"
	}
	if api == ChatCompletions {
		c.Model = "vendor/vision"
		c.ReasoningEffort = ""
	}
	return c
}

func TestProfilesFailClosed(t *testing.T) {
	for _, change := range []func(*Config){
		func(c *Config) { c.API = "unknown" }, func(c *Config) { c.Model = "" }, func(c *Config) { c.Model = "sk-bad-value" },
		func(c *Config) { c.ReasoningEffort = "" }, func(c *Config) { c.ReasoningEffort = "off" },
		func(c *Config) { c.Model = "gpt-realtime-1.5" }, func(c *Config) { c.MaxOutputTokens = 4097 },
		func(c *Config) { c.Width = 0 }, func(c *Config) { c.ImageDetail = "original" },
		func(c *Config) { c.EnvFile = "relative.env" }, func(c *Config) { c.APIKeyEnv = "NOT A NAME" },
		func(c *Config) { c.Endpoint = "ws://other.test/v1" }, func(c *Config) { c.Endpoint = "wss://user@other.test/v1" },
		func(c *Config) { c.Endpoint = "wss://other.test/?key=secret" },
		func(c *Config) { c.Endpoint = "wss://other.test"; c.APIKeyEnv = "OPENAI_API_KEY" },
	} {
		c := fixture(Realtime)
		change(&c)
		if _, err := Inspect(c); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	c := fixture(Realtime)
	c.Model = "gpt-realtime-1.5"
	c.ReasoningEffort = "off"
	p, err := Inspect(c)
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.config.payload(context.Background(), tinyInput())
	if err != nil || strings.Contains(string(b), "reasoning") {
		t.Fatal("off sent an effort", err)
	}
}

func TestOnlySelectedCredentialSource(t *testing.T) {
	c := fixture(Responses)
	t.Setenv(c.APIKeyEnv, "fixture-process")
	if k, err := c.key(); err != nil || k != "fixture-process" {
		t.Fatal("env lookup")
	}
	c.EnvFile = filepath.Join(t.TempDir(), "private.env")
	p, err := Inspect(c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.StartEngine(context.Background(), nil); !errors.Is(err, errKey) {
		t.Fatal("unexpected fallback")
	}
	for _, s := range []string{"OTHER=x", "TEST_MODEL_API_KEY=", "TEST_MODEL_API_KEY=x\nTEST_MODEL_API_KEY=y", "TEST_MODEL_API_KEY=$(false)"} {
		if os.WriteFile(c.EnvFile, []byte(s), 0600) != nil {
			t.Fatal("write")
		}
		if _, err = c.key(); !errors.Is(err, errKey) {
			t.Fatal("invalid file accepted")
		}
	}
	if os.WriteFile(c.EnvFile, []byte("export TEST_MODEL_API_KEY='fixture-file'\n"), 0600) != nil {
		t.Fatal("write")
	}
	if k, err := c.key(); err != nil || k != "fixture-file" {
		t.Fatal("file lookup")
	}
	e, err := p.StartEngine(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	e.Close()
	raw, _ := json.Marshal(p.Identity())
	for _, bad := range []string{c.APIKeyEnv, c.EnvFile, "fixture-file", "fixture-process"} {
		if strings.Contains(string(raw), bad) {
			t.Fatal("identity contains private data")
		}
	}
}
