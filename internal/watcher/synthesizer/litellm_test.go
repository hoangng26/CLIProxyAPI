package synthesizer

import (
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestSynthesizeLiteLLM(t *testing.T) {
	enabled := true
	weight := 3
	cfg := &config.Config{
		LiteLLM: []config.LiteLLMProvider{
			{
				Name:           "Primary",
				BaseURL:        "https://litellm.example.com",
				Prefix:         "lt",
				Priority:       5,
				ConnectionPool: &config.ProxyConnectionPoolConfig{Enabled: &enabled},
				Headers:        map[string]string{"X-Team": "core"},
				APIKeyEntries: []config.OpenAICompatibilityAPIKey{
					{APIKey: "sk-1", Weight: &weight, ProxyURL: "http://127.0.0.1:8080"},
				},
			},
			{
				Name:    "Keyless",
				BaseURL: "http://localhost:4000",
			},
			{
				Name:     "Disabled",
				BaseURL:  "https://disabled.example.com",
				Disabled: true,
				APIKeyEntries: []config.OpenAICompatibilityAPIKey{
					{APIKey: "sk-disabled"},
				},
			},
		},
	}

	s := NewConfigSynthesizer()
	auths, err := s.Synthesize(&SynthesisContext{
		Config:      cfg,
		Now:         time.Unix(1000, 0),
		IDGenerator: NewStableIDGenerator(),
	})
	if err != nil {
		t.Fatalf("Synthesize() error = %v", err)
	}

	var primary, keyless *coreauth.Auth
	for _, a := range auths {
		switch a.Provider {
		case "litellm-primary":
			primary = a
		case "litellm-keyless":
			keyless = a
		case "litellm-disabled":
			t.Fatalf("disabled LiteLLM provider must not synthesize auth")
		}
	}

	if primary == nil {
		t.Fatalf("expected litellm-primary auth")
	}
	if primary.Attributes["api_key"] != "sk-1" || primary.Attributes["base_url"] != "https://litellm.example.com" {
		t.Fatalf("unexpected primary attributes: %+v", primary.Attributes)
	}
	if primary.Attributes["weight"] != "3" || primary.ProxyURL != "http://127.0.0.1:8080" {
		t.Fatalf("unexpected primary weight/proxy: weight=%q proxy=%q", primary.Attributes["weight"], primary.ProxyURL)
	}
	if primary.ProxyConnectionPool == nil || primary.ProxyConnectionPool.Enabled == nil || !*primary.ProxyConnectionPool.Enabled {
		t.Fatalf("expected merged ProxyConnectionPool enabled=true, got %+v", primary.ProxyConnectionPool)
	}
	if keyless == nil {
		t.Fatalf("expected keyless litellm-keyless auth")
	}
	if keyless.Attributes["api_key"] != "" {
		t.Fatalf("expected empty api_key on keyless auth, got %q", keyless.Attributes["api_key"])
	}
}
