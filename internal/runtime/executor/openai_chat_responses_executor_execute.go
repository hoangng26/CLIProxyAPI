package executor

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/thinking"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
	log "github.com/sirupsen/logrus"
	"github.com/tiktoken-go/tokenizer"
)

// Execute performs a non-streaming OpenAI Chat-to-Responses request.
func (e *OpenAIChatResponsesExecutor) Execute(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (resp cliproxyexecutor.Response, err error) {
	if opts.SourceFormat == sdktranslator.FormatOpenAIDecisions {
		return resp, statusErr{code: http.StatusNotFound, msg: "openai-chat-responses provider does not support Decisions"}
	}
	ctx = helps.EnsureSessionContext(ctx, opts, req.Payload)

	baseModel := thinking.ParseSuffix(req.Model).ModelName
	reporter := helps.NewExecutorUsageReporter(ctx, e, baseModel, auth)
	defer reporter.TrackFailure(ctx, &err)

	baseURL, apiKey := e.resolveCredentials(auth)
	endpointURL := helps.ResolveOpenAIChatResponsesEndpointURL(baseURL)
	if endpointURL == "" {
		return resp, statusErr{code: http.StatusUnauthorized, msg: "missing provider baseURL"}
	}

	prepared, err := e.prepareRequestDoc(ctx, auth, req, opts, false)
	if err != nil {
		return resp, err
	}
	reporter.SetTranslatedReasoningEffort(prepared.body, prepared.to.String())

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(prepared.body))
	if err != nil {
		return resp, err
	}
	e.applyHTTPHeaders(httpReq, auth, apiKey, false, opts.Headers)
	e.recordUpstreamRequest(ctx, auth, endpointURL, httpReq.Header.Clone(), prepared.body)

	httpClient := helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)
	httpClient = reporter.TrackHTTPClient(httpClient)
	httpResp, err := httpClient.Do(httpReq)
	if err != nil {
		helps.RecordAPIResponseError(ctx, e.cfg, err)
		return resp, err
	}
	defer func() {
		if errClose := httpResp.Body.Close(); errClose != nil {
			log.Errorf("openai chat responses executor: close response body error: %v", errClose)
		}
	}()
	helps.RecordAPIResponseMetadata(ctx, e.cfg, httpResp.StatusCode, httpResp.Header.Clone())

	body, errRead := io.ReadAll(httpResp.Body)
	helps.AppendAPIResponseChunk(ctx, e.cfg, body)
	if errRead != nil {
		helps.RecordAPIResponseError(ctx, e.cfg, errRead)
		return resp, errRead
	}
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		helps.LogWithRequestID(ctx).Debugf("request error, error status: %d, error message: %s", httpResp.StatusCode, helps.SummarizeErrorBody(httpResp.Header.Get("Content-Type"), body))
		return resp, newOpenAICompatStatusError(httpResp.StatusCode, httpResp.Header, body)
	}

	contentType := strings.ToLower(strings.TrimSpace(httpResp.Header.Get("Content-Type")))
	trimmed := bytes.TrimSpace(body)
	if !strings.Contains(contentType, "text/event-stream") && len(trimmed) > 0 && trimmed[0] == '{' {
		return e.translateNonStreamJSONResponse(ctx, req, prepared, trimmed, httpResp.Header, reporter)
	}
	return e.translateNonStreamSSEResponse(ctx, req, prepared, body, httpResp.Header, reporter)
}

func (e *OpenAIChatResponsesExecutor) translateNonStreamJSONResponse(
	ctx context.Context,
	req cliproxyexecutor.Request,
	prepared *preparedOpenAIChatResponsesRequest,
	trimmed []byte,
	headers http.Header,
	reporter *helps.UsageReporter,
) (cliproxyexecutor.Response, error) {
	terminalEvent, okWrap := helps.WrapOpenAIResponsesObjectAsTerminalEvent(trimmed)
	if !okWrap {
		if errData, isErr := openAICompatStreamDataError(trimmed, ""); isErr {
			reporter.PublishFailure(ctx, errData)
			return cliproxyexecutor.Response{}, errData
		}
		errInvalid := statusErr{code: http.StatusBadGateway, msg: string(trimmed)}
		reporter.PublishFailure(ctx, errInvalid)
		return cliproxyexecutor.Response{}, errInvalid
	}

	if prepared.applyPatch != nil && prepared.applyPatch.Bridge != nil {
		var errBridge error
		terminalEvent, errBridge = prepared.applyPatch.Bridge.TransformNonStream(terminalEvent)
		if errBridge != nil {
			errTranslated := statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
			reporter.PublishFailure(ctx, errTranslated)
			return cliproxyexecutor.Response{}, errTranslated
		}
	}

	reporter.ObserveResponseModel(terminalEvent)
	var param any
	out := sdktranslator.TranslateNonStream(ctx, prepared.to, prepared.responseFormat, req.Model, prepared.originalPayload, prepared.body, terminalEvent, &param)
	if helps.ApplyPatchTranslationError(param) != nil || len(out) == 0 {
		errTranslation := statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
		reporter.PublishFailure(ctx, errTranslation)
		return cliproxyexecutor.Response{}, errTranslation
	}
	if detail, okUsage := helps.ParseCodexUsage(terminalEvent); okUsage {
		reporter.Publish(ctx, detail)
	} else {
		reporter.EnsurePublished(ctx)
	}
	if prepared.responseFormat == sdktranslator.FormatOpenAIResponse {
		out = helps.EnsureResponsesUsageDetails(out)
	}
	eventType := ojson.GetBytesNoCopy(terminalEvent, "type").String()
	return cliproxyexecutor.Response{
		Payload:    out,
		Incomplete: eventType == "response.incomplete",
		Headers:    headers.Clone(),
	}, nil
}

