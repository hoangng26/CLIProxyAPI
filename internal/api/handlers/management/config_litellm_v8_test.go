package management

import (
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestResolveLiteLLMAPIKeyProxyURL(t *testing.T) {
	cfg := &config.Config{
		LiteLLM: []config.LiteLLMProvider{
			{
				Name:    "primary",
				BaseURL: "https://litellm.example.com",
				APIKeyEntries: []config.OpenAICompatibilityAPIKey{
					{APIKey: "sk-litellm-1", ProxyURL: "http://127.0.0.1:9090"},
				},
			},
		},
	}
	auth := &coreauth.Auth{
		Provider: "litellm-primary",
		Attributes: map[string]string{
			"compat_name":  "primary",
			"provider_key": "litellm-primary",
			"api_key":      "sk-litellm-1",
		},
	}
	got := proxyURLFromAPIKeyConfig(cfg, auth)
	if got != "http://127.0.0.1:9090" {
		t.Fatalf("proxyURLFromAPIKeyConfig() = %q, want %q", got, "http://127.0.0.1:9090")
	}
}
