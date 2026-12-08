package executor

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

// LiteLLMExecutor forwards native OpenAI Chat Completions, OpenAI Responses, and
// Anthropic Messages requests directly to a LiteLLM Proxy instance.
type LiteLLMExecutor struct {
	provider string
	cfg      *config.Config
}

// NewLiteLLMExecutor creates a native passthrough executor bound to provider (e.g. "litellm-primary").
func NewLiteLLMExecutor(provider string, cfg *config.Config) *LiteLLMExecutor {
	normalized := strings.ToLower(strings.TrimSpace(provider))
	if normalized == "" {
		normalized = "litellm"
	}
	return &LiteLLMExecutor{provider: normalized, cfg: cfg}
}

// Identifier returns the bound LiteLLM provider key.
func (e *LiteLLMExecutor) Identifier() string {
	if e == nil || e.provider == "" {
		return "litellm"
	}
	return e.provider
}

// RequestToFormat preserves native OpenAI, OpenAI Responses, and Claude formats without translation.
func (e *LiteLLMExecutor) RequestToFormat(_ cliproxyexecutor.Request, opts cliproxyexecutor.Options) sdktranslator.Format {
	switch opts.SourceFormat {
	case sdktranslator.FormatOpenAI, sdktranslator.FormatOpenAIResponse, sdktranslator.FormatClaude:
		return opts.SourceFormat
	default:
		return ""
	}
}

// PrepareRequest injects Bearer authorization (when keyed) and custom provider headers.
func (e *LiteLLMExecutor) PrepareRequest(req *http.Request, auth *cliproxyauth.Auth) error {
	if req == nil {
		return nil
	}
	if key := liteLLMAPIKey(auth); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	var attrs map[string]string
	if auth != nil {
		attrs = auth.Attributes
	}
	util.ApplyCustomHeadersFromAttrs(req, attrs)
	return nil
}

// HttpRequest executes a prebuilt HTTP request with LiteLLM auth headers and proxy transport.
func (e *LiteLLMExecutor) HttpRequest(ctx context.Context, auth *cliproxyauth.Auth, req *http.Request) (*http.Response, error) {
	if req == nil {
		return nil, fmt.Errorf("litellm executor: request is nil")
	}
	if ctx == nil {
		ctx = req.Context()
	}
	httpReq := req.WithContext(ctx)
	if errPrepare := e.PrepareRequest(httpReq, auth); errPrepare != nil {
		return nil, errPrepare
	}
	return helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0).Do(httpReq)
}

// Refresh returns the auth unchanged because LiteLLM uses static/keyless credentials.
func (e *LiteLLMExecutor) Refresh(_ context.Context, auth *cliproxyauth.Auth) (*cliproxyauth.Auth, error) {
	return auth, nil
}

func (e *LiteLLMExecutor) doUpstream(ctx context.Context, auth *cliproxyauth.Auth, path string, body []byte, clientHeaders http.Header, reporter *helps.UsageReporter) (*http.Response, error) {
	baseURL := liteLLMBaseURL(auth)
	if baseURL == "" {
		return nil, statusErr{code: http.StatusUnauthorized, msg: "missing litellm base_url"}
	}
	targetURL := baseURL + path
	req, errRequest := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if errRequest != nil {
		return nil, errRequest
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "cli-proxy-litellm")
	if key := liteLLMAPIKey(auth); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	var attrs map[string]string
	if auth != nil {
		attrs = auth.Attributes
	}
	util.ApplyCustomHeadersFromAttrs(req, attrs, clientHeaders)
	helps.RecordAPIRequest(ctx, e.cfg, helps.UpstreamRequestLog{
		URL:      targetURL,
		Method:   http.MethodPost,
		Headers:  req.Header.Clone(),
		Body:     body,
		Provider: e.Identifier(),
	})
	client := helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)
	if reporter != nil {
		client = reporter.TrackHTTPClient(client)
	}
	resp, errDo := client.Do(req)
	if errDo != nil {
		helps.RecordAPIResponseError(ctx, e.cfg, errDo)
		return nil, errDo
	}
	helps.RecordAPIResponseMetadata(ctx, e.cfg, resp.StatusCode, resp.Header.Clone())
	return resp, nil
}

func liteLLMAPIKey(auth *cliproxyauth.Auth) string {
	if auth == nil || auth.Attributes == nil {
		return ""
	}
	return strings.TrimSpace(auth.Attributes["api_key"])
}

func liteLLMBaseURL(auth *cliproxyauth.Auth) string {
	if auth == nil || auth.Attributes == nil {
		return ""
	}
	return helps.NormalizeLiteLLMBaseURL(auth.Attributes["base_url"])
}
