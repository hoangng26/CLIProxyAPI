package executor

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/thinking"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/util"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
	log "github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"
)

const openAIChatResponsesPath = "/v1/responses"

// OpenAIChatResponsesExecutor sends every supported client protocol to an
// OpenAI Responses-compatible upstream endpoint.
type OpenAIChatResponsesExecutor struct {
	provider string
	cfg      *config.Config
}

// NewOpenAIChatResponsesExecutor creates an executor bound to a named provider key.
func NewOpenAIChatResponsesExecutor(provider string, cfg *config.Config) *OpenAIChatResponsesExecutor {
	return &OpenAIChatResponsesExecutor{provider: strings.ToLower(strings.TrimSpace(provider)), cfg: cfg}
}

// Identifier returns the provider key handled by this executor.
func (e *OpenAIChatResponsesExecutor) Identifier() string {
	if e == nil || e.provider == "" {
		return "openai-chat-responses"
	}
	return e.provider
}

// RequestToFormat reports the fixed upstream Responses request format.
func (e *OpenAIChatResponsesExecutor) RequestToFormat(_ cliproxyexecutor.Request, opts cliproxyexecutor.Options) sdktranslator.Format {
	switch opts.SourceFormat {
	case sdktranslator.FormatOpenAI, sdktranslator.FormatOpenAIResponse, sdktranslator.FormatClaude:
		return sdktranslator.FormatOpenAIResponse
	default:
		return sdktranslator.Format("")
	}
}

// PrepareRequest injects the configured bearer credential and custom headers.
func (e *OpenAIChatResponsesExecutor) PrepareRequest(req *http.Request, auth *cliproxyauth.Auth) error {
	if req == nil {
		return nil
	}
	if auth != nil && auth.Attributes != nil {
		if key := strings.TrimSpace(auth.Attributes["api_key"]); key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}
	var attrs map[string]string
	if auth != nil {
		attrs = auth.Attributes
	}
	util.ApplyCustomHeadersFromAttrs(req, attrs)
	return nil
}

// HttpRequest injects provider credentials and executes the supplied request.
func (e *OpenAIChatResponsesExecutor) HttpRequest(ctx context.Context, auth *cliproxyauth.Auth, req *http.Request) (*http.Response, error) {
	if req == nil {
		return nil, fmt.Errorf("openai chat responses executor: request is nil")
	}
	if ctx == nil {
		ctx = req.Context()
	}
	request := req.WithContext(ctx)
	if err := e.PrepareRequest(request, auth); err != nil {
		return nil, err
	}
	return helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0).Do(request)
}

