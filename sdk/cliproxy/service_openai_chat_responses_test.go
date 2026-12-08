package cliproxy

import (
	"context"
	"slices"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/constant"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/pluginhost"
	internalregistry "github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	runtimeexecutor "github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

func TestOpenAIChatResponsesServiceExecutorAndModelRegistration(t *testing.T) {
	ctx := context.Background()
	reg := internalregistry.GetGlobalRegistry()

	primaryProviderKey := util.OpenAIChatResponsesProviderKey("Primary")
	keylessProviderKey := util.OpenAIChatResponsesProviderKey("Keyless")

	cfg := &config.Config{
		SDKConfig: config.SDKConfig{
			ForceModelPrefix: true,
		},
		OpenAIChatResponses: []config.OpenAIChatResponses{
			{
				Name:       "Primary",
				Prefix:     "teamA",
				BaseURL:    "https://responses.example.com/v1",
				Websockets: true,
				APIKeyEntries: []config.OpenAIChatResponsesAPIKey{
					{APIKey: "sk-resp-1"},
				},
				Models: []config.OpenAICompatibilityModel{
					{
						Name:             "gpt-5-upstream",
						Alias:            "gpt-5-public",
						DisplayName:      "GPT-5 Public",
						MaxContextLength: 400000,
						InputModalities:  []string{"text", "image"},
						OutputModalities: []string{"text"},
						Thinking:         &internalregistry.ThinkingSupport{Levels: []string{"low", "high"}},
						IsCompat:         true,
					},
				},
			},
			{
				Name:    "Keyless",
				BaseURL: "https://keyless-responses.example.com",
				Models: []config.OpenAICompatibilityModel{
					{Name: "gpt-5-mini", Alias: "mini-alias"},
				},
			},
		},
	}

	apiKeyRes, errLoad := NewAPIKeyClientProvider().Load(ctx, cfg)
	if errLoad != nil {
		t.Fatalf("APIKeyClientProvider.Load error: %v", errLoad)
	}
	if apiKeyRes.OpenAIChatResponsesCount != 1 {
		t.Fatalf("OpenAIChatResponsesCount = %d, want 1", apiKeyRes.OpenAIChatResponsesCount)
	}

	service := &Service{
		cfg:         cfg,
		coreManager: coreauth.NewManager(nil, nil, nil),
		pluginHost:  pluginhost.New(),
	}

	primaryAuth := &coreauth.Auth{
		ID:       "resp-primary-0",
		Provider: primaryProviderKey,
		Label:    "Primary",
		Prefix:   "teamA",
		Status:   coreauth.StatusActive,
		Attributes: map[string]string{
			"source":         "config:openai-chat-responses[primary-0]",
			"config_index":   "0",
			"base_url":       "https://responses.example.com/v1",
			"api_key":        "sk-resp-1",
			"provider_key":   primaryProviderKey,
			"responses_name": "Primary",
			"compat_name":    "Primary", // Even if compat_name were present, responses_name must win.
			"websockets":     "true",
		},
	}
	keylessAuth := &coreauth.Auth{
		ID:       "resp-keyless-0",
		Provider: keylessProviderKey,
		Label:    "Keyless",
		Status:   coreauth.StatusActive,
		Attributes: map[string]string{
			"source":         "config:openai-chat-responses[keyless-0]",
			"config_index":   "1",
			"base_url":       "https://keyless-responses.example.com",
			"provider_key":   keylessProviderKey,
			"responses_name": "Keyless",
			"websockets":     "false",
		},
	}

	for _, a := range []*coreauth.Auth{primaryAuth, keylessAuth} {
		if _, errReg := service.coreManager.Register(ctx, a); errReg != nil {
			t.Fatalf("register auth %s: %v", a.ID, errReg)
		}
		reg.UnregisterClient(a.ID)
		t.Cleanup(func() { reg.UnregisterClient(a.ID) })
	}

	service.registerAvailableExecutors(ctx, executorRegistrationOptions{
		includeBaseline: true,
		auths:           []*coreauth.Auth{primaryAuth, keylessAuth},
	})

	for _, providerKey := range []string{constant.OpenAIChatResponses, primaryProviderKey, keylessProviderKey} {
		exec, ok := service.coreManager.Executor(providerKey)
		if !ok || exec == nil {
			t.Fatalf("expected executor for %s", providerKey)
		}
		autoExec, isAuto := exec.(*runtimeexecutor.OpenAIChatResponsesAutoExecutor)
		if !isAuto {
			t.Fatalf("executor for %s = %T, want *executor.OpenAIChatResponsesAutoExecutor", providerKey, exec)
		}
		if !autoExec.UsesConfig(cfg) {
			t.Fatalf("executor for %s does not use current config", providerKey)
		}
	}

	cache := service.newOpenAIChatResponsesRegistrationCache()
	if cache == nil {
		t.Fatal("expected non-nil openAIChatResponsesRegistrationCache")
	}
	if !service.registerModelsForAuth(ctx, primaryAuth) {
		t.Fatal("registerModelsForAuth(primaryAuth) returned false")
	}
	if !service.registerModelsForAuth(ctx, keylessAuth) {
		t.Fatal("registerModelsForAuth(keylessAuth) returned false")
	}

	primaryModels := reg.GetModelsForClient(primaryAuth.ID)
	if len(primaryModels) != 1 {
		t.Fatalf("primaryModels len = %d, want 1 (%+v)", len(primaryModels), primaryModels)
	}
	m := primaryModels[0]
	if m.ID != "teamA/gpt-5-public" {
		t.Fatalf("model ID = %q, want %q", m.ID, "teamA/gpt-5-public")
	}
	if m.Type != constant.OpenAIChatResponses {
		t.Fatalf("model Type = %q, want %q", m.Type, constant.OpenAIChatResponses)
	}
	if m.DisplayName != "GPT-5 Public" || m.MaxContextLength != 400000 || !m.IsCompat {
		t.Fatalf("unexpected model metadata: %+v", m)
	}
	if !slices.Equal(m.SupportedInputModalities, []string{"text", "image"}) || !slices.Equal(m.SupportedOutputModalities, []string{"text"}) {
		t.Fatalf("unexpected modalities: in=%v out=%v", m.SupportedInputModalities, m.SupportedOutputModalities)
	}
	if m.Thinking == nil || !slices.Equal(m.Thinking.Levels, []string{"low", "high"}) {
		t.Fatalf("unexpected thinking support: %+v", m.Thinking)
	}

	if support := reg.GetResponsesWebSearchCapability("teamA/gpt-5-public"); support == nil || *support {
		t.Fatalf("GetResponsesWebSearchCapability = %v, want false", support)
	}

	// Verify keyless auth models registered as well.
	keylessModels := reg.GetModelsForClient(keylessAuth.ID)
	if len(keylessModels) != 1 || keylessModels[0].ID != "mini-alias" || keylessModels[0].Type != constant.OpenAIChatResponses {
		t.Fatalf("keylessModels = %+v, want [mini-alias] with type %q", keylessModels, constant.OpenAIChatResponses)
	}

	// Verify reload updates executor config and registered models cleanly.
	reloadedCfg := &config.Config{
		SDKConfig: config.SDKConfig{ForceModelPrefix: true},
		OpenAIChatResponses: []config.OpenAIChatResponses{
			{
				Name:    "Primary",
				Prefix:  "teamA",
				BaseURL: "https://responses.example.com/v1",
				APIKeyEntries: []config.OpenAIChatResponsesAPIKey{
					{APIKey: "sk-resp-1"},
				},
				Models: []config.OpenAICompatibilityModel{
					{Name: "gpt-5.1-upstream", Alias: "gpt-5.1-public"},
				},
			},
			{
				Name:     "Keyless",
				Disabled: true,
				BaseURL:  "https://keyless-responses.example.com",
				Models: []config.OpenAICompatibilityModel{
					{Name: "gpt-5-mini", Alias: "mini-alias"},
				},
			},
		},
	}
	service.applyConfigUpdate(reloadedCfg)

	reloadedExec, ok := service.coreManager.Executor(primaryProviderKey)
	if !ok {
		t.Fatalf("missing executor after reload for %s", primaryProviderKey)
	}
	appliedCfg := service.currentConfig()
	if autoExec, okAuto := reloadedExec.(*runtimeexecutor.OpenAIChatResponsesAutoExecutor); !okAuto || autoExec.UsesConfig(cfg) || !autoExec.UsesConfig(appliedCfg) {
		t.Fatalf("executor after reload = %T (usesOld=%v, usesApplied=%v), want OpenAIChatResponsesAutoExecutor bound to appliedCfg", reloadedExec, okAuto && autoExec.UsesConfig(cfg), okAuto && autoExec.UsesConfig(appliedCfg))
	}

	reloadedModels := reg.GetModelsForClient(primaryAuth.ID)
	if len(reloadedModels) != 1 || reloadedModels[0].ID != "teamA/gpt-5.1-public" {
		t.Fatalf("reloadedModels = %+v, want [teamA/gpt-5.1-public]", reloadedModels)
	}
	if disabledModels := reg.GetModelsForClient(keylessAuth.ID); len(disabledModels) != 0 {
		t.Fatalf("disabled keyless group still has models: %+v", disabledModels)
	}
}

func TestOpenAIChatResponsesUsageAccountingSemantics(t *testing.T) {
	detail := usage.EnsureTokenBreakdownForProvider(usage.Detail{
		InputTokens:     100,
		CachedTokens:    20,
		CacheReadTokens: 20,
		OutputTokens:    50,
		ReasoningTokens: 10,
		TotalTokens:     150,
	}, "", "OpenAIChatResponsesAutoExecutor")

	if detail.TokenBreakdown.Quality != usage.TokenAccountingQualityComplete {
		t.Fatalf("TokenBreakdown.Quality = %q, want %q", detail.TokenBreakdown.Quality, usage.TokenAccountingQualityComplete)
	}
	if detail.TokenBreakdown.Input.UncachedTokens != 80 || detail.TokenBreakdown.Input.CacheReadTokens != 20 {
		t.Fatalf("unexpected input breakdown: %+v", detail.TokenBreakdown.Input)
	}
	if detail.TokenBreakdown.Output.NonReasoningTokens != 40 || detail.TokenBreakdown.Output.ReasoningTokens != 10 {
		t.Fatalf("unexpected output breakdown: %+v", detail.TokenBreakdown.Output)
	}
}
