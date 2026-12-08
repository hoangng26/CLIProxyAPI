package executor

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/thinking"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
	log "github.com/sirupsen/logrus"
)

const openAIChatResponsesWebsocketLogPrefix = "openai chat responses"

var globalOpenAIChatResponsesWebsocketSessionStore = &codexWebsocketSessionStore{
	sessions: make(map[string]*codexWebsocketSession),
}

// OpenAIChatResponsesWebsocketsExecutor executes OpenAI Chat-to-Responses requests
// over a persistent Responses WebSocket transport (`OpenAI-Beta: responses_websockets=2026-02-06`).
type OpenAIChatResponsesWebsocketsExecutor struct {
	*OpenAIChatResponsesExecutor

	store *codexWebsocketSessionStore
}

// NewOpenAIChatResponsesWebsocketsExecutor creates a WebSocket executor bound to a provider key.
func NewOpenAIChatResponsesWebsocketsExecutor(provider string, cfg *config.Config) *OpenAIChatResponsesWebsocketsExecutor {
	return &OpenAIChatResponsesWebsocketsExecutor{
		OpenAIChatResponsesExecutor: NewOpenAIChatResponsesExecutor(provider, cfg),
		store:                       globalOpenAIChatResponsesWebsocketSessionStore,
	}
}

func (e *OpenAIChatResponsesWebsocketsExecutor) sessionStore() *codexWebsocketSessionStore {
	if e == nil {
		return nil
	}
	if e.store != nil {
		return e.store
	}
	return globalOpenAIChatResponsesWebsocketSessionStore
}

func (e *OpenAIChatResponsesWebsocketsExecutor) getOrCreateSession(sessionID string) *codexWebsocketSession {
	if e == nil {
		return nil
	}
	return getOrCreateWebsocketSession(e.store, globalOpenAIChatResponsesWebsocketSessionStore, sessionID)
}

// UpstreamDisconnectChan returns the upstream disconnect notification channel for sessionID.
func (e *OpenAIChatResponsesWebsocketsExecutor) UpstreamDisconnectChan(sessionID string) <-chan error {
	sess := e.getOrCreateSession(sessionID)
	if sess == nil {
		return nil
	}
	return sess.upstreamDisconnectCh
}

// SharesExecutionSessionsWith reports whether two executors share the same WebSocket session store.
func (e *OpenAIChatResponsesWebsocketsExecutor) SharesExecutionSessionsWith(other cliproxyauth.ProviderExecutor) bool {
	if e == nil || other == nil {
		return false
	}
	store := e.sessionStore()
	if store == nil {
		return false
	}
	switch next := other.(type) {
	case *OpenAIChatResponsesWebsocketsExecutor:
		return next != nil && store == next.sessionStore()
	case *OpenAIChatResponsesAutoExecutor:
		return next != nil && next.wsExec != nil && store == next.wsExec.sessionStore()
	default:
		return false
	}
}

// CloseAuthExecutionSessions closes all active upstream WebSocket sessions bound to authID.
func (e *OpenAIChatResponsesWebsocketsExecutor) CloseAuthExecutionSessions(authID string) {
	if e == nil {
		return
	}
	closeWebsocketSessionsInStoreForAuthID(e.sessionStore(), authID, "auth_removed", openAIChatResponsesWebsocketLogPrefix, nil)
}

// CloseExecutionSession closes any active upstream WebSocket session for sessionID.
func (e *OpenAIChatResponsesWebsocketsExecutor) CloseExecutionSession(sessionID string) {
	sessionID = strings.TrimSpace(sessionID)
	if e == nil || sessionID == "" {
		return
	}
	if sessionID == cliproxyauth.CloseAllExecutionSessionsID {
		closeAllWebsocketSessionsInStore(e.sessionStore(), "executor_shutdown", openAIChatResponsesWebsocketLogPrefix, nil)
		return
	}
	store := e.sessionStore()
	if store == nil {
		return
	}
	store.mu.Lock()
	sess := store.sessions[sessionID]
	delete(store.sessions, sessionID)
	store.mu.Unlock()
	closeWebsocketSession(sess, "session_closed", openAIChatResponsesWebsocketLogPrefix)
}

func (e *OpenAIChatResponsesWebsocketsExecutor) dialWebsocket(ctx context.Context, auth *cliproxyauth.Auth, wsURL string, headers http.Header) (*websocket.Conn, *websocketConnectionCloser, *http.Response, error) {
	return dialProviderWebsocket(ctx, e.cfg, auth, wsURL, headers, "OpenAI Chat Responses")
}

