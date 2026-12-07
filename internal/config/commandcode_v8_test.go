package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestCommandCodeV8GroupsExpandAndSanitize(t *testing.T) {
	raw := []byte(`config-version: 8
api-keys:
  commandcode:
    - name: primary
      prefix: " cc "
      headers:
        X-Group: " val "
        "": "drop"
      excluded-models:
        - " model-a "
        - ""
      keys:
        - api-key: " cc_key_1 "
          alpha-search: true
        - api-key: "   "
        - api-key: "cc_key_2"
          proxy-url: "socks5://127.0.0.1:1080"
          weight: 2
`)
	if err := ValidateV8Config(raw); err != nil {
		t.Fatalf("ValidateV8Config unexpected error: %v", err)
	}
	cfg, err := ParseConfigBytes(raw)
	if err != nil {
		t.Fatalf("ParseConfigBytes unexpected error: %v", err)
	}
	if len(cfg.CommandCodeKey) != 2 {
		t.Fatalf("got %d CommandCodeKey entries, want 2", len(cfg.CommandCodeKey))
	}

	first := cfg.CommandCodeKey[0]
	if first.APIKey != "cc_key_1" {
		t.Fatalf("first.APIKey = %q, want %q", first.APIKey, "cc_key_1")
	}
	if first.BaseURL != "https://api.commandcode.ai" {
		t.Fatalf("first.BaseURL = %q, want %q", first.BaseURL, "https://api.commandcode.ai")
	}
	if first.Weight != nil {
		t.Fatalf("first.Weight = %v, want nil", *first.Weight)
	}
	if first.AlphaSearch {
		t.Fatalf("first.AlphaSearch = true, want false")
	}
	if first.Prefix != "cc" {
		t.Fatalf("first.Prefix = %q, want %q", first.Prefix, "cc")
	}
	if first.Headers["X-Group"] != "val" || len(first.Headers) != 1 {
		t.Fatalf("first.Headers = %#v, want map[X-Group:val]", first.Headers)
	}
	if len(first.ExcludedModels) != 1 || first.ExcludedModels[0] != "model-a" {
		t.Fatalf("first.ExcludedModels = %#v, want [model-a]", first.ExcludedModels)
	}

	second := cfg.CommandCodeKey[1]
	if second.APIKey != "cc_key_2" {
		t.Fatalf("second.APIKey = %q, want %q", second.APIKey, "cc_key_2")
	}
	if second.BaseURL != "https://api.commandcode.ai" {
		t.Fatalf("second.BaseURL = %q, want %q", second.BaseURL, "https://api.commandcode.ai")
	}
	if second.ProxyURL != "socks5://127.0.0.1:1080" {
		t.Fatalf("second.ProxyURL = %q, want %q", second.ProxyURL, "socks5://127.0.0.1:1080")
	}
	if second.Weight == nil || *second.Weight != 2 {
		t.Fatalf("second.Weight = %v, want 2", second.Weight)
	}
}

func TestCommandCodeSanitizationRejectsDCAAuthTokens(t *testing.T) {
	cfg := &Config{CommandCodeKey: []CommandCodeKey{
		{APIKey: "dca:oauth-token"},
		{APIKey: "api-key"},
	}}
	cfg.SanitizeCommandCodeKeys()
	if len(cfg.CommandCodeKey) != 1 || cfg.CommandCodeKey[0].APIKey != "api-key" {
		t.Fatalf("sanitized CommandCode keys = %+v, want only API key entry", cfg.CommandCodeKey)
	}
}

func TestCommandCodeV8RoundTripProjection(t *testing.T) {
	raw := []byte(`commandcode-api-key:
  - api-key: cc_flat_1
    base-url: https://api.commandcode.ai
`)
	projected, _, err := ProjectV8ConfigLayout(raw)
	if err != nil {
		t.Fatalf("ProjectV8ConfigLayout unexpected error: %v", err)
	}
	text := string(projected)
	if !strings.Contains(text, "api-keys:") || !strings.Contains(text, "commandcode:") || !strings.Contains(text, "keys:") {
		t.Fatalf("projected YAML missing api-keys.commandcode.keys:\n%s", text)
	}
	if err := ValidateV8Config(projected); err != nil {
		t.Fatalf("ValidateV8Config(projected) unexpected error: %v", err)
	}
}

func TestCommandCodeWeightValidation(t *testing.T) {
	raw := []byte(`config-version: 8
api-keys:
  commandcode:
    - name: primary
      keys:
        - api-key: cc_key_1
          weight: 1000001
`)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	_, err := LoadConfig(path)
	if err == nil {
		t.Fatal("LoadConfig expected weight validation error, got nil")
	}
	if !strings.Contains(err.Error(), "api-keys.commandcode.keys[0].weight") {
		t.Fatalf("unexpected error: %v, want substring %q", err, "api-keys.commandcode.keys[0].weight")
	}

	invalidWeight := MaxCredentialWeight + 1
	cfg := &Config{
		CommandCodeKey: []CommandCodeKey{
			{APIKey: "cc_key_1", Weight: &invalidWeight},
		},
	}
	if err := cfg.ValidateCredentialWeights(); err == nil || !strings.Contains(err.Error(), "commandcode-api-key[0].weight") {
		t.Fatalf("ValidateCredentialWeights() = %v, want error containing %q", err, "commandcode-api-key[0].weight")
	}
}

func TestCommandCodeRejectsLegacyV7ApiKeyEntries(t *testing.T) {
	raw := []byte(`commandcode-api-key:
  - name: primary
    api-key-entries:
      - api-key: user_1
`)
	if err := ValidateV8Config(raw); err == nil {
		t.Fatal("ValidateV8Config expected error for legacy root commandcode-api-key, got nil")
	}

	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("yaml.Unmarshal unexpected error: %v", err)
	}
	cfg.SanitizeCommandCodeKeys()
	if len(cfg.CommandCodeKey) != 0 {
		t.Fatalf("got %d CommandCodeKey entries, want 0 when top-level api-key is absent", len(cfg.CommandCodeKey))
	}
}
