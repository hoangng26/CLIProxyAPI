package cliproxy

import (
	runtimeexecutor "github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor"
	"testing"

	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/config"
)

func TestRegisterExecutorForAuth_OpenAIChatResponsesUsesNamedExecutor(t *testing.T) {
	service := &Service{cfg: &config.Config{}, coreManager: coreauth.NewManager(nil, nil, nil)}
	auth := &coreauth.Auth{ID: "a", Provider: "openai-chat-responses-prod", Attributes: map[string]string{"provider_key": "openai-chat-responses-prod"}}
	service.registerExecutorForAuth(auth, true)
	resolved, ok := service.coreManager.Executor("openai-chat-responses-prod")
	if !ok {
		t.Fatal("expected OpenAI Chat Responses executor")
	}
	if _, ok := resolved.(*runtimeexecutor.OpenAIChatResponsesExecutor); !ok {
		t.Fatalf("executor type = %T", resolved)
	}
}

func TestOpenAIChatResponsesModelsRegisterUnderNamedProvider(t *testing.T) {
	service := &Service{cfg: &config.Config{OpenAIChatResponses: []config.OpenAIChatResponsesProvider{{
		Name: "prod", Models: []config.OpenAIChatResponsesModel{{Name: "gpt-5", Alias: "public-gpt"}},
	}}}, coreManager: coreauth.NewManager(nil, nil, nil)}
	auth := &coreauth.Auth{ID: "a", Provider: "openai-chat-responses-prod", Attributes: map[string]string{"auth_kind": coreauth.AuthKindAPIKey, "api_key": "key", "config_index": "0", "provider_key": "openai-chat-responses-prod"}}
	service.registerModelsForAuth(nil, auth)
	providers := GlobalModelRegistry().GetAvailableModelsByProvider("openai-chat-responses-prod")
	defer GlobalModelRegistry().UnregisterClient(auth.ID)
	for _, model := range providers {
		if model != nil && model.ID == "public-gpt" {
			return
		}
	}
	t.Fatalf("models = %v", providers)
}
