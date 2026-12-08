package synthesizer

import (
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestConfigSynthesizer_OpenAIChatResponses_MultiKeyAndOverrides(t *testing.T) {
	wsTrue := true
	wsFalse := false
	groupEnabled := true
	groupMaxIdle := 8
	weight1 := 3
	weight2 := 5
	requestRetry := 2
	rules := []config.RequestScopedErrorRule{
		{Status: 429, Match: []string{"rate_limit"}, Action: "retry"},
	}

	synth := NewConfigSynthesizer()
	ctx := &SynthesisContext{
		Config: &config.Config{
			OpenAIChatResponses: []config.OpenAIChatResponses{
				{
					Name:                "MyResponses",
					Priority:            10,
					Prefix:              "resp",
					BaseURL:             "https://api.example.com/v1",
					Websockets:          true,
					DisableCooling:      boolPointer(true),
					RequestRetry:        &requestRetry,
					RequestScopedErrors: rules,
					Headers: map[string]string{
						"X-Group": "val",
					},
					Models: []config.OpenAICompatibilityModel{
						{Name: "gpt-5", Alias: "gpt5"},
					},
					ConnectionPool: &config.ProxyConnectionPoolConfig{
						Enabled:             &groupEnabled,
						IdleConnTimeout:     "120s",
						MaxIdleConnsPerHost: &groupMaxIdle,
					},
					APIKeyEntries: []config.OpenAIChatResponsesAPIKey{
						{
							APIKey:     "key-inherit",
							Weight:     &weight1,
							ProxyURL:   "http://proxy1.local:8080",
							Websockets: nil,
							ConnectionPool: &config.ProxyConnectionPoolConfig{
								IdleConnTimeout: "45s",
							},
						},
						{
							APIKey:     "key-override-false",
							Weight:     &weight2,
							ProxyURL:   "http://proxy2.local:8080",
							Websockets: &wsFalse,
						},
						{
							APIKey:     "key-override-true",
							Websockets: &wsTrue,
						},
					},
				},
			},
		},
		Now:         time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
		IDGenerator: NewStableIDGenerator(),
	}

	auths, err := synth.Synthesize(ctx)
	if err != nil {
		t.Fatalf("Synthesize() error = %v", err)
	}
	if len(auths) != 3 {
		t.Fatalf("len(auths) = %d, want 3", len(auths))
	}

	byKey := make(map[string]*coreauth.Auth, len(auths))
	for _, a := range auths {
		byKey[a.Attributes["api_key"]] = a

		if a.Provider != "openai-chat-responses-myresponses" {
			t.Fatalf("Provider = %q, want openai-chat-responses-myresponses", a.Provider)
		}
		if a.Label != "MyResponses" {
			t.Fatalf("Label = %q, want MyResponses", a.Label)
		}
		if a.Prefix != "resp" {
			t.Fatalf("Prefix = %q, want resp", a.Prefix)
		}
		if got := a.Attributes["responses_name"]; got != "MyResponses" {
			t.Fatalf("responses_name = %q, want MyResponses", got)
		}
		if got, exists := a.Attributes["compat_name"]; exists || got != "" {
			t.Fatalf("compat_name must be empty/absent, got %q (exists=%v)", got, exists)
		}
		if got := a.Attributes["provider_key"]; got != "openai-chat-responses-myresponses" {
			t.Fatalf("provider_key = %q, want openai-chat-responses-myresponses", got)
		}
		if got := a.Attributes["base_url"]; got != "https://api.example.com/v1" {
			t.Fatalf("base_url = %q, want https://api.example.com/v1", got)
		}
		if got := a.Attributes["config_index"]; got != "0" {
			t.Fatalf("config_index = %q, want 0", got)
		}
		if got := a.Attributes["models_hash"]; got == "" {
			t.Fatal("models_hash must be populated")
		}
		if got := a.Attributes["priority"]; got != "10" {
			t.Fatalf("priority = %q, want 10", got)
		}
		if got := a.Attributes["header:X-Group"]; got != "val" {
			t.Fatalf("header:X-Group = %q, want val", got)
		}
		if v, ok := a.Metadata["disable_cooling"].(bool); !ok || !v {
			t.Fatalf("disable_cooling = %v, want true", a.Metadata["disable_cooling"])
		}
		if v, ok := a.Metadata["request_retry"].(int); !ok || v != 2 {
			t.Fatalf("request_retry = %v, want 2", a.Metadata["request_retry"])
		}
		if gotRules, ok := a.Metadata["request_scoped_errors"].([]config.RequestScopedErrorRule); !ok || len(gotRules) != 1 || gotRules[0].Action != "retry" {
			t.Fatalf("request_scoped_errors = %#v, want 1 rule", a.Metadata["request_scoped_errors"])
		}
	}

	first := byKey["key-inherit"]
	if first == nil {
		t.Fatal("missing auth for key-inherit")
	}
	if first.Attributes["websockets"] != "true" {
		t.Fatalf("key-inherit websockets = %q, want true", first.Attributes["websockets"])
	}
	if first.Attributes[coreauth.AttributeWeight] != "3" {
		t.Fatalf("key-inherit weight = %q, want 3", first.Attributes[coreauth.AttributeWeight])
	}
	if first.ProxyURL != "http://proxy1.local:8080" {
		t.Fatalf("key-inherit ProxyURL = %q, want http://proxy1.local:8080", first.ProxyURL)
	}
	if first.ProxyConnectionPool == nil || first.ProxyConnectionPool.Enabled == nil || !*first.ProxyConnectionPool.Enabled ||
		first.ProxyConnectionPool.IdleConnTimeout != "45s" ||
		first.ProxyConnectionPool.MaxIdleConnsPerHost == nil || *first.ProxyConnectionPool.MaxIdleConnsPerHost != 8 {
		t.Fatalf("key-inherit ProxyConnectionPool = %+v", first.ProxyConnectionPool)
	}

	second := byKey["key-override-false"]
	if second == nil {
		t.Fatal("missing auth for key-override-false")
	}
	if second.Attributes["websockets"] != "false" {
		t.Fatalf("key-override-false websockets = %q, want false", second.Attributes["websockets"])
	}
	if second.Attributes[coreauth.AttributeWeight] != "5" {
		t.Fatalf("key-override-false weight = %q, want 5", second.Attributes[coreauth.AttributeWeight])
	}
	if second.ProxyConnectionPool == nil || second.ProxyConnectionPool.IdleConnTimeout != "120s" {
		t.Fatalf("key-override-false ProxyConnectionPool = %+v, want inherited 120s", second.ProxyConnectionPool)
	}

	third := byKey["key-override-true"]
	if third == nil {
		t.Fatal("missing auth for key-override-true")
	}
	if third.Attributes["websockets"] != "true" {
		t.Fatalf("key-override-true websockets = %q, want true", third.Attributes["websockets"])
	}
}

func TestConfigSynthesizer_OpenAIChatResponses_KeylessAndDisabled(t *testing.T) {
	groupEnabled := true
	requestRetry := 1
	rules := []config.RequestScopedErrorRule{
		{Status: 400, Match: []string{"context_length"}, Action: "stop"},
	}

	synth := NewConfigSynthesizer()
	ctx := &SynthesisContext{
		Config: &config.Config{
			OpenAIChatResponses: []config.OpenAIChatResponses{
				{
					Name:          "DisabledGroup",
					Disabled:      true,
					BaseURL:       "https://disabled.example.com/v1",
					APIKeyEntries: []config.OpenAIChatResponsesAPIKey{{APIKey: "should-skip"}},
				},
				{
					Name:                "KeylessGroup",
					Priority:            4,
					Prefix:              "kl",
					BaseURL:             "http://localhost:8080/v1",
					Websockets:          false,
					DisableCooling:      boolPointer(false),
					RequestRetry:        &requestRetry,
					RequestScopedErrors: rules,
					Headers:             map[string]string{"X-Local": "yes"},
					Models:              []config.OpenAICompatibilityModel{{Name: "local-model"}},
					ConnectionPool: &config.ProxyConnectionPoolConfig{
						Enabled:         &groupEnabled,
						IdleConnTimeout: "30s",
					},
				},
				{
					Name:       "",
					BaseURL:    "http://localhost:9090/v1",
					Websockets: true,
				},
			},
		},
		Now:         time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
		IDGenerator: NewStableIDGenerator(),
	}

	auths, err := synth.Synthesize(ctx)
	if err != nil {
		t.Fatalf("Synthesize() error = %v", err)
	}
	if len(auths) != 2 {
		t.Fatalf("len(auths) = %d, want 2 (disabled group skipped)", len(auths))
	}

	keyless := auths[0]
	if keyless.Provider != "openai-chat-responses-keylessgroup" {
		t.Fatalf("keyless.Provider = %q, want openai-chat-responses-keylessgroup", keyless.Provider)
	}
	if keyless.Attributes["responses_name"] != "KeylessGroup" {
		t.Fatalf("keyless responses_name = %q, want KeylessGroup", keyless.Attributes["responses_name"])
	}
	if got, exists := keyless.Attributes["compat_name"]; exists || got != "" {
		t.Fatalf("compat_name must be absent, got %q (exists=%v)", got, exists)
	}
	if _, hasAPIKey := keyless.Attributes["api_key"]; hasAPIKey {
		t.Fatalf("keyless auth should not have api_key, got %q", keyless.Attributes["api_key"])
	}
	if keyless.Attributes["websockets"] != "false" {
		t.Fatalf("keyless websockets = %q, want false", keyless.Attributes["websockets"])
	}
	if keyless.Attributes["config_index"] != "1" {
		t.Fatalf("keyless config_index = %q, want 1", keyless.Attributes["config_index"])
	}
	if keyless.Attributes["priority"] != "4" {
		t.Fatalf("keyless priority = %q, want 4", keyless.Attributes["priority"])
	}
	if keyless.Attributes["models_hash"] == "" {
		t.Fatal("keyless models_hash must be populated")
	}
	if keyless.Attributes["header:X-Local"] != "yes" {
		t.Fatalf("keyless header:X-Local = %q, want yes", keyless.Attributes["header:X-Local"])
	}
	if keyless.ProxyConnectionPool == nil || keyless.ProxyConnectionPool.IdleConnTimeout != "30s" {
		t.Fatalf("keyless ProxyConnectionPool = %+v", keyless.ProxyConnectionPool)
	}
	if v, ok := keyless.Metadata["disable_cooling"].(bool); !ok || v {
		t.Fatalf("keyless disable_cooling = %v, want false", keyless.Metadata["disable_cooling"])
	}
	if v, ok := keyless.Metadata["request_retry"].(int); !ok || v != 1 {
		t.Fatalf("keyless request_retry = %v, want 1", keyless.Metadata["request_retry"])
	}

	unnamed := auths[1]
	if unnamed.Provider != "openai-chat-responses" {
		t.Fatalf("unnamed.Provider = %q, want openai-chat-responses", unnamed.Provider)
	}
	if unnamed.Attributes["websockets"] != "true" {
		t.Fatalf("unnamed websockets = %q, want true", unnamed.Attributes["websockets"])
	}
	if _, exists := unnamed.Attributes["compat_name"]; exists {
		t.Fatal("unnamed auth must not set compat_name")
	}
}
