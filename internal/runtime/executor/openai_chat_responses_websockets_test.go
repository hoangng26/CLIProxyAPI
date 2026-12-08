package executor

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/gorilla/websocket"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	_ "github.com/router-for-me/CLIProxyAPI/v8/internal/translator"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

func TestOpenAIChatResponsesAutoExecutor_WebsocketRoutingAndFallback(t *testing.T) {
	t.Run("downstream websocket with websockets enabled streams turns and reuses connection", func(t *testing.T) {
		var upgradeCount atomic.Int32
		var mu sync.Mutex
		var upgradePaths []string
		var upgradeBetaHeaders []string
		var upgradeAuthHeaders []string
		var receivedFrames [][]byte

		upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			upgradeCount.Add(1)
			mu.Lock()
			upgradePaths = append(upgradePaths, r.URL.Path)
			upgradeBetaHeaders = append(upgradeBetaHeaders, r.Header.Get("OpenAI-Beta"))
			upgradeAuthHeaders = append(upgradeAuthHeaders, r.Header.Get("Authorization"))
			mu.Unlock()

			conn, errUpgrade := upgrader.Upgrade(w, r, nil)
			if errUpgrade != nil {
				t.Errorf("upgrade websocket: %v", errUpgrade)
				return
			}
			defer func() { _ = conn.Close() }()

			turn := 0
			for {
				_, payload, errRead := conn.ReadMessage()
				if errRead != nil {
					return
				}
				turn++
				mu.Lock()
				receivedFrames = append(receivedFrames, bytes.Clone(payload))
				mu.Unlock()

				respID := "resp_ws_1"
				text := "Turn 1 reply"
				if turn == 2 {
					respID = "resp_ws_2"
					text = "Turn 2 reply"
				}
				events := []string{
					`{"type":"response.created","response":{"id":"` + respID + `","object":"response","status":"in_progress","model":"gpt-5"}}`,
					`{"type":"response.output_item.added","output_index":0,"item":{"id":"msg_` + respID + `","type":"message","role":"assistant","status":"in_progress","content":[]}}`,
					`{"type":"response.output_text.delta","item_id":"msg_` + respID + `","output_index":0,"content_index":0,"delta":"` + text + `"}`,
					`{"type":"response.output_item.done","output_index":0,"item":{"id":"msg_` + respID + `","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"` + text + `"}]}}`,
					`{"type":"response.completed","response":{"id":"` + respID + `","object":"response","status":"completed","model":"gpt-5","output":[{"id":"msg_` + respID + `","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"` + text + `"}]}],"usage":{"input_tokens":10,"output_tokens":4,"total_tokens":14}}}`,
				}
				for _, ev := range events {
					if errWrite := conn.WriteMessage(websocket.TextMessage, []byte(ev)); errWrite != nil {
						return
					}
				}
			}
		}))
		defer server.Close()

		sessionID := "ocr-ws-reuse-session"
		cfg := &config.Config{
			OpenAIChatResponses: []config.OpenAIChatResponses{
				{
					Name:       "primary",
					BaseURL:    server.URL,
					Websockets: true,
					APIKeyEntries: []config.OpenAIChatResponsesAPIKey{
						{APIKey: "sk-ws-123"},
					},
				},
			},
		}
		exec := NewOpenAIChatResponsesAutoExecutor("openai-chat-responses-primary", cfg)
		t.Cleanup(func() { exec.CloseExecutionSession(sessionID) })

		auth := &cliproxyauth.Auth{
			ID:       "auth-ocr-ws-1",
			Provider: "openai-chat-responses-primary",
			Attributes: map[string]string{
				"source":         "config",
				"config_index":   "0",
				"responses_name": "primary",
				"provider_key":   "openai-chat-responses-primary",
				"base_url":       server.URL,
				"api_key":        "sk-ws-123",
				"websockets":     "true",
			},
		}

		ctx := cliproxyexecutor.WithDownstreamWebsocket(context.Background())
		opts := cliproxyexecutor.Options{
			SourceFormat:   sdktranslator.FormatOpenAIResponse,
			ResponseFormat: sdktranslator.FormatOpenAIResponse,
			Stream:         true,
			Metadata: map[string]any{
				cliproxyexecutor.ExecutionSessionMetadataKey: sessionID,
			},
		}

		res1, err1 := exec.ExecuteStream(ctx, auth, cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","input":[{"type":"message","role":"user","content":"turn 1"}]}`),
		}, opts)
		if err1 != nil {
			t.Fatalf("turn 1 ExecuteStream error = %v", err1)
		}
		var turn1Chunks [][]byte
		for ch := range res1.Chunks {
			if ch.Err != nil {
				t.Fatalf("turn 1 chunk err = %v", ch.Err)
			}
			if len(ch.Payload) > 0 {
				turn1Chunks = append(turn1Chunks, ch.Payload)
			}
		}
		if joined := string(bytes.Join(turn1Chunks, []byte("\n"))); !strings.Contains(joined, "Turn 1 reply") {
			t.Fatalf("turn 1 missing expected reply: %s", joined)
		}

		res2, err2 := exec.ExecuteStream(ctx, auth, cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","previous_response_id":"resp_ws_1","input":[{"type":"message","role":"user","content":"turn 2"}]}`),
		}, opts)
		if err2 != nil {
			t.Fatalf("turn 2 ExecuteStream error = %v", err2)
		}
		var turn2Chunks [][]byte
		for ch := range res2.Chunks {
			if ch.Err != nil {
				t.Fatalf("turn 2 chunk err = %v", ch.Err)
			}
			if len(ch.Payload) > 0 {
				turn2Chunks = append(turn2Chunks, ch.Payload)
			}
		}
		if joined := string(bytes.Join(turn2Chunks, []byte("\n"))); !strings.Contains(joined, "Turn 2 reply") {
			t.Fatalf("turn 2 missing expected reply: %s", joined)
		}

		if got := upgradeCount.Load(); got != 1 {
			t.Fatalf("websocket upgrade count = %d, want 1 (connection reused across turns)", got)
		}

		mu.Lock()
		defer mu.Unlock()
		if len(upgradePaths) != 1 || upgradePaths[0] != "/v1/responses" {
			t.Fatalf("upgradePaths = %v, want [/v1/responses]", upgradePaths)
		}
		if len(upgradeBetaHeaders) != 1 || upgradeBetaHeaders[0] != "responses_websockets=2026-02-06" {
			t.Fatalf("OpenAI-Beta = %v, want [responses_websockets=2026-02-06]", upgradeBetaHeaders)
		}
		if len(upgradeAuthHeaders) != 1 || upgradeAuthHeaders[0] != "Bearer sk-ws-123" {
			t.Fatalf("Authorization = %v, want [Bearer sk-ws-123]", upgradeAuthHeaders)
		}
		if len(receivedFrames) != 2 {
			t.Fatalf("receivedFrames count = %d, want 2", len(receivedFrames))
		}
		if gotType := ojson.GetBytesNoCopy(receivedFrames[0], "type").String(); gotType != "response.create" {
			t.Fatalf("frame[0].type = %q, want response.create", gotType)
		}
		if gotType := ojson.GetBytesNoCopy(receivedFrames[1], "type").String(); gotType != "response.create" {
			t.Fatalf("frame[1].type = %q, want response.create", gotType)
		}
		if gotPrev := ojson.GetBytesNoCopy(receivedFrames[1], "previous_response_id").String(); gotPrev != "resp_ws_1" {
			t.Fatalf("frame[1].previous_response_id = %q, want resp_ws_1", gotPrev)
		}
	})

	t.Run("websockets false falls back to HTTP POST and RequiredUpstreamWebsocket returns 426", func(t *testing.T) {
		var httpCount atomic.Int32
		var wsUpgradeAttempted atomic.Bool

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				wsUpgradeAttempted.Store(true)
				http.Error(w, "unexpected websocket upgrade", http.StatusBadRequest)
				return
			}
			httpCount.Add(1)
			rawBody, _ := io.ReadAll(r.Body)
			if ojson.GetBytesNoCopy(rawBody, "stream").Bool() {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_http_stream\",\"object\":\"response\",\"status\":\"completed\",\"model\":\"gpt-5\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"HTTP stream fallback\"}]}]}}\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"id":"resp_http_1","object":"response","status":"completed","model":"gpt-5","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"HTTP fallback"}]}]}`)
		}))
		defer server.Close()

		exec := NewOpenAIChatResponsesAutoExecutor("openai-chat-responses-http-fallback", &config.Config{})
		auth := &cliproxyauth.Auth{
			ID:       "auth-ocr-http-only",
			Provider: "openai-chat-responses-http-fallback",
			Attributes: map[string]string{
				"base_url":   server.URL,
				"api_key":    "sk-http-only",
				"websockets": "false",
			},
		}

		// DownstreamWebsocket + websockets:false -> HTTP POST fallback (ExecuteStream & Execute)
		wsCtx := cliproxyexecutor.WithDownstreamWebsocket(context.Background())
		req := cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","input":"hello"}`),
		}
		opts := cliproxyexecutor.Options{
			SourceFormat:   sdktranslator.FormatOpenAIResponse,
			ResponseFormat: sdktranslator.FormatOpenAIResponse,
		}

		streamRes, errStream := exec.ExecuteStream(wsCtx, auth, req, opts)
		if errStream != nil {
			t.Fatalf("ExecuteStream fallback error = %v", errStream)
		}
		var streamPayloads [][]byte
		for ch := range streamRes.Chunks {
			if ch.Err != nil {
				t.Fatalf("ExecuteStream fallback chunk err = %v", ch.Err)
			}
			streamPayloads = append(streamPayloads, ch.Payload)
		}
		if !strings.Contains(string(bytes.Join(streamPayloads, []byte("\n"))), "HTTP stream fallback") {
			t.Fatalf("expected HTTP stream fallback payload, got %s", bytes.Join(streamPayloads, []byte("\n")))
		}

		execRes, errExec := exec.Execute(wsCtx, auth, req, opts)
		if errExec != nil {
			t.Fatalf("Execute fallback error = %v", errExec)
		}
		if !strings.Contains(string(execRes.Payload), "HTTP fallback") {
			t.Fatalf("expected HTTP execute fallback payload, got %s", execRes.Payload)
		}
		if wsUpgradeAttempted.Load() {
			t.Fatal("unexpected websocket upgrade when websockets=false")
		}
		if httpCount.Load() != 2 {
			t.Fatalf("httpCount = %d, want 2", httpCount.Load())
		}

		// RequiredUpstreamWebsocket + websockets:false -> NewUpstreamWebsocketReplayRequiredError()
		reqWSOpts := cliproxyexecutor.WithRequiredUpstreamWebsocket(wsCtx)
		_, errReqStream := exec.ExecuteStream(reqWSOpts, auth, req, opts)
		if !cliproxyexecutor.IsUpstreamWebsocketReplayRequired(errReqStream) {
			t.Fatalf("ExecuteStream(RequiredUpstreamWebsocket) err = %v, want UpstreamWebsocketReplayRequiredError", errReqStream)
		}
		_, errReqExec := exec.Execute(reqWSOpts, auth, req, opts)
		if !cliproxyexecutor.IsUpstreamWebsocketReplayRequired(errReqExec) {
			t.Fatalf("Execute(RequiredUpstreamWebsocket) err = %v, want UpstreamWebsocketReplayRequiredError", errReqExec)
		}
	})

	t.Run("CloseExecutionSession and CloseAuthExecutionSessions close upstream websocket connections", func(t *testing.T) {
		var connectedCount atomic.Int32
		var closedCount atomic.Int32
		closedNotify := make(chan struct{}, 4)

		upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, errUpgrade := upgrader.Upgrade(w, r, nil)
			if errUpgrade != nil {
				t.Errorf("upgrade websocket: %v", errUpgrade)
				return
			}
			connectedCount.Add(1)
			defer func() {
				_ = conn.Close()
				closedCount.Add(1)
				closedNotify <- struct{}{}
			}()

			for {
				_, _, errRead := conn.ReadMessage()
				if errRead != nil {
					return
				}
				_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"resp_close","object":"response","status":"completed","model":"gpt-5","output":[]}}`))
			}
		}))
		defer server.Close()

		exec := NewOpenAIChatResponsesAutoExecutor("openai-chat-responses-close", &config.Config{})
		authA := &cliproxyauth.Auth{
			ID:       "auth-close-a",
			Provider: "openai-chat-responses-close",
			Attributes: map[string]string{
				"base_url":   server.URL,
				"api_key":    "sk-a",
				"websockets": "true",
			},
		}
		authB := &cliproxyauth.Auth{
			ID:       "auth-close-b",
			Provider: "openai-chat-responses-close",
			Attributes: map[string]string{
				"base_url":   server.URL,
				"api_key":    "sk-b",
				"websockets": "true",
			},
		}

		ctx := cliproxyexecutor.WithDownstreamWebsocket(context.Background())
		runTurn := func(auth *cliproxyauth.Auth, sessionID string) {
			res, err := exec.ExecuteStream(ctx, auth, cliproxyexecutor.Request{
				Model:   "gpt-5",
				Payload: []byte(`{"model":"gpt-5","input":"hi"}`),
			}, cliproxyexecutor.Options{
				SourceFormat:   sdktranslator.FormatOpenAIResponse,
				ResponseFormat: sdktranslator.FormatOpenAIResponse,
				Metadata: map[string]any{
					cliproxyexecutor.ExecutionSessionMetadataKey: sessionID,
				},
			})
			if err != nil {
				t.Fatalf("ExecuteStream(%s) error = %v", sessionID, err)
			}
			for ch := range res.Chunks {
				if ch.Err != nil {
					t.Fatalf("ExecuteStream(%s) chunk err = %v", sessionID, ch.Err)
				}
			}
		}

		runTurn(authA, "sess-close-a")
		runTurn(authB, "sess-close-b")
		if connectedCount.Load() != 2 {
			t.Fatalf("connectedCount = %d, want 2", connectedCount.Load())
		}

		if discCh := exec.UpstreamDisconnectChan("sess-close-a"); discCh == nil {
			t.Fatal("expected non-nil UpstreamDisconnectChan")
		}
		exec2 := NewOpenAIChatResponsesAutoExecutor("openai-chat-responses-close", &config.Config{})
		if !exec.SharesExecutionSessionsWith(exec2) {
			t.Fatal("expected executors sharing global store to report SharesExecutionSessionsWith=true")
		}

		exec.CloseExecutionSession("sess-close-a")
		select {
		case <-closedNotify:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for CloseExecutionSession to close upstream websocket")
		}
		if closedCount.Load() != 1 {
			t.Fatalf("closedCount after CloseExecutionSession = %d, want 1", closedCount.Load())
		}

		exec.CloseAuthExecutionSessions("auth-close-b")
		select {
		case <-closedNotify:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for CloseAuthExecutionSessions to close upstream websocket")
		}
		if closedCount.Load() != 2 {
			t.Fatalf("closedCount after CloseAuthExecutionSessions = %d, want 2", closedCount.Load())
		}
	})

	t.Run("user payload rules apply as final semantic barrier on response.create frames", func(t *testing.T) {
		var mu sync.Mutex
		var capturedFrame []byte

		upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, errUpgrade := upgrader.Upgrade(w, r, nil)
			if errUpgrade != nil {
				t.Errorf("upgrade websocket: %v", errUpgrade)
				return
			}
			defer func() { _ = conn.Close() }()

			_, payload, errRead := conn.ReadMessage()
			if errRead != nil {
				return
			}
			mu.Lock()
			capturedFrame = bytes.Clone(payload)
			mu.Unlock()

			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"resp_payload_rule","object":"response","status":"completed","model":"gpt-5","output":[]}}`))
		}))
		defer server.Close()

		cfg := &config.Config{
			Payload: config.PayloadConfig{
				Default: []config.PayloadRule{
					{
						Models: []config.PayloadModelRule{
							{Name: "gpt-5", Protocol: "codex"},
						},
						Params: map[string]any{
							"service_tier": "priority",
							"temperature":  0.2,
						},
					},
				},
				Override: []config.PayloadRule{
					{
						Models: []config.PayloadModelRule{
							{Name: "gpt-5", Protocol: "codex"},
						},
						Params: map[string]any{
							"temperature": 0.9,
						},
					},
				},
				Filter: []config.PayloadFilterRule{
					{
						Models: []config.PayloadModelRule{
							{Name: "gpt-5", Protocol: "codex"},
						},
						Params: []string{"user"},
					},
				},
			},
		}

		exec := NewOpenAIChatResponsesAutoExecutor("openai-chat-responses-rules", cfg)
		auth := &cliproxyauth.Auth{
			ID:       "auth-ocr-rules",
			Provider: "openai-chat-responses-rules",
			Attributes: map[string]string{
				"base_url":   server.URL,
				"api_key":    "sk-rules",
				"websockets": "true",
			},
		}

		ctx := cliproxyexecutor.WithDownstreamWebsocket(context.Background())
		res, err := exec.ExecuteStream(ctx, auth, cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","temperature":0.1,"user":"drop-me","input":"hello"}`),
		}, cliproxyexecutor.Options{
			SourceFormat:   sdktranslator.FormatOpenAIResponse,
			ResponseFormat: sdktranslator.FormatOpenAIResponse,
		})
		if err != nil {
			t.Fatalf("ExecuteStream error = %v", err)
		}
		for ch := range res.Chunks {
			if ch.Err != nil {
				t.Fatalf("chunk err = %v", ch.Err)
			}
		}

		mu.Lock()
		frame := bytes.Clone(capturedFrame)
		mu.Unlock()
		if got := ojson.GetBytesNoCopy(frame, "type").String(); got != "response.create" {
			t.Fatalf("type = %q, want response.create; frame=%s", got, frame)
		}
		if got := ojson.GetBytesNoCopy(frame, "service_tier").String(); got != "priority" {
			t.Fatalf("service_tier = %q, want priority (default rule); frame=%s", got, frame)
		}
		if got := ojson.GetBytesNoCopy(frame, "temperature").Float(); got != 0.9 {
			t.Fatalf("temperature = %v, want 0.9 (override rule); frame=%s", got, frame)
		}
		if ojson.GetBytesNoCopy(frame, "user").Exists() {
			t.Fatalf("expected user field filtered out; frame=%s", frame)
		}
	})

	t.Run("non-stream Execute over websocket, RequiredUpstreamWebsocket missing session, send-retry, and delegation methods", func(t *testing.T) {
		var turnCount atomic.Int32
		var failSecondConnOnce atomic.Bool
		failSecondConnOnce.Store(true)

		upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/models" {
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"data":[]}`)
				return
			}
			conn, errUpgrade := upgrader.Upgrade(w, r, nil)
			if errUpgrade != nil {
				t.Errorf("upgrade websocket: %v", errUpgrade)
				return
			}
			defer func() { _ = conn.Close() }()

			for {
				_, payload, errRead := conn.ReadMessage()
				if errRead != nil {
					return
				}
				n := turnCount.Add(1)
				if n == 1 {
					// First turn: non-stream Execute over WS (OpenAI chat format)
					_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"resp_ns_1","object":"response","status":"completed","model":"gpt-5","output":[{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"NonStream WS OK"}]}],"usage":{"input_tokens":8,"output_tokens":3,"total_tokens":11}}}`))
					if failSecondConnOnce.Swap(false) {
						// Close socket after turn 1 so turn 2 exercises send-retry / reconnect
						return
					}
					continue
				}
				// Expect OpenAI-Beta and model preserved
				model := ojson.GetBytesNoCopy(payload, "model").String()
				if model == "err-model" {
					_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"error","status":400,"error":{"type":"invalid_request_error","message":"bad ws request"}}`))
					continue
				}
				_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"resp_retry_2","object":"response","status":"completed","model":"gpt-5","output":[{"id":"msg_2","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Reconnected OK"}]}]}}`))
			}
		}))
		defer server.Close()

		cfg := &config.Config{}
		exec := NewOpenAIChatResponsesAutoExecutor("openai-chat-responses-extra", cfg)
		t.Cleanup(func() { exec.CloseExecutionSession(cliproxyauth.CloseAllExecutionSessionsID) })

		if exec.Identifier() != "openai-chat-responses-extra" {
			t.Fatalf("Identifier() = %q", exec.Identifier())
		}
		if !exec.UsesConfig(cfg) || exec.UsesConfig(&config.Config{}) {
			t.Fatal("UsesConfig() mismatch")
		}
		if !exec.SupportsApplyPatch() {
			t.Fatal("SupportsApplyPatch() = false, want true")
		}

		auth := &cliproxyauth.Auth{
			ID:       "auth-extra-1",
			Provider: "openai-chat-responses-extra",
			Attributes: map[string]string{
				"base_url":   server.URL + "/v1",
				"api_key":    "sk-extra",
				"websockets": "true",
			},
		}

		// HttpRequest, PrepareRequest, Refresh, CountTokens delegation
		httpReq, _ := http.NewRequest(http.MethodGet, server.URL+"/v1/models", nil)
		httpResp, errHTTP := exec.HttpRequest(context.Background(), auth, httpReq)
		if errHTTP != nil {
			t.Fatalf("HttpRequest error = %v", errHTTP)
		}
		_ = httpResp.Body.Close()

		if refreshed, errRefresh := exec.Refresh(context.Background(), auth); errRefresh != nil || refreshed != auth {
			t.Fatalf("Refresh() = (%v, %v), want (%v, nil)", refreshed, errRefresh, auth)
		}
		tokResp, errTok := exec.CountTokens(context.Background(), auth, cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","input":"hello"}`),
		}, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAIResponse})
		if errTok != nil || ojson.GetBytesNoCopy(tokResp.Payload, "response.usage.input_tokens").Int() <= 0 {
			t.Fatalf("CountTokens() = (%s, %v)", tokResp.Payload, errTok)
		}

		// RequiredUpstreamWebsocket with missing session does not mark upstream attempt
		reqCtx := cliproxyexecutor.WithUpstreamAttemptTracker(
			cliproxyexecutor.WithRequiredUpstreamWebsocket(
				cliproxyexecutor.WithDownstreamWebsocket(context.Background()),
			),
		)
		_, errMissing := exec.ExecuteStream(reqCtx, auth, cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","previous_response_id":"resp_0","input":"hi"}`),
		}, cliproxyexecutor.Options{
			SourceFormat: sdktranslator.FormatOpenAIResponse,
			Metadata:     map[string]any{cliproxyexecutor.ExecutionSessionMetadataKey: "missing-session"},
		})
		if !cliproxyexecutor.IsUpstreamWebsocketReplayRequired(errMissing) {
			t.Fatalf("expected UpstreamWebsocketReplayRequiredError, got %v", errMissing)
		}
		if cliproxyexecutor.UpstreamAttempted(reqCtx) {
			t.Fatal("missing session must not mark upstream attempt")
		}

		// Non-stream Execute over WS using FormatOpenAI
		sessionID := "ocr-extra-session"
		wsCtx := cliproxyexecutor.WithDownstreamWebsocket(context.Background())
		optsChat := cliproxyexecutor.Options{
			SourceFormat:   sdktranslator.FormatOpenAI,
			ResponseFormat: sdktranslator.FormatOpenAI,
			Metadata:       map[string]any{cliproxyexecutor.ExecutionSessionMetadataKey: sessionID},
		}
		nsResp, errNS := exec.Execute(wsCtx, auth, cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`),
		}, optsChat)
		if errNS != nil {
			t.Fatalf("Execute over WS error = %v", errNS)
		}
		if got := ojson.GetBytesNoCopy(nsResp.Payload, "choices.0.message.content").String(); got != "NonStream WS OK" {
			t.Fatalf("Execute over WS content = %q, want NonStream WS OK", got)
		}

		// Turn 2 after server closed socket between turns: reconnects cleanly (either via read loop invalidation or send retry)
		nsResp2, errNS2 := exec.Execute(wsCtx, auth, cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi again"}]}`),
		}, optsChat)
		if errNS2 != nil {
			t.Fatalf("Execute turn 2 over WS error = %v", errNS2)
		}
		if got := ojson.GetBytesNoCopy(nsResp2.Payload, "choices.0.message.content").String(); got != "Reconnected OK" {
			t.Fatalf("Execute turn 2 content = %q, want Reconnected OK", got)
		}

		// Upstream error event handling
		resErr, errStreamStart := exec.ExecuteStream(wsCtx, auth, cliproxyexecutor.Request{
			Model:   "err-model",
			Payload: []byte(`{"model":"err-model","input":"boom"}`),
		}, cliproxyexecutor.Options{
			SourceFormat:   sdktranslator.FormatOpenAIResponse,
			ResponseFormat: sdktranslator.FormatOpenAIResponse,
			Metadata:       map[string]any{cliproxyexecutor.ExecutionSessionMetadataKey: sessionID},
		})
		if errStreamStart != nil {
			t.Fatalf("ExecuteStream(err-model) start error = %v", errStreamStart)
		}
		var gotStreamErr error
		for ch := range resErr.Chunks {
			if ch.Err != nil {
				gotStreamErr = ch.Err
			}
		}
		if gotStreamErr == nil || !strings.Contains(gotStreamErr.Error(), "bad ws request") {
			t.Fatalf("expected upstream error chunk containing 'bad ws request', got %v", gotStreamErr)
		}
	})

	t.Run("non-stream Execute upstream error does not notify UpstreamDisconnectChan prematurely", func(t *testing.T) {
		var upgradeCount atomic.Int32
		var reqCount atomic.Int32

		upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			upgradeCount.Add(1)
			conn, errUpgrade := upgrader.Upgrade(w, r, nil)
			if errUpgrade != nil {
				t.Errorf("upgrade websocket: %v", errUpgrade)
				return
			}
			defer func() { _ = conn.Close() }()

			for {
				_, payload, errRead := conn.ReadMessage()
				if errRead != nil {
					return
				}
				n := reqCount.Add(1)
				model := ojson.GetBytesNoCopy(payload, "model").String()
				if model == "err-model" {
					_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"error","status":400,"error":{"type":"invalid_request_error","message":"bad ws request"}}`))
					continue
				}
				text := "Turn 1"
				if n > 1 {
					text = "Turn 3"
				}
				_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"resp_ok","object":"response","status":"completed","model":"gpt-5","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"`+text+`"}]}]}}`))
			}
		}))
		defer server.Close()

		sessionID := "ocr-ws-nonstream-err-no-disc"
		exec := NewOpenAIChatResponsesAutoExecutor("openai-chat-responses-ns-err", &config.Config{})
		t.Cleanup(func() { exec.CloseExecutionSession(sessionID) })

		auth := &cliproxyauth.Auth{
			ID:       "auth-ns-err",
			Provider: "openai-chat-responses-ns-err",
			Attributes: map[string]string{
				"base_url":   server.URL,
				"api_key":    "sk-ns-err",
				"websockets": "true",
			},
		}
		wsCtx := cliproxyexecutor.WithDownstreamWebsocket(context.Background())
		opts := cliproxyexecutor.Options{
			SourceFormat:   sdktranslator.FormatOpenAIResponse,
			ResponseFormat: sdktranslator.FormatOpenAIResponse,
			Metadata:       map[string]any{cliproxyexecutor.ExecutionSessionMetadataKey: sessionID},
		}

		if _, err1 := exec.Execute(wsCtx, auth, cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","input":"turn 1"}`),
		}, opts); err1 != nil {
			t.Fatalf("turn 1 Execute error = %v", err1)
		}

		discCh := exec.UpstreamDisconnectChan(sessionID)
		if discCh == nil {
			t.Fatal("expected non-nil UpstreamDisconnectChan")
		}

		_, err2 := exec.Execute(wsCtx, auth, cliproxyexecutor.Request{
			Model:   "err-model",
			Payload: []byte(`{"model":"err-model","input":"boom"}`),
		}, opts)
		if err2 == nil || !strings.Contains(err2.Error(), "bad ws request") {
			t.Fatalf("expected upstream error containing 'bad ws request', got %v", err2)
		}

		select {
		case errDisc, ok := <-discCh:
			t.Fatalf("UpstreamDisconnectChan fired prematurely on non-stream upstream error: ok=%v err=%v", ok, errDisc)
		default:
		}

		sess := exec.wsExec.getOrCreateSession(sessionID)
		sess.connMu.Lock()
		connAfterErr := sess.conn
		sess.connMu.Unlock()
		if connAfterErr != nil {
			t.Fatal("expected sess.conn to be invalidated after upstream error")
		}

		resp3, err3 := exec.Execute(wsCtx, auth, cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","input":"turn 3"}`),
		}, opts)
		if err3 != nil {
			t.Fatalf("turn 3 Execute after reconnect error = %v", err3)
		}
		if !strings.Contains(string(resp3.Payload), "Turn 3") {
			t.Fatalf("expected Turn 3 payload, got %s", resp3.Payload)
		}
		if got := upgradeCount.Load(); got != 2 {
			t.Fatalf("upgradeCount = %d, want 2 (reconnected after invalidation)", got)
		}
	})

	t.Run("ExecuteStream emits usage record via EnsurePublished when response.completed omits usage", func(t *testing.T) {
		const provider = "openai-chat-responses-ws-usage"
		const authID = "auth-ws-usage"

		capture := &ocrUsageCapture{provider: provider, authID: authID, records: make(chan usage.Record, 4)}
		usage.RegisterNamedPlugin(t.Name(), capture)
		t.Cleanup(func() { usage.RegisterNamedPlugin(t.Name(), ocrUsageNoop{}) })

		upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, errUpgrade := upgrader.Upgrade(w, r, nil)
			if errUpgrade != nil {
				t.Errorf("upgrade websocket: %v", errUpgrade)
				return
			}
			defer func() { _ = conn.Close() }()

			if _, _, errRead := conn.ReadMessage(); errRead != nil {
				return
			}
			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"resp_ws_no_usage","object":"response","status":"completed","model":"gpt-5","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}}`))
		}))
		defer server.Close()

		exec := NewOpenAIChatResponsesAutoExecutor(provider, &config.Config{})
		auth := &cliproxyauth.Auth{
			ID:       authID,
			Provider: provider,
			Attributes: map[string]string{
				"base_url":   server.URL,
				"api_key":    "sk-ws-usage",
				"websockets": "true",
			},
		}

		res, err := exec.ExecuteStream(cliproxyexecutor.WithDownstreamWebsocket(context.Background()), auth, cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","input":"hello"}`),
		}, cliproxyexecutor.Options{
			SourceFormat:   sdktranslator.FormatOpenAIResponse,
			ResponseFormat: sdktranslator.FormatOpenAIResponse,
			Stream:         true,
		})
		if err != nil {
			t.Fatalf("ExecuteStream() error = %v", err)
		}
		for ch := range res.Chunks {
			if ch.Err != nil {
				t.Fatalf("unexpected chunk error = %v", ch.Err)
			}
		}

		select {
		case record := <-capture.records:
			if record.Failed {
				t.Fatalf("expected non-failed usage record, got failed: %+v", record.Fail)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for EnsurePublished usage record when WS response.completed omitted usage")
		}
	})

	t.Run("apply_patch invalid tool arguments invalidate persistent upstream connection", func(t *testing.T) {
		var upgradeCount atomic.Int32
		var turnCount atomic.Int32

		upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			upgradeCount.Add(1)
			conn, errUpgrade := upgrader.Upgrade(w, r, nil)
			if errUpgrade != nil {
				t.Errorf("upgrade websocket: %v", errUpgrade)
				return
			}
			defer func() { _ = conn.Close() }()

			for {
				if _, _, errRead := conn.ReadMessage(); errRead != nil {
					return
				}
				n := turnCount.Add(1)
				if n == 2 {
					_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_bad","call_id":"call_bad","name":"apply_patch","arguments":""}}`))
					_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.function_call_arguments.done","item_id":"fc_bad","output_index":0,"arguments":"{\"input\":7}"}`))
					_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_bad","call_id":"call_bad","name":"apply_patch","arguments":"{\"input\":7}"}}`))
					continue
				}
				_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"resp_patch_ok","object":"response","status":"completed","model":"gpt-5","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}}`))
			}
		}))
		defer server.Close()

		sessionID := "ocr-ws-apply-patch-invalidate"
		exec := NewOpenAIChatResponsesAutoExecutor("openai-chat-responses-patch", &config.Config{})
		t.Cleanup(func() { exec.CloseExecutionSession(sessionID) })

		auth := &cliproxyauth.Auth{
			ID:       "auth-patch-ws",
			Provider: "openai-chat-responses-patch",
			Attributes: map[string]string{
				"base_url":   server.URL,
				"api_key":    "sk-patch",
				"websockets": "true",
			},
		}
		wsCtx := cliproxyexecutor.WithDownstreamWebsocket(context.Background())
		opts := cliproxyexecutor.Options{
			SourceFormat:   sdktranslator.FormatOpenAIResponse,
			ResponseFormat: sdktranslator.FormatOpenAIResponse,
			Stream:         true,
			Metadata:       map[string]any{cliproxyexecutor.ExecutionSessionMetadataKey: sessionID},
		}

		res1, err1 := exec.ExecuteStream(wsCtx, auth, cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","input":"turn 1"}`),
		}, opts)
		if err1 != nil {
			t.Fatalf("turn 1 ExecuteStream error = %v", err1)
		}
		for ch := range res1.Chunks {
			if ch.Err != nil {
				t.Fatalf("turn 1 chunk err = %v", ch.Err)
			}
		}

		discCh := exec.UpstreamDisconnectChan(sessionID)
		res2, err2 := exec.ExecuteStream(wsCtx, auth, cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","input":"patch","tools":[{"type":"custom","name":"apply_patch"}]}`),
		}, opts)
		if err2 != nil {
			t.Fatalf("turn 2 ExecuteStream start error = %v", err2)
		}
		var patchErr error
		for ch := range res2.Chunks {
			if ch.Err != nil {
				patchErr = ch.Err
			}
		}
		if patchErr == nil || !strings.Contains(patchErr.Error(), "Invalid apply_patch tool arguments") {
			t.Fatalf("expected apply_patch invalid arguments error, got %v", patchErr)
		}

		select {
		case errDisc, ok := <-discCh:
			t.Fatalf("UpstreamDisconnectChan fired unexpectedly on apply_patch invalidation: ok=%v err=%v", ok, errDisc)
		default:
		}

		sess := exec.wsExec.getOrCreateSession(sessionID)
		sess.connMu.Lock()
		connAfterPatchErr := sess.conn
		sess.connMu.Unlock()
		if connAfterPatchErr != nil {
			t.Fatal("expected sess.conn to be invalidated after apply_patch failure")
		}

		res3, err3 := exec.ExecuteStream(wsCtx, auth, cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","input":"turn 3"}`),
		}, opts)
		if err3 != nil {
			t.Fatalf("turn 3 ExecuteStream error = %v", err3)
		}
		for ch := range res3.Chunks {
			if ch.Err != nil {
				t.Fatalf("turn 3 chunk err = %v", ch.Err)
			}
		}
		if got := upgradeCount.Load(); got != 2 {
			t.Fatalf("upgradeCount = %d, want 2 (reconnected after apply_patch invalidation)", got)
		}
	})
}
