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
