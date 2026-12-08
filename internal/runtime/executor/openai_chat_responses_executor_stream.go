package executor

import (
	"bytes"
	"context"
	"errors"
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
)

// ExecuteStream performs a streaming OpenAI Chat-to-Responses request.
func (e *OpenAIChatResponsesExecutor) ExecuteStream(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (_ *cliproxyexecutor.StreamResult, err error) {
	if opts.SourceFormat == sdktranslator.FormatOpenAIDecisions {
		return nil, statusErr{code: http.StatusBadRequest, msg: "Decisions does not support streaming"}
	}
	ctx = helps.EnsureSessionContext(ctx, opts, req.Payload)

	baseModel := thinking.ParseSuffix(req.Model).ModelName
	reporter := helps.NewExecutorUsageReporter(ctx, e, baseModel, auth)
	defer reporter.TrackFailure(ctx, &err)

	baseURL, apiKey := e.resolveCredentials(auth)
	endpointURL := helps.ResolveOpenAIChatResponsesEndpointURL(baseURL)
	if endpointURL == "" {
		return nil, statusErr{code: http.StatusUnauthorized, msg: "missing provider baseURL"}
	}

	prepared, err := e.prepareRequestDoc(ctx, auth, req, opts, true)
	if err != nil {
		return nil, err
	}
	reporter.SetTranslatedReasoningEffort(prepared.body, prepared.to.String())

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(prepared.body))
	if err != nil {
		return nil, err
	}
	e.applyHTTPHeaders(httpReq, auth, apiKey, true, opts.Headers)
	e.recordUpstreamRequest(ctx, auth, endpointURL, httpReq.Header.Clone(), prepared.body)

	httpClient := helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)
	httpClient = reporter.TrackHTTPClientRoundTripOnly(httpClient)
	httpResp, err := httpClient.Do(httpReq)
	if err != nil {
		helps.RecordAPIResponseError(ctx, e.cfg, err)
		return nil, err
	}
	helps.RecordAPIResponseMetadata(ctx, e.cfg, httpResp.StatusCode, httpResp.Header.Clone())
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		data, errRead := io.ReadAll(httpResp.Body)
		if errClose := httpResp.Body.Close(); errClose != nil {
			log.Errorf("openai chat responses executor: close response body error: %v", errClose)
		}
		helps.AppendAPIResponseChunk(ctx, e.cfg, data)
		if errRead != nil {
			helps.RecordAPIResponseError(ctx, e.cfg, errRead)
			return nil, errRead
		}
		helps.LogWithRequestID(ctx).Debugf("request error, error status: %d, error message: %s", httpResp.StatusCode, helps.SummarizeErrorBody(httpResp.Header.Get("Content-Type"), data))
		return nil, newOpenAICompatStatusError(httpResp.StatusCode, httpResp.Header, data)
	}

	out := make(chan cliproxyexecutor.StreamChunk)
	go func() {
		defer close(out)
		defer func() {
			if errClose := httpResp.Body.Close(); errClose != nil {
				log.Errorf("openai chat responses executor: close response body error: %v", errClose)
			}
		}()

		scanner := helps.NewCodexSSEScanner(ctx, httpResp.Body, 52_428_800)
		scanner.SetOnLine(func(rawLine []byte) {
			helps.AppendAPIResponseChunk(ctx, e.cfg, rawLine)
		})

		claudeInputTokens := helps.NewClaudeInputTokenState(prepared.from, prepared.to, prepared.responseFormat, prepared.originalPayload)
		var streamUsage helps.StreamUsageBuffer
		var terminalDelivered bool
		defer func() {
			if errCtx := ctx.Err(); errCtx != nil && !terminalDelivered {
				if !streamUsage.PublishFailure(ctx, reporter, errCtx) {
					reporter.PublishFailure(ctx, errCtx)
				}
				return
			}
			if !streamUsage.Publish(ctx, reporter) && terminalDelivered {
				reporter.EnsurePublished(ctx)
			}
		}()

		var param any
		outputItemsByIndex := make(map[int64][]byte)
		var outputItemsFallback [][]byte
		var outputTracker helps.ResponsesStreamOutputTracker
		var sawEventHeader bool
		var pendingEventLine []byte

		emitTranslatedLine := func(translatedLine []byte, isIncompleteEvent bool) (int, bool) {
			lines := [][]byte{translatedLine}
			var errBridge error
			if prepared.applyPatch != nil {
				lines, errBridge = prepared.applyPatch.Stream(translatedLine)
				if errBridge != nil {
					streamUsage.PublishFailure(ctx, reporter, statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage})
				}
			}

			var chunks [][]byte
			for _, line := range lines {
				if bytes.HasPrefix(line, dataTag) {
					eventData := bytes.TrimSpace(line[len(dataTag):])
					eventType := ojson.GetBytesNoCopy(eventData, "type").String()
					if eventType == "response.completed" || eventType == "response.incomplete" || eventType == "response.done" {
						eventData = patchCodexCompletedOutput(eventData, outputItemsByIndex, outputItemsFallback)
						ending := line[len(bytes.TrimRight(line, "\r\n")):]
						line = append(append([]byte("data: "), eventData...), ending...)
					}
				}
				translatedChunks := helps.TranslateStreamWithClaudeInputTokens(ctx, prepared.to, prepared.responseFormat, req.Model, prepared.originalPayload, prepared.body, line, &param, claudeInputTokens)
				if prepared.responseFormat == sdktranslator.FormatOpenAIResponse {
					for i := range translatedChunks {
						translatedChunks[i] = helps.EnsureResponsesUsageDetails(translatedChunks[i])
					}
				}
				chunks = append(chunks, translatedChunks...)
			}

			helps.RecordApplyPatchStreamFailureWithUsage(ctx, param, reporter, &streamUsage, statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage})
			for i := range chunks {
				select {
				case out <- cliproxyexecutor.StreamChunk{Payload: chunks[i], Incomplete: isIncompleteEvent}:
				case <-ctx.Done():
					return 0, false
				}
			}
			if helps.StopApplyPatchStreamWithUsage(ctx, param, reporter, &streamUsage, out, statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}) {
				return 0, false
			}
			if errBridge != nil {
				errBridge = statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
				streamUsage.PublishFailure(ctx, reporter, errBridge)
				select {
				case out <- cliproxyexecutor.StreamChunk{Err: errBridge}:
				case <-ctx.Done():
				}
				return 0, false
			}
			return len(chunks), true
		}

		for scanner.Scan() {
			line := scanner.Bytes()
			trimmedLine := bytes.TrimSpace(line)

			if bytes.HasPrefix(trimmedLine, []byte("event:")) {
				sawEventHeader = true
				if pendingEventLine != nil {
					if _, okEmit := emitTranslatedLine(pendingEventLine, false); !okEmit {
						return
					}
				}
				pendingEventLine = bytes.Clone(line)
				continue
			}

			if !bytes.HasPrefix(trimmedLine, dataTag) {
				if pendingEventLine != nil {
					if _, okEmit := emitTranslatedLine(pendingEventLine, false); !okEmit {
						return
					}
					pendingEventLine = nil
				}
				if _, okEmit := emitTranslatedLine(bytes.Clone(line), false); !okEmit {
					return
				}
				continue
			}

			eventData := bytes.TrimSpace(trimmedLine[len(dataTag):])
			if len(eventData) == 0 || bytes.Equal(eventData, []byte("[DONE]")) {
				if pendingEventLine != nil {
					if _, okEmit := emitTranslatedLine(pendingEventLine, false); !okEmit {
						return
					}
					pendingEventLine = nil
				}
				if _, okEmit := emitTranslatedLine(bytes.Clone(line), false); !okEmit {
					return
				}
				continue
			}

			var pendingEventName string
			if pendingEventLine != nil {
				trimmedPending := bytes.TrimSpace(pendingEventLine)
				if bytes.HasPrefix(trimmedPending, []byte("event:")) {
					pendingEventName = strings.TrimSpace(string(trimmedPending[len("event:"):]))
				}
			}

			if errEvent, isErr := openAICompatStreamDataError(eventData, pendingEventName); isErr {
				helps.RecordAPIResponseError(ctx, e.cfg, errEvent)
				if !streamUsage.PublishFailure(ctx, reporter, errEvent) {
					reporter.PublishFailure(ctx, errEvent)
				}
				select {
				case out <- cliproxyexecutor.StreamChunk{Err: errEvent}:
				case <-ctx.Done():
				}
				return
			}

			helps.ObserveResponsesTokenEvent(reporter, eventData)
			streamUsage.ObserveResponsesStream(eventData)
			reporter.ObserveResponseModel(eventData)
			if prepared.applyPatch != nil {
				prepared.applyPatch.RememberDispatcherEvent(eventData)
			}

			eventType := ojson.GetBytesNoCopy(eventData, "type").String()
			var synthEvents [][]byte
			isIncompleteEvent := false
			isTerminal := false

			switch eventType {
			case "response.output_item.done":
				xaiCollectOutputItemDone(eventData, outputItemsByIndex, &outputItemsFallback)
				outputTracker.Observe(eventType, eventData)
			case "response.completed", "response.incomplete", "response.done":
				isTerminal = true
				if detail, okUsage := helps.ParseCodexUsageWithOutputItems(eventData, outputItemsByIndex, outputItemsFallback); okUsage {
					streamUsage.Observe(detail, true)
				}
				eventData = patchCodexCompletedOutput(eventData, outputItemsByIndex, outputItemsFallback)
				synthEvents, eventData = outputTracker.SynthesizeMissingOutputEvents(eventData)
				if eventType == "response.done" && prepared.responseFormat != sdktranslator.FormatOpenAIResponse {
					var normalizedType string
					normalizedType, eventData = normalizeMetaTerminalEventForTranslation(eventData, eventType)
					if pendingEventLine != nil && strings.EqualFold(pendingEventName, "response.done") {
						pendingEventLine = []byte("event: " + normalizedType)
					}
					eventType = normalizedType
				}
				isIncompleteEvent = eventType == "response.incomplete" ||
					strings.EqualFold(strings.TrimSpace(ojson.GetBytesNoCopy(eventData, "response.status").String()), "incomplete")
			default:
				outputTracker.Observe(eventType, eventData)
			}

			for _, synthEvent := range synthEvents {
				if sawEventHeader || pendingEventLine != nil {
					if synthType := ojson.GetBytesNoCopy(synthEvent, "type").String(); synthType != "" {
						if _, okEmit := emitTranslatedLine([]byte("event: "+synthType), false); !okEmit {
							return
						}
					}
				}
				if _, okEmit := emitTranslatedLine(append([]byte("data: "), synthEvent...), false); !okEmit {
					return
				}
				if _, okEmit := emitTranslatedLine([]byte{}, false); !okEmit {
					return
				}
			}

			if pendingEventLine != nil {
				if _, okEmit := emitTranslatedLine(pendingEventLine, isIncompleteEvent); !okEmit {
					return
				}
				pendingEventLine = nil
			}
			emitted, okEmit := emitTranslatedLine(append([]byte("data: "), eventData...), isIncompleteEvent)
			if !okEmit {
				return
			}
			if isTerminal {
				terminalDelivered = true
				if isIncompleteEvent && emitted == 0 {
					select {
					case out <- cliproxyexecutor.StreamChunk{Incomplete: true}:
					case <-ctx.Done():
					}
				}
			}
		}

		if pendingEventLine != nil {
			if _, okEmit := emitTranslatedLine(pendingEventLine, false); !okEmit {
				return
			}
		}

		if prepared.applyPatch != nil {
			finishEvents, errFinish := prepared.applyPatch.FinishStream()
			if errFinish != nil {
				streamUsage.PublishFailure(ctx, reporter, statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage})
			}
			for _, event := range finishEvents {
				translatedChunks := helps.TranslateStreamWithClaudeInputTokens(ctx, prepared.to, prepared.responseFormat, req.Model, prepared.originalPayload, prepared.body, event, &param, claudeInputTokens)
				for _, chunk := range translatedChunks {
					if prepared.responseFormat == sdktranslator.FormatOpenAIResponse {
						chunk = helps.EnsureResponsesUsageDetails(chunk)
					}
					select {
					case out <- cliproxyexecutor.StreamChunk{Payload: chunk}:
					case <-ctx.Done():
						return
					}
				}
			}
			if errFinish != nil {
				errFinish = statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
				streamUsage.PublishFailure(ctx, reporter, errFinish)
				select {
				case out <- cliproxyexecutor.StreamChunk{Err: errFinish}:
				case <-ctx.Done():
				}
				return
			}
		}

		if errScan := scanner.Err(); errScan != nil {
			if terminalDelivered && errors.Is(errScan, context.Canceled) {
				return
			}
			helps.RecordAPIResponseError(ctx, e.cfg, errScan)
			if !streamUsage.PublishFailure(ctx, reporter, errScan) {
				reporter.PublishFailure(ctx, errScan)
			}
			select {
			case out <- cliproxyexecutor.StreamChunk{Err: errScan}:
			case <-ctx.Done():
			}
			return
		}
		if ctx.Err() != nil || terminalDelivered {
			return
		}
		truncErr := statusErr{code: http.StatusBadGateway, msg: "upstream stream closed before terminal event", streamTruncated: true}
		helps.RecordAPIResponseError(ctx, e.cfg, truncErr)
		if !streamUsage.PublishFailure(ctx, reporter, truncErr) {
			reporter.PublishFailure(ctx, truncErr)
		}
		select {
		case out <- cliproxyexecutor.StreamChunk{Err: truncErr}:
		case <-ctx.Done():
		}
	}()

	headers := httpResp.Header.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	if headers.Get("Content-Type") == "" {
		headers.Set("Content-Type", "text/event-stream")
	}
	return &cliproxyexecutor.StreamResult{Headers: headers, Chunks: out}, nil
}
