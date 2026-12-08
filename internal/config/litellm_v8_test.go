package config

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestLiteLLMV8RoundTrip(t *testing.T) {
	yamlInput := `
api-keys:
  litellm:
    - name: litellm-primary
      base-url: "https://litellm.example.com/v1/"
      prefix: "lt"
      priority: 10
      connection-pool:
        enabled: true
      headers:
        X-Team: "core"
      excluded-models:
        - "legacy-*"
      models:
        - name: "gpt-4o"
          alias: "litellm-gpt-4o"
          display-name: "GPT-4o"
          force-mapping: true
      keys:
        - api-key: "sk-litellm-1"
          weight: 2
          proxy-url: "http://127.0.0.1:8080"
          auth-index: "should-strip"
`
	cfg, err := ParseConfigBytes([]byte(yamlInput))
	if err != nil {
		t.Fatalf("ParseConfigBytes() error = %v", err)
	}
	if len(cfg.LiteLLM) != 1 {
		t.Fatalf("len(cfg.LiteLLM) = %d, want 1", len(cfg.LiteLLM))
	}
	got := cfg.LiteLLM[0]
	if got.Name != "litellm-primary" {
		t.Fatalf("Name = %q, want %q", got.Name, "litellm-primary")
	}
	if got.BaseURL != "https://litellm.example.com" {
		t.Fatalf("BaseURL = %q, want %q", got.BaseURL, "https://litellm.example.com")
	}
	if got.Prefix != "lt" {
		t.Fatalf("Prefix = %q, want %q", got.Prefix, "lt")
	}
	if len(got.APIKeyEntries) != 1 || got.APIKeyEntries[0].APIKey != "sk-litellm-1" {
		t.Fatalf("APIKeyEntries = %+v, want 1 key sk-litellm-1", got.APIKeyEntries)
	}
	if got.APIKeyEntries[0].Weight == nil || *got.APIKeyEntries[0].Weight != 2 {
		t.Fatalf("Weight = %v, want 2", got.APIKeyEntries[0].Weight)
	}
	if len(got.ExcludedModels) != 1 || got.ExcludedModels[0] != "legacy-*" {
		t.Fatalf("ExcludedModels = %+v, want [legacy-*]", got.ExcludedModels)
	}

	rawYAML, errRaw := yaml.Marshal(cfg)
	if errRaw != nil {
		t.Fatalf("yaml.Marshal() error = %v", errRaw)
	}
	outBytes, _, errMarshal := ProjectV8ConfigLayout(rawYAML)
	if errMarshal != nil {
		t.Fatalf("ProjectV8ConfigLayout() error = %v", errMarshal)
	}
	outStr := string(outBytes)
	if !strings.Contains(outStr, "litellm:") || !strings.Contains(outStr, "keys:") {
		t.Fatalf("expected v8 api-keys.litellm with keys in YAML output, got:\n%s", outStr)
	}
	if strings.Contains(outStr, "api-key-entries:") || strings.Contains(outStr, "auth-index:") {
		t.Fatalf("unexpected legacy api-key-entries or auth-index in YAML output:\n%s", outStr)
	}
}

func TestValidateAndSanitizeLiteLLM(t *testing.T) {
	t.Run("normalizes /v1 and preserves keyless group", func(t *testing.T) {
		yamlInput := `
api-keys:
  litellm:
    - name: " local-proxy "
      base-url: "https://proxy.example.com/litellm/v1/"
      keys: []
`
		cfg, err := ParseConfigBytes([]byte(yamlInput))
		if err != nil {
			t.Fatalf("ParseConfigBytes() error = %v", err)
		}
		if len(cfg.LiteLLM) != 1 {
			t.Fatalf("len(cfg.LiteLLM) = %d, want 1 (keyless group must be preserved)", len(cfg.LiteLLM))
		}
		if cfg.LiteLLM[0].Name != "local-proxy" {
			t.Fatalf("Name = %q, want %q", cfg.LiteLLM[0].Name, "local-proxy")
		}
		if cfg.LiteLLM[0].BaseURL != "https://proxy.example.com/litellm" {
			t.Fatalf("BaseURL = %q, want %q", cfg.LiteLLM[0].BaseURL, "https://proxy.example.com/litellm")
		}
	})

	t.Run("rejects empty name, duplicate name, and invalid base-url", func(t *testing.T) {
		cases := []struct {
			name string
			yaml string
		}{
			{
				name: "empty name",
				yaml: "api-keys:\n  litellm:\n    - name: \"  \"\n      base-url: \"https://litellm.local\"\n      keys: []\n",
			},
			{
				name: "duplicate case-insensitive name",
				yaml: "api-keys:\n  litellm:\n    - name: Primary\n      base-url: \"https://a.local\"\n      keys: []\n    - name: primary\n      base-url: \"https://b.local\"\n      keys: []\n",
			},
			{
				name: "non-http scheme",
				yaml: "api-keys:\n  litellm:\n    - name: bad\n      base-url: \"ftp://litellm.local\"\n      keys: []\n",
			},
			{
				name: "missing host",
				yaml: "api-keys:\n  litellm:\n    - name: bad\n      base-url: \"/v1\"\n      keys: []\n",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := ParseConfigBytes([]byte(tc.yaml)); err == nil {
					t.Fatalf("expected error for %s, got nil", tc.name)
				}
			})
		}
	})
}