func (e *OpenAIChatResponsesWebsocketsExecutor) ensureUpstreamConn(ctx context.Context, auth *cliproxyauth.Auth, sess *codexWebsocketSession, authID string, wsURL string, headers http.Header) (*websocket.Conn, *websocketConnectionCloser, *http.Response, error) {
	return ensureProviderWebsocketSessionConn(
		ctx,
		e.cfg,
		auth,
		sess,
		authID,
		wsURL,
		headers,
		openAIChatResponsesWebsocketLogPrefix,
		e.dialWebsocket,
		e.readUpstreamLoop,
	)
}

func (e *OpenAIChatResponsesWebsocketsExecutor) readUpstreamLoop(sess *codexWebsocketSession, conn *websocket.Conn) {
	if e == nil {
		return
	}
	runProviderWebsocketReadLoop(sess, conn, openAIChatResponsesWebsocketLogPrefix, func(s *codexWebsocketSession, c *websocket.Conn, reason string, err error) {
		e.invalidateUpstreamConn(s, c, reason, err)
	})
}

func (e *OpenAIChatResponsesWebsocketsExecutor) invalidateUpstreamConn(sess *codexWebsocketSession, conn *websocket.Conn, reason string, err error) {
	invalidateWebsocketSessionConnWithNotify(sess, conn, reason, err, true, openAIChatResponsesWebsocketLogPrefix)
}

func (e *OpenAIChatResponsesWebsocketsExecutor) invalidateUpstreamConnWithoutDisconnectNotify(sess *codexWebsocketSession, conn *websocket.Conn, reason string, err error) {
	invalidateWebsocketSessionConnWithNotify(sess, conn, reason, err, false, openAIChatResponsesWebsocketLogPrefix)
}

