package executor

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	log "github.com/sirupsen/logrus"
)

const (
	commandCodeDefaultBaseURL = "https://api.commandcode.ai"
	commandCodeGeneratePath   = "/alpha/generate"
)

// CommandCodeExecutor POSTs to CommandCode /alpha/generate and translates NDJSON streams.
type CommandCodeExecutor struct {
	cfg *config.Config
}

// NewCommandCodeExecutor creates a CommandCode executor bound to cfg.
func NewCommandCodeExecutor(cfg *config.Config) *CommandCodeExecutor {
	return &CommandCodeExecutor{cfg: cfg}
}

// Identifier returns the executor identifier.
func (e *CommandCodeExecutor) Identifier() string { return "commandcode" }

// PrepareRequest injects CommandCode credentials and fixed headers.
func (e *CommandCodeExecutor) PrepareRequest(req *http.Request, auth *cliproxyauth.Auth) error {
	if req == nil {
		return nil
	}
	if key := commandCodeAPIKey(auth); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	applyCommandCodeFixedHeaders(req, auth, nil)
	var attrs map[string]string
	if auth != nil {
		attrs = auth.Attributes
	}
	util.ApplyCustomHeadersFromAttrs(req, attrs)
	return nil
}

// HttpRequest injects credentials and executes the HTTP request.
func (e *CommandCodeExecutor) HttpRequest(ctx context.Context, auth *cliproxyauth.Auth, req *http.Request) (*http.Response, error) {
	if req == nil {
		return nil, fmt.Errorf("commandcode executor: request is nil")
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

// CountTokens is not implemented for CommandCode.
func (e *CommandCodeExecutor) CountTokens(context.Context, *cliproxyauth.Auth, cliproxyexecutor.Request, cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	return cliproxyexecutor.Response{}, statusErr{code: http.StatusNotImplemented, msg: "commandcode executor: CountTokens not implemented"}
}

// Refresh is a no-op passthrough for API-key auth unless Home refresh handles it.
func (e *CommandCodeExecutor) Refresh(ctx context.Context, auth *cliproxyauth.Auth) (*cliproxyauth.Auth, error) {
	log.Debugf("commandcode executor: refresh called")
	if refreshed, handled, err := helps.RefreshAuthViaHome(ctx, e.cfg, auth); handled {
		return refreshed, err
	}
	return auth, nil
}

func applyCommandCodeFixedHeaders(r *http.Request, auth *cliproxyauth.Auth, body []byte) {
	if r == nil {
		return
	}
	sessionID := ""
	if len(body) > 0 {
		if tid := strings.TrimSpace(util.ParseGJSONBytesNoCopy(body).Get("threadId").String()); tid != "" {
			sessionID = tid
		}
	}
	if sessionID == "" {
		sessionID = uuid.NewString()
	}
	for k, v := range registry.CommandCodeCLIHeaders() {
		r.Header.Set(k, v)
	}
	r.Header.Set("x-session-id", sessionID)
	if slug := commandCodeProjectSlug(auth, body); slug != "" {
		r.Header.Set("x-project-slug", slug)
	}
}

// ApplyCommandCodeDefaultHeaders fills missing CommandCode CLI identity headers on r
// without overwriting headers explicitly supplied by the caller.
func ApplyCommandCodeDefaultHeaders(r *http.Request, auth *cliproxyauth.Auth, body []byte) {
	if r == nil {
		return
	}
	setIfEmpty := func(name, value string) {
		if value != "" && strings.TrimSpace(r.Header.Get(name)) == "" {
			r.Header.Set(name, value)
		}
	}
	sessionID := ""
	if len(body) > 0 {
		if tid := strings.TrimSpace(util.ParseGJSONBytesNoCopy(body).Get("threadId").String()); tid != "" {
			sessionID = tid
		}
	}
	if sessionID == "" {
		sessionID = uuid.NewString()
	}
	for k, v := range registry.CommandCodeCLIHeaders() {
		setIfEmpty(k, v)
	}
	setIfEmpty("x-session-id", sessionID)
	setIfEmpty("x-project-slug", commandCodeProjectSlug(auth, body))
	if r.URL != nil && strings.HasSuffix(strings.TrimRight(r.URL.Path, "/"), commandCodeGeneratePath) {
		setIfEmpty("Accept", "text/event-stream")
	}
}

func commandCodeProjectSlug(auth *cliproxyauth.Auth, body []byte) string {
	if auth != nil && auth.Attributes != nil {
		if v := strings.TrimSpace(auth.Attributes["project_slug"]); v != "" {
			return v
		}
		if v := strings.TrimSpace(auth.Attributes["working_dir"]); v != "" {
			return helps.SlugifyCommandCodePath(v)
		}
	}
	if len(body) > 0 {
		if wd := strings.TrimSpace(util.ParseGJSONBytesNoCopy(body).Get("config.workingDir").String()); wd != "" {
			return helps.SlugifyCommandCodePath(wd)
		}
	}
	return helps.DefaultCommandCodeProjectSlug()
}

func commandCodeAPIKey(auth *cliproxyauth.Auth) string {
	if auth == nil || auth.Attributes == nil {
		return ""
	}
	if v := strings.TrimSpace(auth.Attributes["api_key"]); v != "" {
		return v
	}
	return strings.TrimSpace(auth.Attributes["access_token"])
}

func commandCodeCreds(auth *cliproxyauth.Auth) (baseURL, apiKey string) {
	apiKey = commandCodeAPIKey(auth)
	baseURL = commandCodeDefaultBaseURL
	if auth != nil && auth.Attributes != nil {
		if v := strings.TrimSpace(auth.Attributes["base_url"]); v != "" {
			baseURL = v
		}
	}
	return baseURL, apiKey
}
