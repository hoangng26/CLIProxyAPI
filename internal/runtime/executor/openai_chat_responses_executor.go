package executor

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/constant"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/misc"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	log "github.com/sirupsen/logrus"
)

const openAIChatResponsesDefaultUserAgent = "cli-proxy-openai-chat-responses"

// OpenAIChatResponsesExecutor implements an HTTP executor for OpenAI Responses-compatible
// named provider groups, supporting all 5 inbound client protocols.
type OpenAIChatResponsesExecutor struct {
	provider string
	cfg      *config.Config
}

// NewOpenAIChatResponsesExecutor creates an executor bound to a provider key
// (e.g. "openai-chat-responses-primary").
func NewOpenAIChatResponsesExecutor(provider string, cfg *config.Config) *OpenAIChatResponsesExecutor {
	return &OpenAIChatResponsesExecutor{
		provider: strings.TrimSpace(provider),
		cfg:      cfg,
	}
}

// Identifier implements cliproxyauth.ProviderExecutor.
func (e *OpenAIChatResponsesExecutor) Identifier() string {
	if e == nil || e.provider == "" {
		return constant.OpenAIChatResponses
	}
	return e.provider
}

// UsesConfig reports whether the executor is bound to the provided config snapshot.
func (e *OpenAIChatResponsesExecutor) UsesConfig(cfg *config.Config) bool {
	return e != nil && e.cfg == cfg
}

// SupportsApplyPatch reports the actual executor contract, independent of its provider name.
func (e *OpenAIChatResponsesExecutor) SupportsApplyPatch() bool { return e != nil }

// PrepareRequest injects credentials and custom headers into an outgoing HTTP request.
func (e *OpenAIChatResponsesExecutor) PrepareRequest(req *http.Request, auth *cliproxyauth.Auth) error {
	if req == nil {
		return nil
	}
	_, apiKey := e.resolveCredentials(auth)
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	} else {
		req.Header.Del("Authorization")
	}
	ensureOpenAIChatResponsesUserAgent(req)
	var attrs map[string]string
	if auth != nil {
		attrs = auth.Attributes
	}
	util.ApplyCustomHeadersFromAttrs(req, attrs)
	return nil
}

// HttpRequest injects credentials into req and executes it using the proxy-aware HTTP client.
func (e *OpenAIChatResponsesExecutor) HttpRequest(ctx context.Context, auth *cliproxyauth.Auth, req *http.Request) (*http.Response, error) {
	if req == nil {
		return nil, fmt.Errorf("openai chat responses executor: request is nil")
	}
	if ctx == nil {
		ctx = req.Context()
	}
	httpReq := req.WithContext(ctx)
	if err := e.PrepareRequest(httpReq, auth); err != nil {
		return nil, err
	}
	httpClient := helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)
	return httpClient.Do(httpReq)
}

// Refresh is a no-op for API-key/keyless OpenAI Chat Responses credentials.
func (e *OpenAIChatResponsesExecutor) Refresh(ctx context.Context, auth *cliproxyauth.Auth) (*cliproxyauth.Auth, error) {
	log.Debugf("openai chat responses executor: refresh called")
	if refreshed, handled, err := helps.RefreshAuthViaHome(ctx, e.cfg, auth); handled {
		return refreshed, err
	}
	if openAICompatAuthHasRefreshToken(auth) {
		provider := e.Identifier()
		if provider == "" && auth != nil {
			provider = strings.TrimSpace(auth.Provider)
		}
		return nil, fmt.Errorf("openai chat responses executor cannot refresh oauth credentials for provider %s", provider)
	}
	return auth, nil
}

func (e *OpenAIChatResponsesExecutor) resolveCredentials(auth *cliproxyauth.Auth) (baseURL, apiKey string) {
	if auth == nil || auth.Attributes == nil {
		return "", ""
	}
	baseURL = strings.TrimSpace(auth.Attributes["base_url"])
	apiKey = strings.TrimSpace(auth.Attributes["api_key"])
	return baseURL, apiKey
}

