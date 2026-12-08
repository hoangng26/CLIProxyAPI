package auth

import (
	"net/http"
	"testing"

	internalconfig "github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

func TestLiteLLMUpstreamResolutionAndScopedErrors(t *testing.T) {
	cfg := &internalconfig.Config{
		LiteLLM: []internalconfig.LiteLLMProvider{
			{
				Name:    "Primary",
				BaseURL: "https://litellm.example.com",
				Models: []internalconfig.OpenAICompatibilityModel{
					{Name: "openai/gpt-4o", Alias: "gpt-4o", ForceMapping: true},
				},
				RequestScopedErrors: []internalconfig.RequestScopedErrorRule{
					{Status: http.StatusPaymentRequired, Action: "stop"},
				},
			},
		},
	}

	auth := &Auth{
		ID:       "litellm-1",
		Provider: "litellm-primary",
		Attributes: map[string]string{
			"compat_name":  "Primary",
			"provider_key": "litellm-primary",
			"config_index": "0",
		},
	}

	if got := resolveUpstreamModelForLiteLLM(cfg, auth, "gpt-4o"); got != "openai/gpt-4o" {
		t.Fatalf("resolveUpstreamModelForLiteLLM() = %q, want %q", got, "openai/gpt-4o")
	}

	rules := ResolveRequestScopedErrorRules(auth, cfg)
	if len(rules) != 1 || rules[0].Status != http.StatusPaymentRequired {
		t.Fatalf("unexpected request scoped error rules: %+v", rules)
	}
}

func TestLiteLLMDoesNotCollideWithOpenAICompatAtSameIndex(t *testing.T) {
	disable := true
	cfg := &internalconfig.Config{
		OpenAICompatibility: []internalconfig.OpenAICompatibility{
			{
				Name:    "other-compat",
				BaseURL: "https://compat.example.com/v1",
				Models: []internalconfig.OpenAICompatibilityModel{
					{Name: "compat-upstream", Alias: "gpt-4o"},
				},
			},
		},
		LiteLLM: []internalconfig.LiteLLMProvider{
			{
				Name:           "Primary",
				BaseURL:        "https://litellm.example.com",
				DisableCooling: &disable,
				Models: []internalconfig.OpenAICompatibilityModel{
					{Name: "litellm-upstream", Alias: "gpt-4o", ForceMapping: true},
				},
			},
		},
	}

	keylessAuth := &Auth{
		ID:       "litellm-keyless-0",
		Provider: "litellm-primary",
		Attributes: map[string]string{
			"auth_kind":    "apikey",
			"compat_name":  "Primary",
			"provider_key": "litellm-primary",
			"config_index": "0",
		},
	}

	if keylessAuth.AuthKind() != AuthKindAPIKey {
		t.Fatalf("AuthKind() = %q, want %q", keylessAuth.AuthKind(), AuthKindAPIKey)
	}
	if isConfiguredOpenAICompatAuth(keylessAuth) {
		t.Fatalf("isConfiguredOpenAICompatAuth(litellm) must be false")
	}
	if pool := resolveOpenAICompatUpstreamModelPool(cfg, keylessAuth, "gpt-4o"); len(pool) != 0 {
		t.Fatalf("resolveOpenAICompatUpstreamModelPool(litellm) leaked compat pool: %v", pool)
	}
	if got := (&Manager{}).applyAPIKeyModelAliasWithRouting(&apiKeyModelRoutingSnapshot{config: cfg}, keylessAuth, "gpt-4o"); got != "litellm-upstream" {
		t.Fatalf("applyAPIKeyModelAliasWithRouting() = %q, want %q", got, "litellm-upstream")
	}
	entries := configuredModelAliasEntries(cfg, keylessAuth)
	if len(entries) != 1 || entries[0].GetName() != "litellm-upstream" {
		t.Fatalf("configuredModelAliasEntries() = %+v, want litellm-upstream", entries)
	}
	if disabled, ok := providerCoolingOverrideForAuth(keylessAuth, cfg); !ok || !disabled {
		t.Fatalf("providerCoolingOverrideForAuth() = (%v, %v), want (true, true)", disabled, ok)
	}
}
