package auth

import (
	"context"
	"net/http"
	"slices"
	"testing"

	internalconfig "github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/constant"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

func TestOpenAIChatResponsesRoutingAndCapabilities(t *testing.T) {
	ctx := context.Background()
	reg := registry.GetGlobalRegistry()

	disableCooling := true
	primaryProvider := util.OpenAIChatResponsesProviderKey("Primary")
	keylessProvider := util.OpenAIChatResponsesProviderKey("Keyless")

	cfg := &internalconfig.Config{
		OpenAIChatResponses: []internalconfig.OpenAIChatResponses{
			{
				Name:           "Primary",
				Prefix:         "teamA",
				BaseURL:        "https://responses.example.com/v1",
				DisableCooling: &disableCooling,
				APIKeyEntries: []internalconfig.OpenAIChatResponsesAPIKey{
					{APIKey: "sk-resp-1"},
				},
				Models: []internalconfig.OpenAICompatibilityModel{
					{
						Name:     "gpt-5-upstream",
						Alias:    "gpt-5-alias",
						Thinking: &registry.ThinkingSupport{Levels: []string{"low", "high"}},
						IsCompat: true,
					},
					{
						Name:  "pool-model-a",
						Alias: "pooled-alias",
					},
					{
						Name:  "pool-model-b",
						Alias: "pooled-alias",
					},
				},
				RequestScopedErrors: []internalconfig.RequestScopedErrorRule{
					{
						Status: 400,
						Match:  []string{"responses_rule_stop"},
						Action: "stop",
					},
				},
			},
			{
				Name:    "Keyless",
				BaseURL: "https://keyless.example.com",
				Models: []internalconfig.OpenAICompatibilityModel{
					{
						Name:  "keyless-upstream",
						Alias: "keyless-alias",
					},
				},
				RequestScopedErrors: []internalconfig.RequestScopedErrorRule{
					{
						Status: 429,
						Match:  []string{"keyless_quota"},
						Action: "continue",
					},
				},
			},
		},
	}

	keyedAuth := &Auth{
		ID:       "auth-resp-primary",
		Provider: primaryProvider,
		Label:    "Primary",
		Prefix:   "teamA",
		Status:   StatusActive,
		Attributes: map[string]string{
			AttributeSource:      "config:openai-chat-responses[primary-0]",
			AttributeConfigIndex: "0",
			AttributeAPIKey:      "sk-resp-1",
			"base_url":           "https://responses.example.com/v1",
			"provider_key":       primaryProvider,
			"responses_name":     "Primary",
		},
	}
	keylessAuth := &Auth{
		ID:       "auth-resp-keyless",
		Provider: keylessProvider,
		Label:    "Keyless",
		Status:   StatusActive,
		Attributes: map[string]string{
			AttributeSource:      "config:openai-chat-responses[keyless-0]",
			AttributeConfigIndex: "1",
			"base_url":           "https://keyless.example.com",
			"provider_key":       keylessProvider,
			"responses_name":     "Keyless",
		},
	}
	bareProviderAuth := &Auth{
		ID:       "auth-resp-bare",
		Provider: primaryProvider,
		Status:   StatusActive,
	}

	for _, a := range []*Auth{keyedAuth, keylessAuth} {
		if !isConfiguredModelRoutingAuth(a) {
			t.Fatalf("isConfiguredModelRoutingAuth(%s) = false, want true", a.ID)
		}
		if !isConfiguredOpenAIChatResponsesAuth(a) {
			t.Fatalf("isConfiguredOpenAIChatResponsesAuth(%s) = false, want true", a.ID)
		}
	}

	m := NewManager(nil, nil, nil)
	m.SetConfig(cfg)
	if _, errReg := m.Register(ctx, keyedAuth); errReg != nil {
		t.Fatalf("register keyedAuth: %v", errReg)
	}
	if _, errReg := m.Register(ctx, keylessAuth); errReg != nil {
		t.Fatalf("register keylessAuth: %v", errReg)
	}
	if _, errReg := m.Register(ctx, bareProviderAuth); errReg != nil {
		t.Fatalf("register bareProviderAuth: %v", errReg)
	}

	// Alias resolution (including prefix + thinking suffix preservation).
	if got := m.ResolveExecutionModel(keyedAuth, "teamA/gpt-5-alias(high)"); got != "gpt-5-upstream(high)" {
		t.Fatalf("ResolveExecutionModel(keyed) = %q, want %q", got, "gpt-5-upstream(high)")
	}
	if got := m.ResolveExecutionModel(keylessAuth, "keyless-alias"); got != "keyless-upstream" {
		t.Fatalf("ResolveExecutionModel(keyless) = %q, want %q", got, "keyless-upstream")
	}

	// Model pooling when multiple upstream models share one alias.
	pool1, pooled, _, routing := m.executionModelCandidatesWithAlias(keyedAuth, "teamA/pooled-alias")
	if !pooled || len(pool1) != 2 {
		t.Fatalf("pooled candidates = %v (pooled=%v), want 2 pooled models", pool1, pooled)
	}
	pool2, _, _, _ := m.executionModelCandidatesWithAlias(keyedAuth, "teamA/pooled-alias")
	if slices.Equal(pool1, pool2) {
		t.Fatalf("expected pool rotation across calls, got %v then %v", pool1, pool2)
	}

	// ResolvedModelInfo / IsCompat and model Type.
	req := attachResolvedAPIKeyModelInfo(routing, cliproxyexecutor.Request{}, keyedAuth, "teamA/gpt-5-alias", "gpt-5-upstream")
	info, okInfo := ResolvedModelInfo(req)
	if !okInfo || info == nil {
		t.Fatal("ResolvedModelInfo returned false/nil")
	}
	if info.Type != constant.OpenAIChatResponses {
		t.Fatalf("ResolvedModelInfo.Type = %q, want %q", info.Type, constant.OpenAIChatResponses)
	}
	if !info.IsCompat {
		t.Fatal("ResolvedModelInfo.IsCompat = false, want true")
	}
	if info.Thinking == nil || !slices.Equal(info.Thinking.Levels, []string{"low", "high"}) {
		t.Fatalf("ResolvedModelInfo.Thinking = %+v, want [low high]", info.Thinking)
	}

	// Keyless default thinking capability and model Type.
	keylessReq := attachResolvedAPIKeyModelInfo(routing, cliproxyexecutor.Request{}, keylessAuth, "keyless-alias", "keyless-upstream")
	keylessInfo, okKeyless := ResolvedModelInfo(keylessReq)
	if !okKeyless || keylessInfo == nil {
		t.Fatal("ResolvedModelInfo(keyless) returned false/nil")
	}
	if keylessInfo.Type != constant.OpenAIChatResponses {
		t.Fatalf("keylessInfo.Type = %q, want %q", keylessInfo.Type, constant.OpenAIChatResponses)
	}
	if keylessInfo.IsCompat {
		t.Fatal("keylessInfo.IsCompat = true, want false")
	}

	// request-scoped-errors lookup (with config_index and bare provider fallback).
	if rules := extractRequestScopedErrorRules(keyedAuth, cfg); len(rules) != 1 || rules[0].Action != "stop" {
		t.Fatalf("extractRequestScopedErrorRules(keyedAuth) = %+v, want 1 stop rule", rules)
	}
	if rules := extractRequestScopedErrorRules(keylessAuth, cfg); len(rules) != 1 || rules[0].Action != "continue" {
		t.Fatalf("extractRequestScopedErrorRules(keylessAuth) = %+v, want 1 continue rule", rules)
	}
	if rules := extractRequestScopedErrorRules(bareProviderAuth, cfg); len(rules) != 1 || rules[0].Action != "stop" {
		t.Fatalf("extractRequestScopedErrorRules(bareProviderAuth) = %+v, want 1 stop rule via provider fallback", rules)
	}

	// providerCoolingOverrideForAuth respects DisableCooling on OpenAIChatResponses.
	if disabled, okOverride := providerCoolingOverrideForAuth(keyedAuth, cfg); !okOverride || !disabled {
		t.Fatalf("providerCoolingOverrideForAuth = (%v, %v), want (true, true)", disabled, okOverride)
	}

	// Verify Execute uses request-scoped-errors for bare provider auth.
	reg.RegisterClient(bareProviderAuth.ID, primaryProvider, []*registry.ModelInfo{{ID: "bare-model"}})
	t.Cleanup(func() { reg.UnregisterClient(bareProviderAuth.ID) })
	m.RegisterExecutor(&mockCustomErrorExecutor{
		identifier: primaryProvider,
		executeFn: func(context.Context, *Auth, cliproxyexecutor.Request, cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
			return cliproxyexecutor.Response{}, customStatusError{code: http.StatusBadRequest, msg: "responses_rule_stop"}
		},
	})
	if _, errExec := m.Execute(ctx, []string{primaryProvider}, cliproxyexecutor.Request{Model: "bare-model"}, cliproxyexecutor.Options{}); errExec == nil {
		t.Fatal("expected execution error, got nil")
	}
	if updated, _ := m.GetByID(bareProviderAuth.ID); updated.Unavailable || !updated.NextRetryAfter.IsZero() {
		t.Fatal("expected bareProviderAuth not to enter cooldown when request-scoped rule stops")
	}
}