func (e *OpenAIChatResponsesExecutor) resolveGroupConfig(auth *cliproxyauth.Auth, req cliproxyexecutor.Request) *config.OpenAIChatResponses {
	if auth == nil {
		return nil
	}
	if e != nil && e.cfg != nil {
		if e.cfg.Home.Enabled {
			var options struct {
				SupportPromptCacheKey bool                              `json:"support-prompt-cache-key"`
				Models                []config.OpenAICompatibilityModel `json:"models"`
			}
			present := false
			if auth.Metadata != nil {
				if rawOptions, exists := auth.Metadata["credential_options"]; exists {
					if data, errMarshal := json.Marshal(rawOptions); errMarshal == nil {
						present = json.Unmarshal(data, &options) == nil
					}
				}
			}
			if auth.Attributes != nil {
				if raw, exists := auth.Attributes["support_prompt_cache_key"]; exists {
					if value, errParse := strconv.ParseBool(strings.TrimSpace(raw)); errParse == nil {
						options.SupportPromptCacheKey = value
						present = true
					}
				}
			}
			if model, ok := cliproxyauth.ResolvedHomeModelOptions(req); ok {
				options.Models = []config.OpenAICompatibilityModel{model}
				present = true
			}
			if present {
				return &config.OpenAIChatResponses{
					Name:                  auth.Attributes["responses_name"],
					SupportPromptCacheKey: options.SupportPromptCacheKey,
					Models:                options.Models,
				}
			}
		}

		if auth.AuthSourceKind() == cliproxyauth.AuthSourceConfig && auth.Attributes != nil {
			if rawIndex := strings.TrimSpace(auth.Attributes["config_index"]); rawIndex != "" {
				if configIndex, errIndex := strconv.Atoi(rawIndex); errIndex == nil && configIndex >= 0 && configIndex < len(e.cfg.OpenAIChatResponses) {
					group := &e.cfg.OpenAIChatResponses[configIndex]
					if !group.Disabled {
						return group
					}
				}
			}
		}

		candidates := make([]string, 0, 4)
		if auth.Attributes != nil {
			if v := strings.TrimSpace(auth.Attributes["responses_name"]); v != "" {
				candidates = append(candidates, v)
			}
			if v := strings.TrimSpace(auth.Attributes["provider_key"]); v != "" {
				candidates = append(candidates, v)
			}
		}
		if v := strings.TrimSpace(auth.Provider); v != "" {
			candidates = append(candidates, v)
		}
		if v := strings.TrimSpace(e.provider); v != "" {
			candidates = append(candidates, v)
		}
		for i := range e.cfg.OpenAIChatResponses {
			group := &e.cfg.OpenAIChatResponses[i]
			if group.Disabled {
				continue
			}
			providerKey := util.OpenAIChatResponsesProviderKey(group.Name)
			for _, candidate := range candidates {
				if candidate != "" && (strings.EqualFold(candidate, group.Name) || strings.EqualFold(candidate, providerKey)) {
					return group
				}
			}
		}

		baseURL, _ := e.resolveCredentials(auth)
		normalizedBase := strings.TrimRight(baseURL, "/")
		if normalizedBase != "" {
			for i := range e.cfg.OpenAIChatResponses {
				group := &e.cfg.OpenAIChatResponses[i]
				if group.Disabled {
					continue
				}
				if strings.EqualFold(normalizedBase, strings.TrimRight(strings.TrimSpace(group.BaseURL), "/")) {
					return group
				}
			}
		}
	}

	if auth.Attributes != nil {
		if raw, exists := auth.Attributes["support_prompt_cache_key"]; exists {
			if value, errParse := strconv.ParseBool(strings.TrimSpace(raw)); errParse == nil {
				return &config.OpenAIChatResponses{
					Name:                  strings.TrimSpace(auth.Attributes["responses_name"]),
					SupportPromptCacheKey: value,
				}
			}
		}
	}
	return nil
}