func (e *OpenAIChatResponsesExecutor) translateNonStreamSSEResponse(
	ctx context.Context,
	req cliproxyexecutor.Request,
	prepared *preparedOpenAIChatResponsesRequest,
	body []byte,
	headers http.Header,
	reporter *helps.UsageReporter,
) (cliproxyexecutor.Response, error) {
	outputItemsByIndex := make(map[int64][]byte)
	var outputItemsFallback [][]byte
	var upstreamUsage helps.StreamUsageBuffer
	scanner := helps.NewCodexSSEScanner(ctx, bytes.NewReader(body), len(body)+1)
	var pendingEventName string

	for scanner.Scan() {
		line := bytes.TrimRight(scanner.Bytes(), "\r")
		if len(bytes.TrimSpace(line)) == 0 {
			pendingEventName = ""
			continue
		}
		if bytes.HasPrefix(line, []byte("event:")) {
			pendingEventName = strings.TrimSpace(string(line[len("event:"):]))
			continue
		}
		if !bytes.HasPrefix(line, dataTag) {
			continue
		}
		eventData := bytes.TrimSpace(line[len(dataTag):])
		if len(eventData) == 0 || bytes.Equal(eventData, []byte("[DONE]")) {
			continue
		}
		if errData, isErr := openAICompatStreamDataError(eventData, pendingEventName); isErr {
			upstreamUsage.PublishFailure(ctx, reporter, errData)
			return cliproxyexecutor.Response{}, errData
		}
		upstreamUsage.ObserveResponsesStream(eventData)
		reporter.ObserveResponseModel(eventData)

		events := [][]byte{eventData}
		if prepared.applyPatch != nil {
			prepared.applyPatch.RememberDispatcherEvent(eventData)
			var errBridge error
			events, errBridge = prepared.applyPatch.Transform(eventData)
			if errBridge != nil {
				errTranslated := statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
				upstreamUsage.PublishFailure(ctx, reporter, errTranslated)
				return cliproxyexecutor.Response{}, errTranslated
			}
		}

		for _, ev := range events {
			reporter.ObserveResponseModel(ev)
			eventType := ojson.GetBytesNoCopy(ev, "type").String()
			switch eventType {
			case "response.output_item.done":
				xaiCollectOutputItemDone(ev, outputItemsByIndex, &outputItemsFallback)
			case "response.completed", "response.incomplete", "response.done":
				completedData := patchCodexCompletedOutput(ev, outputItemsByIndex, outputItemsFallback)
				eventType, completedData = normalizeMetaTerminalEventForTranslation(completedData, eventType)
				upstreamUsage.ObserveResponsesStream(completedData)
				var param any
				out := sdktranslator.TranslateNonStream(ctx, prepared.to, prepared.responseFormat, req.Model, prepared.originalPayload, prepared.body, completedData, &param)
				if helps.ApplyPatchTranslationError(param) != nil || len(out) == 0 {
					errTranslation := statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
					upstreamUsage.PublishFailure(ctx, reporter, errTranslation)
					return cliproxyexecutor.Response{}, errTranslation
				}
				if !upstreamUsage.Publish(ctx, reporter) {
					if detail, okUsage := helps.ParseCodexUsageWithOutputItems(completedData, outputItemsByIndex, outputItemsFallback); okUsage {
						reporter.Publish(ctx, detail)
					} else {
						reporter.EnsurePublished(ctx)
					}
				}
				if prepared.responseFormat == sdktranslator.FormatOpenAIResponse {
					out = helps.EnsureResponsesUsageDetails(out)
				}
				return cliproxyexecutor.Response{
					Payload:    out,
					Incomplete: eventType == "response.incomplete",
					Headers:    headers.Clone(),
				}, nil
			}
		}
	}

	if prepared.applyPatch != nil && prepared.applyPatch.HasPatchActivity() {
		if errFinish := prepared.applyPatch.Finish(); errFinish != nil {
			errTranslated := statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
			upstreamUsage.PublishFailure(ctx, reporter, errTranslated)
			return cliproxyexecutor.Response{}, errTranslated
		}
	}

	errIncomplete := statusErr{code: http.StatusBadGateway, msg: "upstream stream closed before terminal event", streamTruncated: true}
	upstreamUsage.PublishFailure(ctx, reporter, errIncomplete)
	return cliproxyexecutor.Response{}, errIncomplete
}

// CountTokens estimates input token counts for all supported client protocols.
func (e *OpenAIChatResponsesExecutor) CountTokens(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	if opts.SourceFormat == sdktranslator.FormatOpenAIDecisions {
		return cliproxyexecutor.Response{}, statusErr{code: http.StatusBadRequest, msg: "Decisions does not support token counting"}
	}
	prepared, err := e.prepareRequestDoc(ctx, auth, req, opts, false)
	if err != nil {
		return cliproxyexecutor.Response{}, err
	}
	enc, err := tokenizer.Get(tokenizer.O200kBase)
	if err != nil {
		return cliproxyexecutor.Response{}, fmt.Errorf("openai chat responses executor: tokenizer init failed: %w", err)
	}
	count, err := countCodexInputTokens(enc, prepared.body)
	if err != nil {
		return cliproxyexecutor.Response{}, fmt.Errorf("openai chat responses executor: token counting failed: %w", err)
	}
	usageJSON := fmt.Sprintf(`{"response":{"usage":{"input_tokens":%d,"output_tokens":0,"total_tokens":%d}}}`, count, count)
	translated := sdktranslator.TranslateTokenCount(ctx, prepared.to, prepared.responseFormat, count, []byte(usageJSON))
	return cliproxyexecutor.Response{Payload: translated}, nil
}
