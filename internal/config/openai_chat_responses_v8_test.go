package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestV8OpenAIChatResponsesRoundTripAndNormalization(t *testing.T) {
	raw := []byte(`config-version: 8
api-keys:
  openai-chat-responses:
    - name: " Primary-Responses "
      priority: 5
      prefix: " ocr "
      base-url: "https://api.example.com/v1/"
      websockets: true
      support-prompt-cache-key: true
      disable-cooling: true
      request-retry: 2
      auth_index: "stale-group-auth-index"
      headers:
        X-Custom: " custom-val "
        "": "drop-empty-key"
        X-Empty: "   "
      connection-pool:
        enabled: true
        idle-conn-timeout: " 15s "
        max-idle-conns-per-host: 4
      models:
        - name: " gpt-5 "
          alias: " gpt-5-chat "
          display-name: " GPT 5 "
        - name: "   "
          alias: ""
      keys:
        - api-key: " sk-ocr-1 "
          weight: 5
          proxy-url: " socks5://127.0.0.1:1080 "
          websockets: false
          auth_index: "stale-key-auth-index"
        - api-key: "sk-ocr-2"
          websockets: null
          connection-pool:
            idle-conn-timeout: " 30s "
        - api-key: "sk-ocr-3"
    - name: "Secondary-Responses"
      base-url: "https://responses.example.org"
      websockets: false
      keys:
        - api-key: "sk-ocr-4"
          websockets: true
`)

	if err := ValidateV8Config(raw); err != nil {
		t.Fatalf("ValidateV8Config unexpected error: %v", err)
	}
	cfg, err := ParseConfigBytes(raw)
	if err != nil {
		t.Fatalf("ParseConfigBytes unexpected error: %v", err)
	}
	if len(cfg.OpenAIChatResponses) != 2 {
		t.Fatalf("len(OpenAIChatResponses) = %d, want 2", len(cfg.OpenAIChatResponses))
	}

	first := cfg.OpenAIChatResponses[0]
	if first.Name != "Primary-Responses" {
		t.Fatalf("first.Name = %q, want %q", first.Name, "Primary-Responses")
	}
	if first.Priority != 5 {
		t.Fatalf("first.Priority = %d, want 5", first.Priority)
	}
	if first.Prefix != "ocr" {
		t.Fatalf("first.Prefix = %q, want %q", first.Prefix, "ocr")
	}
	if first.BaseURL != "https://api.example.com/v1" {
		t.Fatalf("first.BaseURL = %q, want %q", first.BaseURL, "https://api.example.com/v1")
	}
	if !first.Websockets {
		t.Fatal("first.Websockets = false, want true")
	}
	if !first.SupportPromptCacheKey {
		t.Fatal("first.SupportPromptCacheKey = false, want true")
	}
	if first.DisableCooling == nil || !*first.DisableCooling {
		t.Fatalf("first.DisableCooling = %v, want true", first.DisableCooling)
	}
	if first.RequestRetry == nil || *first.RequestRetry != 2 {
		t.Fatalf("first.RequestRetry = %v, want 2", first.RequestRetry)
	}
	if len(first.Headers) != 1 || first.Headers["X-Custom"] != "custom-val" {
		t.Fatalf("first.Headers = %#v, want map[X-Custom:custom-val]", first.Headers)
	}
	if first.ConnectionPool == nil || first.ConnectionPool.Enabled == nil || !*first.ConnectionPool.Enabled {
		t.Fatalf("first.ConnectionPool = %+v, want enabled=true", first.ConnectionPool)
	}
	if first.ConnectionPool.IdleConnTimeout != "15s" {
		t.Fatalf("first.ConnectionPool.IdleConnTimeout = %q, want %q", first.ConnectionPool.IdleConnTimeout, "15s")
	}
	if first.ConnectionPool.MaxIdleConnsPerHost == nil || *first.ConnectionPool.MaxIdleConnsPerHost != 4 {
		t.Fatalf("first.ConnectionPool.MaxIdleConnsPerHost = %v, want 4", first.ConnectionPool.MaxIdleConnsPerHost)
	}
	if len(first.Models) != 1 {
		t.Fatalf("len(first.Models) = %d, want 1 (empty model entry dropped)", len(first.Models))
	}
	if first.Models[0].Name != "gpt-5" || first.Models[0].Alias != "gpt-5-chat" || first.Models[0].DisplayName != "GPT 5" {
		t.Fatalf("first.Models[0] = %+v, want trimmed fields", first.Models[0])
	}
	if len(first.APIKeyEntries) != 3 {
		t.Fatalf("len(first.APIKeyEntries) = %d, want 3", len(first.APIKeyEntries))
	}
	k0 := first.APIKeyEntries[0]
	if k0.APIKey != "sk-ocr-1" || k0.Weight == nil || *k0.Weight != 5 || k0.ProxyURL != "socks5://127.0.0.1:1080" {
		t.Fatalf("first.APIKeyEntries[0] = %+v", k0)
	}
	if k0.Websockets == nil || *k0.Websockets {
		t.Fatalf("first.APIKeyEntries[0].Websockets = %v, want explicit false", k0.Websockets)
	}
	k1 := first.APIKeyEntries[1]
	if k1.Websockets != nil {
		t.Fatalf("first.APIKeyEntries[1].Websockets = %v, want nil (inherit group websockets=true)", k1.Websockets)
	}
	if k1.ConnectionPool == nil || k1.ConnectionPool.IdleConnTimeout != "30s" {
		t.Fatalf("first.APIKeyEntries[1].ConnectionPool = %+v, want IdleConnTimeout=30s", k1.ConnectionPool)
	}
	k2 := first.APIKeyEntries[2]
	if k2.Websockets != nil {
		t.Fatalf("first.APIKeyEntries[2].Websockets = %v, want nil (inherit group websockets=true)", k2.Websockets)
	}

	second := cfg.OpenAIChatResponses[1]
	if second.Name != "Secondary-Responses" || second.BaseURL != "https://responses.example.org" || second.Websockets {
		t.Fatalf("second = %+v", second)
	}
	if len(second.APIKeyEntries) != 1 || second.APIKeyEntries[0].Websockets == nil || !*second.APIKeyEntries[0].Websockets {
		t.Fatalf("second.APIKeyEntries = %+v, want explicit websockets=true", second.APIKeyEntries)
	}

	// Verify CloneForRuntime deep-copies OpenAIChatResponses independently.
	cloned := cfg.CloneForRuntime()
	*cloned.OpenAIChatResponses[0].APIKeyEntries[0].Websockets = true
	cloned.OpenAIChatResponses[0].Headers["X-Custom"] = "mutated"
	cloned.OpenAIChatResponses[0].ConnectionPool.IdleConnTimeout = "99s"
	if *cfg.OpenAIChatResponses[0].APIKeyEntries[0].Websockets {
		t.Fatal("CloneForRuntime shared APIKeyEntries[0].Websockets pointer")
	}
	if cfg.OpenAIChatResponses[0].Headers["X-Custom"] != "custom-val" {
		t.Fatal("CloneForRuntime shared Headers map")
	}
	if cfg.OpenAIChatResponses[0].ConnectionPool.IdleConnTimeout != "15s" {
		t.Fatal("CloneForRuntime shared ConnectionPool pointer")
	}

	// Verify legacy -> v8 projection keeps keys (not api-key-entries) and strips auth_index.
	legacyWithAuthIndex := []byte(`openai-chat-responses:
  - name: legacy-group
    base-url: https://api.example.com/v1
    websockets: true
    auth_index: stale-group-index
    api-key-entries:
      - api-key: sk-legacy-1
        weight: 3
        proxy-url: http://proxy.local
        websockets: false
        auth_index: stale-key-index
      - api-key: sk-legacy-2
        websockets: null
`)
	projected, _, err := ProjectV8ConfigLayout(legacyWithAuthIndex)
	if err != nil {
		t.Fatalf("ProjectV8ConfigLayout unexpected error: %v", err)
	}
	projectedText := string(projected)
	if !strings.Contains(projectedText, "api-keys:") || !strings.Contains(projectedText, "openai-chat-responses:") || !strings.Contains(projectedText, "keys:") {
		t.Fatalf("projected YAML missing api-keys.openai-chat-responses.keys:\n%s", projectedText)
	}
	if strings.Contains(projectedText, "api-key-entries") {
		t.Fatalf("projected YAML must use keys, not api-key-entries:\n%s", projectedText)
	}
	if strings.Contains(projectedText, "auth_index") || strings.Contains(projectedText, "auth-index") {
		t.Fatalf("projected YAML must strip auth_index:\n%s", projectedText)
	}
	if err := ValidateV8Config(projected); err != nil {
		t.Fatalf("ValidateV8Config(projected) unexpected error: %v\n%s", err, projectedText)
	}

	// Verify SaveConfigPreserveComments + LoadConfig round-trip on v8 YAML keeps keys and strips auth_index.
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfgPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg.OpenAIChatResponses[0].Priority = 9
	if err := SaveConfigPreserveComments(cfgPath, cfg); err != nil {
		t.Fatalf("SaveConfigPreserveComments error: %v", err)
	}
	savedBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	savedText := string(savedBytes)
	if strings.Contains(savedText, "api-key-entries") {
		t.Fatalf("saved v8 YAML must keep keys, not api-key-entries:\n%s", savedText)
	}
	if strings.Contains(savedText, "auth_index") {
		t.Fatalf("saved v8 YAML must not keep auth_index:\n%s", savedText)
	}
	if err := ValidateV8Config(savedBytes); err != nil {
		t.Fatalf("ValidateV8Config(savedBytes) error: %v\n%s", err, savedText)
	}
	reloaded, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig error: %v", err)
	}
	if len(reloaded.OpenAIChatResponses) != 2 || reloaded.OpenAIChatResponses[0].Priority != 9 {
		t.Fatalf("reloaded.OpenAIChatResponses = %+v", reloaded.OpenAIChatResponses)
	}
	if reloaded.OpenAIChatResponses[0].APIKeyEntries[1].Websockets != nil {
		t.Fatalf("reloaded null websockets inheritance lost: %v", reloaded.OpenAIChatResponses[0].APIKeyEntries[1].Websockets)
	}
}