func (e *OpenAIChatResponsesExecutor) applyHTTPHeaders(req *http.Request, auth *cliproxyauth.Auth, apiKey string, stream bool, clientHeaders ...http.Header) {
	if req == nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	if stream {
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("Cache-Control", "no-cache")
	}
	ensureOpenAIChatResponsesUserAgent(req, clientHeaders...)
	var attrs map[string]string
	if auth != nil {
		attrs = auth.Attributes
	}
	util.ApplyCustomHeadersFromAttrs(req, attrs, clientHeaders...)
}

func (e *OpenAIChatResponsesExecutor) recordUpstreamRequest(ctx context.Context, auth *cliproxyauth.Auth, endpointURL string, headers http.Header, body []byte) {
	var authID, authLabel, authType, authValue string
	if auth != nil {
		authID = auth.ID
		authLabel = auth.Label
		authType, authValue = auth.AccountInfo()
	}
	helps.RecordAPIRequest(ctx, e.cfg, helps.UpstreamRequestLog{
		URL:       endpointURL,
		Method:    http.MethodPost,
		Headers:   headers,
		Body:      body,
		Provider:  e.Identifier(),
		AuthID:    authID,
		AuthLabel: authLabel,
		AuthType:  authType,
		AuthValue: authValue,
	})
}

func ensureOpenAIChatResponsesUserAgent(r *http.Request, clientHeaders ...http.Header) {
	if r == nil {
		return
	}
	misc.EnsureHeader(r.Header, util.ResolveClientHeaders(r, clientHeaders...), "User-Agent", openAIChatResponsesDefaultUserAgent)
}

// OpenAIChatResponsesAutoExecutor routes OpenAI Chat-to-Responses requests to the
// WebSocket transport only when the downstream transport is WebSocket and the selected
// auth enables WebSockets. Otherwise it delegates to the HTTP executor.
type OpenAIChatResponsesAutoExecutor struct {
	httpExec *OpenAIChatResponsesExecutor
	wsExec   *OpenAIChatResponsesWebsocketsExecutor
}

// NewOpenAIChatResponsesAutoExecutor creates an auto-routing executor bound to a provider key.
func NewOpenAIChatResponsesAutoExecutor(provider string, cfg *config.Config) *OpenAIChatResponsesAutoExecutor {
	return &OpenAIChatResponsesAutoExecutor{
		httpExec: NewOpenAIChatResponsesExecutor(provider, cfg),
		wsExec:   NewOpenAIChatResponsesWebsocketsExecutor(provider, cfg),
	}
}

// Identifier implements cliproxyauth.ProviderExecutor.
func (e *OpenAIChatResponsesAutoExecutor) Identifier() string {
	if e != nil && e.httpExec != nil {
		return e.httpExec.Identifier()
	}
	if e != nil && e.wsExec != nil {
		return e.wsExec.Identifier()
	}
	return constant.OpenAIChatResponses
}

// UsesConfig reports whether the executor is bound to the provided config snapshot.
func (e *OpenAIChatResponsesAutoExecutor) UsesConfig(cfg *config.Config) bool {
	return e != nil && e.httpExec != nil && e.httpExec.UsesConfig(cfg)
}

// SupportsApplyPatch requires both selectable transports to support apply_patch.
func (e *OpenAIChatResponsesAutoExecutor) SupportsApplyPatch() bool {
	return e != nil && e.httpExec != nil && e.wsExec != nil && e.httpExec.SupportsApplyPatch() && e.wsExec.SupportsApplyPatch()
}

// PrepareRequest injects credentials and custom headers into an outgoing HTTP request.
func (e *OpenAIChatResponsesAutoExecutor) PrepareRequest(req *http.Request, auth *cliproxyauth.Auth) error {
	if e == nil || e.httpExec == nil {
		return nil
	}
	return e.httpExec.PrepareRequest(req, auth)
}

// HttpRequest injects credentials into req and executes it using the proxy-aware HTTP client.
func (e *OpenAIChatResponsesAutoExecutor) HttpRequest(ctx context.Context, auth *cliproxyauth.Auth, req *http.Request) (*http.Response, error) {
	if e == nil || e.httpExec == nil {
		return nil, fmt.Errorf("openai chat responses auto executor: http executor is nil")
	}
	return e.httpExec.HttpRequest(ctx, auth, req)
}