// Execute sends a non-streaming request to the upstream Responses endpoint.
func (e *OpenAIChatResponsesExecutor) Execute(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (resp cliproxyexecutor.Response, err error) {
	from := e.RequestToFormat(req, opts)
	if from == "" {
		return resp, fmt.Errorf("openai chat responses executor: unsupported source format %q", opts.SourceFormat)
	}
	baseModel := thinking.ParseSuffix(req.Model).ModelName
	reporter := helps.NewExecutorUsageReporter(ctx, e, baseModel, auth)
	defer reporter.TrackFailure(ctx, &err)

	baseURL, apiKey := openAIChatResponsesCredentials(auth)
	if baseURL == "" || apiKey == "" {
		return resp, statusErr{code: http.StatusUnauthorized, msg: "missing OpenAI Chat Responses credentials"}
	}

	to := sdktranslator.FormatOpenAIResponse
	originalPayload := req.Payload
	if len(opts.OriginalRequest) > 0 {
		originalPayload = opts.OriginalRequest
	}
	isCompat := helps.APIKeyModelIsCompat(req)
	originalTranslated := helps.TranslateRequestWithAPIKeyModelCompatibility(ctx, opts.Headers, e.cfg, opts.SourceFormat, to, baseModel, originalPayload, false, isCompat)
	translated := helps.TranslateRequestWithAPIKeyModelCompatibility(ctx, opts.Headers, e.cfg, opts.SourceFormat, to, baseModel, req.Payload, false, isCompat)
	translated, err = helps.ApplyRequestThinking(translated, req, opts, opts.SourceFormat.String(), to.String(), e.Identifier())
	if err != nil {
		return resp, err
	}
	translated = helps.ApplyPayloadConfigWithRequest(e.cfg, baseModel, to.String(), opts.SourceFormat.String(), "", translated, originalTranslated, helps.PayloadRequestedModel(opts, req.Model), helps.PayloadRequestPath(opts), opts.Headers)
	reporter.SetTranslatedReasoningEffort(translated, to.String())

	url := strings.TrimRight(baseURL, "/") + openAIChatResponsesPath
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(translated))
	if err != nil {
		return resp, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", "cli-proxy-openai-chat-responses")
	if err = e.PrepareRequest(httpReq, auth); err != nil {
		return resp, err
	}
	recordOpenAIChatResponsesRequest(ctx, e.cfg, e, auth, url, httpReq.Header, translated)

	httpClient := reporter.TrackHTTPClient(helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0))
	httpResp, err := httpClient.Do(httpReq)
	if err != nil {
		helpersRecordResponseError(ctx, e.cfg, err)
		return resp, err
	}
	defer func() {
		if closeErr := httpResp.Body.Close(); closeErr != nil {
			log.WithError(closeErr).Debug("openai chat responses executor: close response body")
		}
	}()
	helpersRecordResponseMetadata(ctx, e.cfg, httpResp.StatusCode, httpResp.Header.Clone())
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		body, _ := io.ReadAll(httpResp.Body)
		helpersAppendResponseChunk(ctx, e.cfg, body)
		return resp, statusErr{code: httpResp.StatusCode, msg: string(body)}
	}
	body, err := io.ReadAll(httpResp.Body)
	if err != nil {
		helpersRecordResponseError(ctx, e.cfg, err)
		return resp, err
	}
	helpersAppendResponseChunk(ctx, e.cfg, body)
	reporter.Publish(ctx, helps.ParseOpenAIUsage(body))
	reporter.EnsurePublished(ctx)
	var param any
	out := sdktranslator.TranslateNonStream(ctx, to, cliproxyexecutor.ResponseFormatOrSource(opts), req.Model, opts.OriginalRequest, translated, body, &param)
	if cliproxyexecutor.ResponseFormatOrSource(opts) == sdktranslator.FormatOpenAIResponse {
		out = helps.EnsureResponsesUsageDetails(out)
	}
	return cliproxyexecutor.Response{Payload: out, Headers: httpResp.Header.Clone()}, nil
}