func TestV8OpenAIChatResponsesValidation(t *testing.T) {
	invalidCases := []struct {
		name string
		raw  string
	}{
		{
			name: "empty name",
			raw: `config-version: 8
api-keys:
  openai-chat-responses:
    - name: "   "
      base-url: https://api.example.com/v1
      keys: []
`,
		},
		{
			name: "missing name",
			raw: `config-version: 8
api-keys:
  openai-chat-responses:
    - base-url: https://api.example.com/v1
      keys: []
`,
		},
		{
			name: "duplicate name case-insensitive",
			raw: `config-version: 8
api-keys:
  openai-chat-responses:
    - name: Provider-One
      base-url: https://one.example.com/v1
      keys: []
    - name: " provider-one "
      base-url: https://two.example.com/v1
      keys: []
`,
		},
		{
			name: "empty base-url",
			raw: `config-version: 8
api-keys:
  openai-chat-responses:
    - name: p1
      base-url: "  "
      keys: []
`,
		},
		{
			name: "non-http scheme ftp",
			raw: `config-version: 8
api-keys:
  openai-chat-responses:
    - name: p1
      base-url: ftp://example.com/v1
      keys: []
`,
		},
		{
			name: "non-http scheme wss",
			raw: `config-version: 8
api-keys:
  openai-chat-responses:
    - name: p1
      base-url: wss://example.com/v1
      keys: []
`,
		},
		{
			name: "missing host",
			raw: `config-version: 8
api-keys:
  openai-chat-responses:
    - name: p1
      base-url: https://
      keys: []
`,
		},
		{
			name: "missing scheme",
			raw: `config-version: 8
api-keys:
  openai-chat-responses:
    - name: p1
      base-url: api.example.com/v1
      keys: []
`,
		},
		{
			name: "out-of-range weight 1000001",
			raw: `config-version: 8
api-keys:
  openai-chat-responses:
    - name: p1
      base-url: https://api.example.com/v1
      keys:
        - api-key: sk-1
          weight: 1000001
`,
		},
		{
			name: "non-integer weight",
			raw: `config-version: 8
api-keys:
  openai-chat-responses:
    - name: p1
      base-url: https://api.example.com/v1
      keys:
        - api-key: sk-1
          weight: 1.5
`,
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateV8Config([]byte(tc.raw)); err == nil {
				t.Fatalf("ValidateV8Config(%s) = nil, want error", tc.name)
			}
			if _, err := ParseConfigBytes([]byte(tc.raw)); err == nil {
				t.Fatalf("ParseConfigBytes(%s) = nil, want error", tc.name)
			}
		})
	}

	// Verify weight=0 is accepted (excludes key from weighted routing per repo convention),
	// keyless keys: [] groups are preserved, and /v1 base-url values are preserved.
	validRaw := []byte(`config-version: 8
api-keys:
  openai-chat-responses:
    - name: keyless-v1
      base-url: https://api.example.com/v1
      keys: []
    - name: weight-zero-root
      base-url: http://localhost:8080/
      keys:
        - api-key: sk-zero
          weight: 0
`)
	if err := ValidateV8Config(validRaw); err != nil {
		t.Fatalf("ValidateV8Config(validRaw) unexpected error: %v", err)
	}
	validCfg, err := ParseConfigBytes(validRaw)
	if err != nil {
		t.Fatalf("ParseConfigBytes(validRaw) unexpected error: %v", err)
	}
	if len(validCfg.OpenAIChatResponses) != 2 {
		t.Fatalf("len(OpenAIChatResponses) = %d, want 2", len(validCfg.OpenAIChatResponses))
	}
	if validCfg.OpenAIChatResponses[0].BaseURL != "https://api.example.com/v1" || len(validCfg.OpenAIChatResponses[0].APIKeyEntries) != 0 {
		t.Fatalf("keyless group not preserved: %+v", validCfg.OpenAIChatResponses[0])
	}
	if validCfg.OpenAIChatResponses[1].BaseURL != "http://localhost:8080" {
		t.Fatalf("BaseURL = %q, want %q", validCfg.OpenAIChatResponses[1].BaseURL, "http://localhost:8080")
	}
	if validCfg.OpenAIChatResponses[1].APIKeyEntries[0].Weight == nil || *validCfg.OpenAIChatResponses[1].APIKeyEntries[0].Weight != 0 {
		t.Fatalf("weight 0 not preserved: %+v", validCfg.OpenAIChatResponses[1].APIKeyEntries[0])
	}

	// Verify direct SanitizeOpenAIChatResponses() drops invalid entries and preserves keyless + /v1.
	directCfg := &Config{
		OpenAIChatResponses: []OpenAIChatResponses{
			{Name: "   ", BaseURL: "https://api.example.com/v1"},
			{Name: "Valid-One", BaseURL: "https://api.example.com/v1/"},
			{Name: "valid-one", BaseURL: "https://dup.example.com/v1"},
			{Name: "Bad-Scheme", BaseURL: "ftp://example.com/v1"},
			{Name: "Valid-Two", BaseURL: "http://localhost:9000/custom/v1/", APIKeyEntries: []OpenAIChatResponsesAPIKey{{APIKey: " k1 ", ProxyURL: " http://p "}}},
		},
	}
	directCfg.SanitizeOpenAIChatResponses()
	if len(directCfg.OpenAIChatResponses) != 2 {
		t.Fatalf("direct SanitizeOpenAIChatResponses len = %d, want 2: %+v", len(directCfg.OpenAIChatResponses), directCfg.OpenAIChatResponses)
	}
	if directCfg.OpenAIChatResponses[0].Name != "Valid-One" || directCfg.OpenAIChatResponses[0].BaseURL != "https://api.example.com/v1" {
		t.Fatalf("directCfg[0] = %+v", directCfg.OpenAIChatResponses[0])
	}
	if directCfg.OpenAIChatResponses[1].Name != "Valid-Two" || directCfg.OpenAIChatResponses[1].BaseURL != "http://localhost:9000/custom/v1" {
		t.Fatalf("directCfg[1] = %+v", directCfg.OpenAIChatResponses[1])
	}
	if directCfg.OpenAIChatResponses[1].APIKeyEntries[0].APIKey != "k1" || directCfg.OpenAIChatResponses[1].APIKeyEntries[0].ProxyURL != "http://p" {
		t.Fatalf("directCfg[1].APIKeyEntries[0] = %+v", directCfg.OpenAIChatResponses[1].APIKeyEntries[0])
	}
}