// Execute executes a non-streaming request, routing to WebSocket when enabled.
func (e *OpenAIChatResponsesAutoExecutor) Execute(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	if e == nil || e.httpExec == nil || e.wsExec == nil {
		return cliproxyexecutor.Response{}, fmt.Errorf("openai chat responses auto executor: executor is nil")
	}
	if cliproxyexecutor.DownstreamWebsocket(ctx) && authWebsocketsEnabled(auth) {
		return e.wsExec.Execute(ctx, auth, req, opts)
	}
	if cliproxyexecutor.RequiredUpstreamWebsocket(ctx) {
		return cliproxyexecutor.Response{}, cliproxyexecutor.NewUpstreamWebsocketReplayRequiredError()
	}
	return e.httpExec.Execute(ctx, auth, req, opts)
}

// ExecuteStream executes a streaming request, routing to WebSocket when enabled.
func (e *OpenAIChatResponsesAutoExecutor) ExecuteStream(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (*cliproxyexecutor.StreamResult, error) {
	if e == nil || e.httpExec == nil || e.wsExec == nil {
		return nil, fmt.Errorf("openai chat responses auto executor: executor is nil")
	}
	if cliproxyexecutor.DownstreamWebsocket(ctx) && authWebsocketsEnabled(auth) {
		return e.wsExec.ExecuteStream(ctx, auth, req, opts)
	}
	if cliproxyexecutor.RequiredUpstreamWebsocket(ctx) {
		return nil, cliproxyexecutor.NewUpstreamWebsocketReplayRequiredError()
	}
	return e.httpExec.ExecuteStream(ctx, auth, req, opts)
}

// Refresh delegates credential refresh to the underlying HTTP executor.
func (e *OpenAIChatResponsesAutoExecutor) Refresh(ctx context.Context, auth *cliproxyauth.Auth) (*cliproxyauth.Auth, error) {
	if e == nil || e.httpExec == nil {
		return nil, fmt.Errorf("openai chat responses auto executor: http executor is nil")
	}
	return e.httpExec.Refresh(ctx, auth)
}

// CountTokens delegates token counting to the underlying HTTP executor.
func (e *OpenAIChatResponsesAutoExecutor) CountTokens(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	if e == nil || e.httpExec == nil {
		return cliproxyexecutor.Response{}, fmt.Errorf("openai chat responses auto executor: http executor is nil")
	}
	return e.httpExec.CountTokens(ctx, auth, req, opts)
}

// CloseExecutionSession closes any active upstream WebSocket session for sessionID.
func (e *OpenAIChatResponsesAutoExecutor) CloseExecutionSession(sessionID string) {
	if e == nil || e.wsExec == nil {
		return
	}
	e.wsExec.CloseExecutionSession(sessionID)
}

// SharesExecutionSessionsWith reports whether two executors share the same WebSocket session store.
func (e *OpenAIChatResponsesAutoExecutor) SharesExecutionSessionsWith(other cliproxyauth.ProviderExecutor) bool {
	if e == nil || e.wsExec == nil {
		return false
	}
	return e.wsExec.SharesExecutionSessionsWith(other)
}

// CloseAuthExecutionSessions closes all active upstream WebSocket sessions bound to authID.
func (e *OpenAIChatResponsesAutoExecutor) CloseAuthExecutionSessions(authID string) {
	if e == nil || e.wsExec == nil {
		return
	}
	e.wsExec.CloseAuthExecutionSessions(authID)
}

// UpstreamDisconnectChan returns the upstream disconnect notification channel for sessionID.
func (e *OpenAIChatResponsesAutoExecutor) UpstreamDisconnectChan(sessionID string) <-chan error {
	if e == nil || e.wsExec == nil {
		return nil
	}
	return e.wsExec.UpstreamDisconnectChan(sessionID)
}
