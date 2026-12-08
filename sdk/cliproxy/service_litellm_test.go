package cliproxy

import (
	"context"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestServiceLiteLLMExecutorAndModelRegistration(t *testing.T) {
	cfg := &config.Config{
		LiteLLM: []config.LiteLLMProvider{
			{
				Name:           "Primary",
				BaseURL:        "https://litellm.example.com",
				Prefix:         "lt",
				ExcludedModels: []string{"legacy-*"},
				Models: []config.OpenAICompatibilityModel{
					{Name: "openai/gpt-4o", Alias: "gpt-4o", DisplayName: "GPT-4o"},
					{Name: "legacy-1", Alias: "legacy-1"},
				},
			},
		},
	}

	s := &Service{
		cfg:         cfg,
		coreManager: coreauth.NewManager(nil, nil, nil),
	}

	auth := &coreauth.Auth{
		ID:       "litellm-auth-1",
		Provider: "litellm-primary",
		Prefix:   "lt",
		Attributes: map[string]string{
			"base_url":     "https://litellm.example.com",
			"compat_name":  "Primary",
			"provider_key": "litellm-primary",
			"config_index": "0",
		},
	}

	if _, errReg := s.coreManager.Register(context.Background(), auth); errReg != nil {
		t.Fatalf("Register() error = %v", errReg)
	}
	s.ensureExecutorsForAuth(auth)
	exec, ok := s.coreManager.Executor("litellm-primary")
	if !ok || exec == nil {
		t.Fatalf("expected LiteLLMExecutor registered for litellm-primary")
	}
	if exec.Identifier() != "litellm-primary" {
		t.Fatalf("Identifier() = %q, want %q", exec.Identifier(), "litellm-primary")
	}

	s.registerModelsForAuth(context.Background(), auth)
	t.Cleanup(func() {
		GlobalModelRegistry().UnregisterClient(auth.ID)
	})

	models := GlobalModelRegistry().GetModelsForClient(auth.ID)
	if len(models) != 2 || models[0].ID != "gpt-4o" || models[1].ID != "lt/gpt-4o" || models[0].Type != "litellm" || models[1].Type != "litellm" {
		t.Fatalf("unexpected registered models: %+v", models)
	}
}