func (e *OpenAIChatResponsesWebsocketsExecutor) prepareWebsocketRequestDoc(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (*preparedOpenAIChatResponsesRequest, error) {
	return e.prepareRequestDocWithTransform(ctx, auth, req, opts, true, nil, func(doc *ojson.Doc) {
		_ = doc.Set("type", "response.create")
	})
}

func (e *OpenAIChatResponsesWebsocketsExecutor) applyWebsocketHeaders(ctx context.Context, auth *cliproxyauth.Auth, apiKey string, clientHeaders ...http.Header) http.Header {
	headers := http.Header{}
	if strings.TrimSpace(apiKey) != "" {
		headers.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}

	var ginHeaders http.Header
	if len(clientHeaders) > 0 && clientHeaders[0] != nil {
		ginHeaders = clientHeaders[0].Clone()
	} else if ctx != nil {
		if ginCtx, ok := ctx.Value("gin").(*gin.Context); ok && ginCtx != nil && ginCtx.Request != nil {
			ginHeaders = ginCtx.Request.Header.Clone()
		}
	}

	var betaHeader string
	if ginHeaders != nil {
		betaHeader = strings.TrimSpace(ginHeaders.Get("OpenAI-Beta"))
	}
	if betaHeader == "" || !strings.Contains(betaHeader, "responses_websockets=") {
		betaHeader = codexResponsesWebsocketBetaHeaderValue
	}
	headers.Set("OpenAI-Beta", betaHeader)

	var req *http.Request
	if ctx != nil {
		req = (&http.Request{Header: headers}).WithContext(ctx)
	} else {
		req = &http.Request{Header: headers}
	}
	ensureOpenAIChatResponsesUserAgent(req, ginHeaders)
	var attrs map[string]string
	if auth != nil {
		attrs = auth.Attributes
	}
	util.ApplyCustomHeadersFromAttrs(req, attrs, ginHeaders)
	return headers
}

func parseOpenAIChatResponsesWebsocketError(payload []byte) (error, bool) {
	if wsErr, ok := parseCodexWebsocketError(payload); ok {
		return wsErr, true
	}
	if errData, isErr := openAICompatStreamDataError(payload, ""); isErr {
		return errData, true
	}
	return nil, false
}

// Execute performs a non-streaming request over the Responses WebSocket transport.
func (e *OpenAIChatResponsesWebsocketsExecutor) Execute(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (resp cliproxyexecutor.Response, err error) {
	if e == nil || e.OpenAIChatResponsesExecutor == nil {
		return resp, fmt.Errorf("openai chat responses websockets executor: executor is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.SourceFormat == sdktranslator.FormatOpenAIDecisions {
		return resp, statusErr{code: http.StatusNotFound, msg: "openai-chat-responses provider does not support Decisions"}
	}
	if opts.Alt == "responses/compact" {
		if cliproxyexecutor.RequiredUpstreamWebsocket(ctx) {
			return resp, cliproxyexecutor.NewUpstreamWebsocketReplayRequiredError()
		}
		return e.OpenAIChatResponsesExecutor.Execute(ctx, auth, req, opts)
	}
	ctx = helps.EnsureSessionContext(ctx, opts, req.Payload)

	baseModel := thinking.ParseSuffix(req.Model).ModelName
	reporter := helps.NewExecutorUsageReporter(ctx, e, baseModel, auth)
	defer reporter.TrackFailure(ctx, &err)

	baseURL, apiKey := e.resolveCredentials(auth)
	wsURL := helps.ResolveOpenAIChatResponsesWebsocketURL(baseURL)
	if wsURL == "" {
		return resp, statusErr{code: http.StatusUnauthorized, msg: "missing provider baseURL"}
	}

	prepared, err := e.prepareWebsocketRequestDoc(ctx, auth, req, opts)
	if err != nil {
		return resp, err
	}
	reporter.SetTranslatedReasoningEffort(prepared.body, prepared.to.String())
	wsHeaders := e.applyWebsocketHeaders(ctx, auth, apiKey, opts.Headers)

	var authID, authLabel, authType, authValue string
	if auth != nil {
		authID = auth.ID
		authLabel = auth.Label
		authType, authValue = auth.AccountInfo()
	}

	executionSessionID := executionSessionIDFromOptions(opts)
	var sess *codexWebsocketSession
	isEphemeralSession := false
	sessionLocked := false
	unlockSession := func() {
		if sess != nil && sessionLocked {
			sess.reqMu.Unlock()
			sessionLocked = false
		}
	}
	if executionSessionID != "" {
		sess = e.getOrCreateSession(executionSessionID)
		sess.reqMu.Lock()
		sessionLocked = true
		defer unlockSession()
	} else {
		isEphemeralSession = true
		sess = newEphemeralCodexWebsocketSession()
	}

	wsReqBody := prepared.body
	wsReqLog := helps.UpstreamRequestLog{
		URL:       wsURL,
		Method:    "WEBSOCKET",
		Headers:   wsHeaders.Clone(),
		Body:      wsReqBody,
		Provider:  e.Identifier(),
		AuthID:    authID,
		AuthLabel: authLabel,
		AuthType:  authType,
		AuthValue: authValue,
	}
	helps.RecordAPIWebsocketRequest(ctx, e.cfg, wsReqLog)

	conn, closer, respHS, dialErr := e.acquireTurnConnection(ctx, auth, sess, authID, wsURL, wsHeaders, wsReqLog)
	if dialErr != nil {
		if respHS != nil && respHS.StatusCode == http.StatusUpgradeRequired && opts.ExecutionLifecycle == nil && !cliproxyexecutor.DownstreamWebsocket(ctx) && !cliproxyexecutor.RequiredUpstreamWebsocket(ctx) {
			unlockSession()
			return e.OpenAIChatResponsesExecutor.Execute(ctx, auth, req, opts)
		}
		return resp, dialErr
	}
	var upstreamHeaders http.Header
	if respHS != nil {
		upstreamHeaders = respHS.Header.Clone()
	}
	if errBind := sess.bindExecutionLifecycle(opts, conn, closer, req.Model); errBind != nil {
		unlockSession()
		closeWebsocketAfterBindFailure(sess, conn, closer)
		return resp, errBind
	}
	recordAPIWebsocketHandshake(ctx, e.cfg, respHS)
	reporter.StartResponseTTFT()
	if isEphemeralSession {
		defer func() {
			reason := "completed"
			if err != nil {
				reason = "error"
			}
			closeWebsocketSession(sess, reason, openAIChatResponsesWebsocketLogPrefix)
		}()
	}

	readCh := sess.activate(conn)
	defer func() {
		sess.clearActive(conn, readCh)
	}()

	conn, closer, readCh, errSend := e.sendWithRetry(ctx, auth, req.Model, opts, sess, isEphemeralSession, conn, closer, readCh, authID, wsURL, wsHeaders, wsReqLog, wsReqBody, reporter)
	if errSend != nil {
		return resp, errSend
	}

	outputItemsByIndex := make(map[int64][]byte)
	var outputItemsFallback [][]byte
	for {
		if ctx.Err() != nil {
			return resp, ctx.Err()
		}
		msgType, payload, errRead := readCodexWebsocketMessage(ctx, sess, conn, readCh)
		if errRead != nil {
			mappedErr := mapCodexWebsocketReadError(errRead)
			helps.RecordAPIWebsocketError(ctx, e.cfg, "read", mappedErr)
			return resp, mappedErr
		}
		if msgType != websocket.TextMessage {
			if msgType == websocket.BinaryMessage {
				errBin := fmt.Errorf("openai chat responses websockets executor: unexpected binary message")
				e.invalidateUpstreamConn(sess, conn, "unexpected_binary", errBin)
				helps.RecordAPIWebsocketError(ctx, e.cfg, "unexpected_binary", errBin)
				return resp, errBin
			}
			continue
		}
		payload = bytes.TrimSpace(payload)
		if len(payload) == 0 {
			continue
		}
		helps.ObserveResponsesTokenEvent(reporter, payload)
		helps.AppendAPIWebsocketResponse(ctx, e.cfg, payload)
		helps.EmitWebSocketResponseEvent(ctx, opts, auth, e.Identifier(), req.Model, payload)

		if wsErr, ok := parseOpenAIChatResponsesWebsocketError(payload); ok {
			e.invalidateUpstreamConnWithoutDisconnectNotify(sess, conn, "upstream_error", wsErr)
			helps.RecordAPIWebsocketError(ctx, e.cfg, "upstream_error", wsErr)
			return resp, wsErr
		}

		events := [][]byte{payload}
		if prepared.applyPatch != nil {
			prepared.applyPatch.RememberDispatcherEvent(payload)
			var errBridge error
			events, errBridge = prepared.applyPatch.Transform(payload)
			if errBridge != nil {
				e.invalidateUpstreamConn(sess, conn, "invalid_tool_arguments", errBridge)
				return resp, statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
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
				var param any
				out := sdktranslator.TranslateNonStream(ctx, prepared.to, prepared.responseFormat, req.Model, prepared.originalPayload, wsReqBody, completedData, &param)
				if helps.ApplyPatchTranslationError(param) != nil || len(out) == 0 {
					return resp, statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
				}
				if detail, okUsage := helps.ParseCodexUsageWithOutputItems(completedData, outputItemsByIndex, outputItemsFallback); okUsage {
					reporter.Publish(ctx, detail)
				} else {
					reporter.EnsurePublished(ctx)
				}
				if prepared.responseFormat == sdktranslator.FormatOpenAIResponse {
					out = helps.EnsureResponsesUsageDetails(out)
				}
				return cliproxyexecutor.Response{
					Payload:    out,
					Incomplete: eventType == "response.incomplete",
					Headers:    upstreamHeaders,
				}, nil
			}
		}
	}
}

// ExecuteStream performs a streaming request over the Responses WebSocket transport.
func (e *OpenAIChatResponsesWebsocketsExecutor) ExecuteStream(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (_ *cliproxyexecutor.StreamResult, err error) {
	if e == nil || e.OpenAIChatResponsesExecutor == nil {
		return nil, fmt.Errorf("openai chat responses websockets executor: executor is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.SourceFormat == sdktranslator.FormatOpenAIDecisions {
		return nil, statusErr{code: http.StatusBadRequest, msg: "Decisions does not support streaming"}
	}
	if opts.Alt == "responses/compact" {
		return nil, statusErr{code: http.StatusBadRequest, msg: "streaming not supported for /responses/compact"}
	}
	ctx = helps.EnsureSessionContext(ctx, opts, req.Payload)

	baseModel := thinking.ParseSuffix(req.Model).ModelName
	reporter := helps.NewExecutorUsageReporter(ctx, e, baseModel, auth)
	defer reporter.TrackFailure(ctx, &err)

	baseURL, apiKey := e.resolveCredentials(auth)
	wsURL := helps.ResolveOpenAIChatResponsesWebsocketURL(baseURL)
	if wsURL == "" {
		return nil, statusErr{code: http.StatusUnauthorized, msg: "missing provider baseURL"}
	}

	prepared, err := e.prepareWebsocketRequestDoc(ctx, auth, req, opts)
	if err != nil {
		return nil, err
	}
	reporter.SetTranslatedReasoningEffort(prepared.body, prepared.to.String())
	wsHeaders := e.applyWebsocketHeaders(ctx, auth, apiKey, opts.Headers)

	var authID, authLabel, authType, authValue string
	if auth != nil {
		authID = auth.ID
		authLabel = auth.Label
		authType, authValue = auth.AccountInfo()
	}

	executionSessionID := executionSessionIDFromOptions(opts)
	var sess *codexWebsocketSession
	isEphemeralSession := false
	if executionSessionID != "" {
		sess = e.getOrCreateSession(executionSessionID)
		if sess != nil {
			sess.reqMu.Lock()
		}
	} else {
		isEphemeralSession = true
		sess = newEphemeralCodexWebsocketSession()
	}
	streamSessionLocked := sess != nil && !isEphemeralSession
	unlockStreamSession := func() {
		if sess != nil && streamSessionLocked {
			sess.reqMu.Unlock()
			streamSessionLocked = false
		}
	}

	wsReqBody := prepared.body
	wsReqLog := helps.UpstreamRequestLog{
		URL:       wsURL,
		Method:    "WEBSOCKET",
		Headers:   wsHeaders.Clone(),
		Body:      wsReqBody,
		Provider:  e.Identifier(),
		AuthID:    authID,
		AuthLabel: authLabel,
		AuthType:  authType,
		AuthValue: authValue,
	}
	helps.RecordAPIWebsocketRequest(ctx, e.cfg, wsReqLog)

	conn, closer, respHS, dialErr := e.acquireTurnConnection(ctx, auth, sess, authID, wsURL, wsHeaders, wsReqLog)
	if dialErr != nil {
		unlockStreamSession()
		if respHS != nil && respHS.StatusCode == http.StatusUpgradeRequired && opts.ExecutionLifecycle == nil && !cliproxyexecutor.DownstreamWebsocket(ctx) && !cliproxyexecutor.RequiredUpstreamWebsocket(ctx) {
			return e.OpenAIChatResponsesExecutor.ExecuteStream(ctx, auth, req, opts)
		}
		return nil, dialErr
	}
	var upstreamHeaders http.Header
	if respHS != nil {
		upstreamHeaders = respHS.Header.Clone()
	}
	if errBind := sess.bindExecutionLifecycle(opts, conn, closer, req.Model); errBind != nil {
		unlockStreamSession()
		closeWebsocketAfterBindFailure(sess, conn, closer)
		return nil, errBind
	}
	recordAPIWebsocketHandshake(ctx, e.cfg, respHS)
	reporter.StartResponseTTFT()

	readCh := sess.activate(conn)
	conn, closer, readCh, errSend := e.sendWithRetry(ctx, auth, req.Model, opts, sess, isEphemeralSession, conn, closer, readCh, authID, wsURL, wsHeaders, wsReqLog, wsReqBody, reporter)
	if errSend != nil {
		unlockStreamSession()
		return nil, errSend
	}

	out := make(chan cliproxyexecutor.StreamChunk)
	go func() {
		terminateReason := "completed"
		var streamUsage helps.StreamUsageBuffer
		var terminalDelivered bool

		defer close(out)
		defer func() {
			if sess != nil {
				sess.clearActive(conn, readCh)
				unlockStreamSession()
				if isEphemeralSession {
					closeWebsocketSession(sess, terminateReason, openAIChatResponsesWebsocketLogPrefix)
				}
			} else if closer != nil {
				if errClose := closer.Close(); errClose != nil {
					log.Errorf("openai chat responses websockets executor: close websocket error: %v", errClose)
				}
			}
		}()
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

		send := func(chunk cliproxyexecutor.StreamChunk) bool {
			select {
			case out <- chunk:
				return true
			case <-ctx.Done():
				return false
			}
		}

		invalidatePatchAttempt := func() {
			terminateReason = "invalid_tool_arguments"
			errPatch := statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
			if sess != nil {
				e.invalidateUpstreamConnWithoutDisconnectNotify(sess, conn, terminateReason, errPatch)
			}
			streamUsage.PublishFailure(ctx, reporter, errPatch)
		}

		claudeInputTokens := helps.NewClaudeInputTokenState(prepared.from, prepared.to, prepared.responseFormat, prepared.originalPayload)
		var param any
		outputItemsByIndex := make(map[int64][]byte)
		var outputItemsFallback [][]byte
		var outputTracker helps.ResponsesStreamOutputTracker
		emittedPayload := false

		emitDownstreamEvent := func(ev []byte, isIncomplete bool) (int, bool) {
			if cliproxyexecutor.DownstreamWebsocket(ctx) {
				downstreamPayload := helps.EnsureResponsesUsageDetails(ev)
				if !send(cliproxyexecutor.StreamChunk{Payload: downstreamPayload, Incomplete: isIncomplete}) {
					terminateReason = "context_done"
					return 0, false
				}
				emittedPayload = true
				return 1, true
			}
			normalized := normalizeCodexWebsocketCompletion(ev)
			line := encodeCodexWebsocketAsSSE(normalized)
			chunks := helps.TranslateStreamWithClaudeInputTokens(ctx, prepared.to, prepared.responseFormat, req.Model, prepared.originalPayload, wsReqBody, line, &param, claudeInputTokens)
			helps.RecordApplyPatchStreamFailureWithUsage(ctx, param, reporter, &streamUsage, statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage})
			for i := range chunks {
				chunk := chunks[i]
				if prepared.responseFormat == sdktranslator.FormatOpenAIResponse {
					chunk = helps.EnsureResponsesUsageDetails(chunk)
				}
				if !send(cliproxyexecutor.StreamChunk{Payload: chunk, Incomplete: isIncomplete}) {
					terminateReason = "context_done"
					return 0, false
				}
				emittedPayload = true
			}
			if helps.StopApplyPatchStreamWithUsage(ctx, param, reporter, &streamUsage, out, statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}) {
				terminateReason = "invalid_tool_arguments"
				if sess != nil {
					e.invalidateUpstreamConnWithoutDisconnectNotify(sess, conn, terminateReason, statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage})
				}
				return 0, false
			}
			return len(chunks), true
		}

		for {
			if ctx.Err() != nil {
				terminateReason = "context_done"
				_ = send(cliproxyexecutor.StreamChunk{Err: ctx.Err()})
				return
			}
			msgType, payload, errRead := readCodexWebsocketMessage(ctx, sess, conn, readCh)
			if errRead != nil {
				if ctx.Err() != nil {
					terminateReason = "context_done"
					_ = send(cliproxyexecutor.StreamChunk{Err: ctx.Err()})
					return
				}
				if prepared.applyPatch != nil {
					if errFinish := prepared.applyPatch.Finish(); errFinish != nil {
						events, _ := prepared.applyPatch.Bridge.Fail(errFinish)
						errBridge := statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
						invalidatePatchAttempt()
						for _, event := range events {
							_, _ = emitDownstreamEvent(event, false)
						}
						_ = send(cliproxyexecutor.StreamChunk{Err: errBridge})
						return
					}
				}
				mappedErr := mapCodexWebsocketReadError(errRead)
				terminateReason = "read_error"
				helps.RecordAPIWebsocketError(ctx, e.cfg, "read", mappedErr)
				if !streamUsage.PublishFailure(ctx, reporter, mappedErr) {
					reporter.PublishFailure(ctx, mappedErr)
				}
				_ = send(cliproxyexecutor.StreamChunk{Err: mappedErr})
				return
			}
			if msgType != websocket.TextMessage {
				if msgType == websocket.BinaryMessage {
					errBin := fmt.Errorf("openai chat responses websockets executor: unexpected binary message")
					terminateReason = "unexpected_binary"
					helps.RecordAPIWebsocketError(ctx, e.cfg, "unexpected_binary", errBin)
					if !streamUsage.PublishFailure(ctx, reporter, errBin) {
						reporter.PublishFailure(ctx, errBin)
					}
					e.invalidateUpstreamConn(sess, conn, "unexpected_binary", errBin)
					_ = send(cliproxyexecutor.StreamChunk{Err: errBin})
					return
				}
				continue
			}

			payload = bytes.TrimSpace(payload)
			if len(payload) == 0 {
				continue
			}
			reporter.MarkFirstResponseByte()
			helps.AppendAPIWebsocketResponse(ctx, e.cfg, payload)
			helps.EmitWebSocketResponseEvent(ctx, opts, auth, e.Identifier(), req.Model, payload)

			if wsErr, ok := parseOpenAIChatResponsesWebsocketError(payload); ok {
				terminateReason = "upstream_error"
				helps.RecordAPIWebsocketError(ctx, e.cfg, "upstream_error", wsErr)
				if !streamUsage.PublishFailure(ctx, reporter, wsErr) {
					reporter.PublishFailure(ctx, wsErr)
				}
				if sess != nil {
					e.invalidateUpstreamConnWithoutDisconnectNotify(sess, conn, "upstream_error", wsErr)
					sess.clearActive(conn, readCh)
					unlockStreamSession()
				}
				_ = send(cliproxyexecutor.StreamChunk{Err: wsErr})
				if emittedPayload {
					sess.notifyUpstreamDisconnect(wsErr)
				}
				return
			}

			helps.ObserveResponsesTokenEvent(reporter, payload)
			streamUsage.ObserveResponsesStream(payload)
			reporter.ObserveResponseModel(payload)

			events := [][]byte{payload}
			if prepared.applyPatch != nil {
				prepared.applyPatch.RememberDispatcherEvent(payload)
				var errBridge error
				events, errBridge = prepared.applyPatch.Transform(payload)
				if errBridge != nil {
					errBridge = statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
					invalidatePatchAttempt()
					for _, event := range events {
						_, _ = emitDownstreamEvent(event, false)
					}
					_ = send(cliproxyexecutor.StreamChunk{Err: errBridge})
					return
				}
			}

			for _, ev := range events {
				reporter.ObserveResponseModel(ev)
				eventType := ojson.GetBytesNoCopy(ev, "type").String()
				patchTerminal := prepared.applyPatch != nil && prepared.applyPatch.Active() && (eventType == "response.incomplete" || eventType == "response.failed")
				isTerminal := eventType == "response.completed" || eventType == "response.done" || eventType == "response.incomplete" || eventType == "error" || patchTerminal
				var synthEvents [][]byte
				isIncomplete := false

				switch eventType {
				case "response.output_item.done":
					xaiCollectOutputItemDone(ev, outputItemsByIndex, &outputItemsFallback)
					outputTracker.Observe(eventType, ev)
				case "response.completed", "response.incomplete", "response.done":
					if detail, okUsage := helps.ParseCodexUsageWithOutputItems(ev, outputItemsByIndex, outputItemsFallback); okUsage {
						streamUsage.Observe(detail, true)
					}
					ev = patchCodexCompletedOutput(ev, outputItemsByIndex, outputItemsFallback)
					synthEvents, ev = outputTracker.SynthesizeMissingOutputEvents(ev)
					if eventType == "response.done" && !cliproxyexecutor.DownstreamWebsocket(ctx) && prepared.responseFormat != sdktranslator.FormatOpenAIResponse {
						eventType, ev = normalizeMetaTerminalEventForTranslation(ev, eventType)
					}
					isIncomplete = eventType == "response.incomplete" ||
						strings.EqualFold(strings.TrimSpace(ojson.GetBytesNoCopy(ev, "response.status").String()), "incomplete")
				default:
					outputTracker.Observe(eventType, ev)
				}

				for _, synthEvent := range synthEvents {
					if _, okEmit := emitDownstreamEvent(synthEvent, false); !okEmit {
						return
					}
				}
				emitted, okEmit := emitDownstreamEvent(ev, isIncomplete)
				if !okEmit {
					return
				}
				if isTerminal {
					terminalDelivered = true
					if isIncomplete && emitted == 0 {
						_ = send(cliproxyexecutor.StreamChunk{Incomplete: true})
					}
					return
				}
			}
		}
	}()

	if upstreamHeaders == nil {
		upstreamHeaders = make(http.Header)
	}
	if !cliproxyexecutor.DownstreamWebsocket(ctx) && upstreamHeaders.Get("Content-Type") == "" {
		upstreamHeaders.Set("Content-Type", "text/event-stream")
	}
	return &cliproxyexecutor.StreamResult{Headers: upstreamHeaders, Chunks: out}, nil
}

func (e *OpenAIChatResponsesWebsocketsExecutor) acquireTurnConnection(
	ctx context.Context,
	auth *cliproxyauth.Auth,
	sess *codexWebsocketSession,
	authID string,
	wsURL string,
	wsHeaders http.Header,
	wsReqLog helps.UpstreamRequestLog,
) (*websocket.Conn, *websocketConnectionCloser, *http.Response, error) {
	if cliproxyexecutor.RequiredUpstreamWebsocket(ctx) {
		conn, closer := existingWebsocketSessionConn(sess, authID, wsURL, executionProxyURL(ctx, sess.effectiveConfig(authID, e.cfg), auth))
		if conn == nil {
			return nil, nil, nil, cliproxyexecutor.NewUpstreamWebsocketReplayRequiredError()
		}
		return conn, closer, nil, nil
	}

	dialCtx := cliproxyexecutor.WithUpstreamAttemptTracker(ctx)
	conn, closer, respHS, errDial := e.ensureUpstreamConn(dialCtx, auth, sess, authID, wsURL, wsHeaders)
	if errDial != nil {
		bodyErr := recordWebsocketDialFailure(ctx, e.cfg, wsReqLog, respHS, errDial)
		if cliproxyexecutor.UpstreamAttempted(dialCtx) {
			cliproxyexecutor.MarkUpstreamAttempt(ctx)
		}
		if respHS != nil && respHS.StatusCode > 0 {
			return nil, nil, respHS, newOpenAICompatStatusError(respHS.StatusCode, respHS.Header, bodyErr)
		}
		return nil, nil, respHS, errDial
	}
	return conn, closer, respHS, nil
}

func (e *OpenAIChatResponsesWebsocketsExecutor) sendWithRetry(
	ctx context.Context,
	auth *cliproxyauth.Auth,
	reqModel string,
	opts cliproxyexecutor.Options,
	sess *codexWebsocketSession,
	isEphemeralSession bool,
	conn *websocket.Conn,
	closer *websocketConnectionCloser,
	readCh chan codexWebsocketRead,
	authID string,
	wsURL string,
	wsHeaders http.Header,
	wsReqLog helps.UpstreamRequestLog,
	wsReqBody []byte,
	reporter *helps.UsageReporter,
) (*websocket.Conn, *websocketConnectionCloser, chan codexWebsocketRead, error) {
	cliproxyexecutor.MarkUpstreamAttempt(ctx)
	errSend := writeWebsocketPayloadMessage(openAIChatResponsesWebsocketLogPrefix, sess, conn, wsReqBody)
	if errSend == nil {
		return conn, closer, readCh, nil
	}

	errSend = mapCodexWebsocketWriteError(sess, conn, errSend)
	helps.RecordAPIWebsocketError(ctx, e.cfg, "send", errSend)
	if sess == nil || isEphemeralSession {
		if sess != nil {
			e.invalidateUpstreamConn(sess, conn, "send_error", errSend)
			sess.clearActive(conn, readCh)
			if isEphemeralSession {
				closeWebsocketSession(sess, "send_error", openAIChatResponsesWebsocketLogPrefix)
			}
		} else if closer != nil {
			_ = closer.Close()
		}
		return nil, nil, nil, errSend
	}

	if cliproxyexecutor.RequiredUpstreamWebsocket(ctx) {
		e.invalidateUpstreamConnWithoutDisconnectNotify(sess, conn, "send_error", errSend)
		sess.clearActive(conn, readCh)
		if !shouldRetryCodexWebsocketSend(errSend) {
			return nil, nil, nil, errSend
		}
		return nil, nil, nil, cliproxyexecutor.NewUpstreamWebsocketReplayRequiredError()
	}

	e.invalidateUpstreamConn(sess, conn, "send_error", errSend)
	if !shouldRetryCodexWebsocketSend(errSend) {
		sess.clearActive(conn, readCh)
		return nil, nil, nil, errSend
	}

	connRetry, closerRetry, respHSRetry, errDialRetry := e.ensureUpstreamConn(ctx, auth, sess, authID, wsURL, wsHeaders)
	if errDialRetry != nil || connRetry == nil {
		bodyErrRetry := recordWebsocketDialRetryFailure(ctx, e.cfg, wsReqLog, respHSRetry, errDialRetry)
		sess.clearActive(conn, readCh)
		if respHSRetry != nil && respHSRetry.StatusCode > 0 {
			return nil, nil, nil, newOpenAICompatStatusError(respHSRetry.StatusCode, respHSRetry.Header, bodyErrRetry)
		}
		return nil, nil, nil, errDialRetry
	}

	previousConn, previousReadCh := conn, readCh
	conn = connRetry
	closer = closerRetry
	if errBind := sess.bindExecutionLifecycle(opts, conn, closer, reqModel); errBind != nil {
		clearRetryActiveState(sess, previousConn, previousReadCh)
		closeWebsocketAfterBindFailure(sess, conn, closer)
		return nil, nil, nil, errBind
	}
	readCh = sess.activate(conn)

	retryLog := wsReqLog
	retryLog.Headers = wsHeaders.Clone()
	retryLog.Body = wsReqBody
	helps.RecordAPIWebsocketRequest(ctx, e.cfg, retryLog)
	recordAPIWebsocketHandshake(ctx, e.cfg, respHSRetry)
	reporter.StartResponseTTFT()
	cliproxyexecutor.MarkUpstreamAttempt(ctx)
	if errSendRetry := writeWebsocketPayloadMessage(openAIChatResponsesWebsocketLogPrefix, sess, conn, wsReqBody); errSendRetry != nil {
		errSendRetry = mapCodexWebsocketWriteError(sess, conn, errSendRetry)
		helps.RecordAPIWebsocketError(ctx, e.cfg, "send_retry", errSendRetry)
		e.invalidateUpstreamConn(sess, conn, "send_error", errSendRetry)
		sess.clearActive(conn, readCh)
		return nil, nil, nil, errSendRetry
	}
	return conn, closer, readCh, nil
}