// ExecuteStream sends a streaming request to the upstream Responses endpoint.
func (e *OpenAIChatResponsesExecutor) ExecuteStream(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (_ *cliproxyexecutor.StreamResult, err error) {
	from := e.RequestToFormat(req, opts)
	if from == "" {
		return nil, fmt.Errorf("openai chat responses executor: unsupported source format %q", opts.SourceFormat)
	}
	baseModel := thinking.ParseSuffix(req.Model).ModelName
	reporter := helps.NewExecutorUsageReporter(ctx, e, baseModel, auth)
	defer reporter.TrackFailure(ctx, &err)

	baseURL, apiKey := openAIChatResponsesCredentials(auth)
	if baseURL == "" || apiKey == "" {
		return nil, statusErr{code: http.StatusUnauthorized, msg: "missing OpenAI Chat Responses credentials"}
	}
	to := sdktranslator.FormatOpenAIResponse
	originalPayload := req.Payload
	if len(opts.OriginalRequest) > 0 {
		originalPayload = opts.OriginalRequest
	}
	isCompat := helps.APIKeyModelIsCompat(req)
	originalTranslated := helps.TranslateRequestWithAPIKeyModelCompatibility(ctx, opts.Headers, e.cfg, opts.SourceFormat, to, baseModel, originalPayload, true, isCompat)
	translated := helps.TranslateRequestWithAPIKeyModelCompatibility(ctx, opts.Headers, e.cfg, opts.SourceFormat, to, baseModel, req.Payload, true, isCompat)
	translated, err = helps.ApplyRequestThinking(translated, req, opts, opts.SourceFormat.String(), to.String(), e.Identifier())
	if err != nil {
		return nil, err
	}
	translated = helps.ApplyPayloadConfigWithRequest(e.cfg, baseModel, to.String(), opts.SourceFormat.String(), "", translated, originalTranslated, helps.PayloadRequestedModel(opts, req.Model), helps.PayloadRequestPath(opts), opts.Headers)
	reporter.SetTranslatedReasoningEffort(translated, to.String())

	url := strings.TrimRight(baseURL, "/") + openAIChatResponsesPath
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(translated))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("Cache-Control", "no-cache")
	httpReq.Header.Set("User-Agent", "cli-proxy-openai-chat-responses")
	if err = e.PrepareRequest(httpReq, auth); err != nil {
		return nil, err
	}
	recordOpenAIChatResponsesRequest(ctx, e.cfg, e, auth, url, httpReq.Header, translated)

	httpClient := reporter.TrackHTTPClient(helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0))
	httpResp, err := httpClient.Do(httpReq)
	if err != nil {
		helpersRecordResponseError(ctx, e.cfg, err)
		return nil, err
	}
	helpersRecordResponseMetadata(ctx, e.cfg, httpResp.StatusCode, httpResp.Header.Clone())
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		body, _ := io.ReadAll(httpResp.Body)
		_ = httpResp.Body.Close()
		helpersAppendResponseChunk(ctx, e.cfg, body)
		return nil, statusErr{code: httpResp.StatusCode, msg: string(body)}
	}

	out := make(chan cliproxyexecutor.StreamChunk)
	responseFormat := cliproxyexecutor.ResponseFormatOrSource(opts)
	go func() {
		defer close(out)
		defer func() {
			if closeErr := httpResp.Body.Close(); closeErr != nil {
				log.WithError(closeErr).Debug("openai chat responses executor: close stream body")
			}
		}()
		scanner := bufio.NewScanner(httpResp.Body)
		scanner.Buffer(nil, 52_428_800)
		claudeInputTokens := helps.NewClaudeInputTokenState(opts.SourceFormat, to, responseFormat, originalPayload)
		var param any
		var streamUsage helps.StreamUsageBuffer
		defer streamUsage.Publish(ctx, reporter)
		var eventName string
		var dataLines [][]byte

		emit := func() bool {
			if len(dataLines) == 0 {
				eventName = ""
				return false
			}
			dataPayload := bytes.TrimSpace(bytes.Join(dataLines, []byte("\n")))
			dataLines = nil
			currentEvent := eventName
			eventName = ""
			if !bytes.Equal(dataPayload, []byte("[DONE]")) && !gjson.ValidBytes(dataPayload) {
				helpersPublishStreamError(ctx, out, statusErr{code: http.StatusBadGateway, msg: "upstream stream ended with incomplete SSE data frame"})
				return true
			}
			streamUsage.ObserveOpenAIStream(dataPayload)
			var chunks [][]byte
			if responseFormat == sdktranslator.FormatOpenAIResponse {
				var frame bytes.Buffer
				if currentEvent != "" {
					frame.WriteString("event: ")
					frame.WriteString(currentEvent)
					frame.WriteString("\n")
				}
				frame.WriteString("data: ")
				frame.Write(dataPayload)
				frame.WriteString("\n\n")
				chunks = [][]byte{frame.Bytes()}
			} else {
				streamLine := append([]byte("data: "), dataPayload...)
				chunks = helps.TranslateStreamWithClaudeInputTokens(ctx, to, responseFormat, req.Model, opts.OriginalRequest, translated, streamLine, &param, claudeInputTokens)
			}
			for _, chunk := range chunks {
				select {
				case out <- cliproxyexecutor.StreamChunk{Payload: chunk}:
				case <-ctx.Done():
					return true
				}
			}
			responseType := gjson.GetBytes(dataPayload, "type").String()
			return responseType == "response.completed" || responseType == "response.incomplete" || bytes.Equal(dataPayload, []byte("[DONE]"))
		}

		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				if emit() {
					break
				}
				continue
			}
			helpersAppendResponseChunk(ctx, e.cfg, line)
			switch {
			case bytes.HasPrefix(line, []byte("event:")):
				eventName = strings.TrimSpace(string(bytes.TrimSpace(line[len("event:"):])))
			case bytes.HasPrefix(line, []byte("data:")):
				dataLines = append(dataLines, bytes.Clone(bytes.TrimSpace(line[len("data:"):])))
			case bytes.HasPrefix(line, []byte(":")), bytes.HasPrefix(line, []byte("id:")), bytes.HasPrefix(line, []byte("retry:")):
			default:
				helpersPublishStreamError(ctx, out, statusErr{code: http.StatusBadGateway, msg: "upstream stream returned an unknown SSE line"})
				return
			}
		}
		if errScan := scanner.Err(); errScan != nil {
			helpersRecordResponseError(ctx, e.cfg, errScan)
			select {
			case out <- cliproxyexecutor.StreamChunk{Err: errScan}:
			case <-ctx.Done():
			}
		}
	}()
	return &cliproxyexecutor.StreamResult{Headers: httpResp.Header.Clone(), Chunks: out}, nil
}

// CountTokens estimates token usage using the existing OpenAI-style tokenizer.
func (e *OpenAIChatResponsesExecutor) CountTokens(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	from := e.RequestToFormat(req, opts)
	if from == "" {
		return cliproxyexecutor.Response{}, fmt.Errorf("openai chat responses executor: unsupported source format %q", opts.SourceFormat)
	}
	model := thinking.ParseSuffix(req.Model).ModelName
	translated := helps.TranslateRequestWithAPIKeyModelCompatibility(ctx, opts.Headers, e.cfg, opts.SourceFormat, sdktranslator.FormatOpenAIResponse, model, req.Payload, false, helps.APIKeyModelIsCompat(req))
	enc, err := helps.TokenizerForModel(model)
	if err != nil {
		return cliproxyexecutor.Response{}, err
	}
	count, err := helps.CountOpenAIChatTokens(enc, translated)
	if err != nil {
		return cliproxyexecutor.Response{}, err
	}
	return cliproxyexecutor.Response{Payload: helps.BuildOpenAIUsageJSON(count)}, nil
}

// Refresh delegates credential refresh to the existing Home-backed refresh helper.
func (e *OpenAIChatResponsesExecutor) Refresh(ctx context.Context, auth *cliproxyauth.Auth) (*cliproxyauth.Auth, error) {
	if refreshed, handled, err := helps.RefreshAuthViaHome(ctx, e.cfg, auth); handled {
		return refreshed, err
	}
	return auth, nil
}

func openAIChatResponsesCredentials(auth *cliproxyauth.Auth) (string, string) {
	if auth == nil || auth.Attributes == nil {
		return "", ""
	}
	return strings.TrimSpace(auth.Attributes["base_url"]), strings.TrimSpace(auth.Attributes["api_key"])
}

func recordOpenAIChatResponsesRequest(ctx context.Context, cfg *config.Config, exec *OpenAIChatResponsesExecutor, auth *cliproxyauth.Auth, url string, headers http.Header, body []byte) {
	var authID, authLabel, authType, authValue string
	if auth != nil {
		authID = auth.ID
		authLabel = auth.Label
		authType, authValue = auth.AccountInfo()
	}
	helps.RecordAPIRequest(ctx, cfg, helps.UpstreamRequestLog{URL: url, Method: http.MethodPost, Headers: headers.Clone(), Body: body, Provider: exec.Identifier(), AuthID: authID, AuthLabel: authLabel, AuthType: authType, AuthValue: authValue})
}

func helpersRecordResponseError(ctx context.Context, cfg *config.Config, err error) {
	helps.RecordAPIResponseError(ctx, cfg, err)
}

func helpersRecordResponseMetadata(ctx context.Context, cfg *config.Config, status int, headers http.Header) {
	helps.RecordAPIResponseMetadata(ctx, cfg, status, headers)
}

func helpersAppendResponseChunk(ctx context.Context, cfg *config.Config, body []byte) {
	helps.AppendAPIResponseChunk(ctx, cfg, body)
}

func helpersPublishStreamError(ctx context.Context, out chan<- cliproxyexecutor.StreamChunk, err error) {
	select {
	case out <- cliproxyexecutor.StreamChunk{Err: err}:
	case <-ctx.Done():
	}
}
