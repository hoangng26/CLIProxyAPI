package executor

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/constant"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	_ "github.com/router-for-me/CLIProxyAPI/v8/internal/translator"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

func TestOpenAIChatResponsesExecutor_AllFiveClientFormats_NonStreamAndStream(t *testing.T) {
	type capturedRequest struct {
		path string
		auth string
		body []byte
	}

	var mu sync.Mutex
	var captured []capturedRequest
	sseFallbackMode := false

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, errRead := io.ReadAll(r.Body)
		if errRead != nil {
			http.Error(w, errRead.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		captured = append(captured, capturedRequest{
			path: r.URL.Path,
			auth: r.Header.Get("Authorization"),
			body: bytes.Clone(rawBody),
		})
		useSSEFallback := sseFallbackMode
		mu.Unlock()

		streamReq := ojson.GetBytesNoCopy(rawBody, "stream").Bool()
		if streamReq || useSSEFallback {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			events := []string{
				`event: response.created`,
				`data: {"type":"response.created","response":{"id":"resp_stream_1","object":"response","status":"in_progress","model":"gpt-5"}}`,
				``,
				`event: response.output_item.added`,
				`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","status":"in_progress","content":[]}}`,
				``,
				`event: response.output_text.delta`,
				`data: {"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"Hello from responses"}`,
				``,
				`event: response.output_text.done`,
				`data: {"type":"response.output_text.done","item_id":"msg_1","output_index":0,"content_index":0,"text":"Hello from responses"}`,
				``,
				`event: response.output_item.done`,
				`data: {"type":"response.output_item.done","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Hello from responses"}]}}`,
				``,
				`event: response.completed`,
				`data: {"type":"response.completed","response":{"id":"resp_stream_1","object":"response","status":"completed","model":"gpt-5","output":[{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Hello from responses"}]}],"usage":{"input_tokens":12,"output_tokens":4,"total_tokens":16}}}`,
				``,
			}
			_, _ = io.WriteString(w, strings.Join(events, "\n"))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"id":"resp_json_1","object":"response","created_at":1700000000,"status":"completed","model":"gpt-5","output":[{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Hello JSON"}]}],"usage":{"input_tokens":10,"output_tokens":3,"total_tokens":13}}`)
	}))
	defer server.Close()

	cfg := &config.Config{
		OpenAIChatResponses: []config.OpenAIChatResponses{
			{
				Name:    "primary",
				BaseURL: server.URL,
				APIKeyEntries: []config.OpenAIChatResponsesAPIKey{
					{APIKey: "sk-resp-123"},
				},
			},
		},
	}
	auth := &cliproxyauth.Auth{
		ID:       "auth-resp-1",
		Provider: "openai-chat-responses-primary",
		Attributes: map[string]string{
			"source":         "config",
			"config_index":   "0",
			"responses_name": "primary",
			"provider_key":   "openai-chat-responses-primary",
			"base_url":       server.URL,
			"api_key":        "sk-resp-123",
		},
	}
	exec := NewOpenAIChatResponsesExecutor("openai-chat-responses-primary", cfg)

	cases := []struct {
		name              string
		format            sdktranslator.Format
		payload           []byte
		checkTempTopP     bool
		checkNonStreamOut func(t *testing.T, out []byte)
		checkStreamOut    func(t *testing.T, chunks [][]byte)
		checkTokensOut    func(t *testing.T, out []byte)
	}{
		{
			name:          "openai",
			format:        sdktranslator.FormatOpenAI,
			payload:       []byte(`{"model":"gpt-5","temperature":0.4,"top_p":0.85,"messages":[{"role":"user","content":"hello"}]}`),
			checkTempTopP: true,
			checkNonStreamOut: func(t *testing.T, out []byte) {
				if got := ojson.GetBytesNoCopy(out, "choices.0.message.content").String(); got != "Hello JSON" {
					t.Fatalf("openai content = %q, want %q; out=%s", got, "Hello JSON", out)
				}
			},
			checkStreamOut: func(t *testing.T, chunks [][]byte) {
				joined := string(bytes.Join(chunks, []byte("\n")))
				if !strings.Contains(joined, "Hello from responses") {
					t.Fatalf("openai stream missing expected delta: %s", joined)
				}
			},
			checkTokensOut: func(t *testing.T, out []byte) {
				if ojson.GetBytesNoCopy(out, "response.usage.input_tokens").Int() <= 0 {
					t.Fatalf("expected positive input_tokens, got %s", out)
				}
			},
		},
		{
			name:          "openai-response",
			format:        sdktranslator.FormatOpenAIResponse,
			payload:       []byte(`{"model":"gpt-5","temperature":0.4,"top_p":0.85,"user":"u-1","input":"hello"}`),
			checkTempTopP: true,
			checkNonStreamOut: func(t *testing.T, out []byte) {
				if got := ojson.GetBytesNoCopy(out, "id").String(); got != "resp_json_1" {
					t.Fatalf("responses id = %q, want %q; out=%s", got, "resp_json_1", out)
				}
				if !ojson.GetBytesNoCopy(out, "usage.input_tokens_details.cached_tokens").Exists() {
					t.Fatalf("expected EnsureResponsesUsageDetails on output: %s", out)
				}
			},
			checkStreamOut: func(t *testing.T, chunks [][]byte) {
				joined := string(bytes.Join(chunks, []byte("\n")))
				if !strings.Contains(joined, "response.completed") || !strings.Contains(joined, "input_tokens_details") {
					t.Fatalf("responses stream missing completed/usage details: %s", joined)
				}
			},
			checkTokensOut: func(t *testing.T, out []byte) {
				if ojson.GetBytesNoCopy(out, "response.usage.input_tokens").Int() <= 0 {
					t.Fatalf("expected positive input_tokens, got %s", out)
				}
			},
		},
		{
			name:          "claude",
			format:        sdktranslator.FormatClaude,
			payload:       []byte(`{"model":"gpt-5","max_tokens":128,"temperature":0.4,"top_p":0.85,"messages":[{"role":"user","content":"hello"}]}`),
			checkTempTopP: true,
			checkNonStreamOut: func(t *testing.T, out []byte) {
				if got := ojson.GetBytesNoCopy(out, "content.0.text").String(); got != "Hello JSON" {
					t.Fatalf("claude text = %q, want %q; out=%s", got, "Hello JSON", out)
				}
			},
			checkStreamOut: func(t *testing.T, chunks [][]byte) {
				joined := string(bytes.Join(chunks, []byte("\n")))
				if !strings.Contains(joined, "message_start") || !strings.Contains(joined, "Hello from responses") {
					t.Fatalf("claude stream missing expected events: %s", joined)
				}
			},
			checkTokensOut: func(t *testing.T, out []byte) {
				if ojson.GetBytesNoCopy(out, "input_tokens").Int() <= 0 {
					t.Fatalf("expected positive claude input_tokens, got %s", out)
				}
			},
		},
		{
			name:    "gemini",
			format:  sdktranslator.FormatGemini,
			payload: []byte(`{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`),
			checkNonStreamOut: func(t *testing.T, out []byte) {
				if got := ojson.GetBytesNoCopy(out, "candidates.0.content.parts.0.text").String(); got != "Hello JSON" {
					t.Fatalf("gemini text = %q, want %q; out=%s", got, "Hello JSON", out)
				}
			},
			checkStreamOut: func(t *testing.T, chunks [][]byte) {
				joined := string(bytes.Join(chunks, []byte("\n")))
				if !strings.Contains(joined, "Hello from responses") {
					t.Fatalf("gemini stream missing expected text: %s", joined)
				}
			},
			checkTokensOut: func(t *testing.T, out []byte) {
				if ojson.GetBytesNoCopy(out, "totalTokens").Int() <= 0 {
					t.Fatalf("expected positive gemini totalTokens, got %s", out)
				}
			},
		},
		{
			name:    "interactions",
			format:  sdktranslator.FormatInteractions,
			payload: []byte(`{"model":"gpt-5","input":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}`),
			checkNonStreamOut: func(t *testing.T, out []byte) {
				if got := ojson.GetBytesNoCopy(out, "object").String(); got != "interaction" {
					t.Fatalf("interactions object = %q, want %q; out=%s", got, "interaction", out)
				}
			},
			checkStreamOut: func(t *testing.T, chunks [][]byte) {
				joined := string(bytes.Join(chunks, []byte("\n")))
				if !strings.Contains(joined, "Hello from responses") {
					t.Fatalf("interactions stream missing expected text: %s", joined)
				}
			},
			checkTokensOut: func(t *testing.T, out []byte) {
				if ojson.GetBytesNoCopy(out, "response.usage.input_tokens").Int() <= 0 {
					t.Fatalf("expected positive input_tokens, got %s", out)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := cliproxyexecutor.Request{
				Model:   "gpt-5",
				Payload: tc.payload,
			}
			opts := cliproxyexecutor.Options{
				SourceFormat: tc.format,
			}

			// Non-stream JSON response
			mu.Lock()
			sseFallbackMode = false
			startIdx := len(captured)
			mu.Unlock()

			resp, errExec := exec.Execute(context.Background(), auth, req, opts)
			if errExec != nil {
				t.Fatalf("Execute() error = %v", errExec)
			}
			tc.checkNonStreamOut(t, resp.Payload)

			mu.Lock()
			reqCap := captured[startIdx]
			mu.Unlock()
			if reqCap.path != "/v1/responses" {
				t.Fatalf("path = %q, want /v1/responses", reqCap.path)
			}
			if reqCap.auth != "Bearer sk-resp-123" {
				t.Fatalf("Authorization = %q, want Bearer sk-resp-123", reqCap.auth)
			}
			if ojson.GetBytesNoCopy(reqCap.body, "stream").Bool() {
				t.Fatalf("non-stream request had stream=true: %s", reqCap.body)
			}
			if tc.checkTempTopP {
				if got := ojson.GetBytesNoCopy(reqCap.body, "temperature").Float(); got != 0.4 {
					t.Fatalf("temperature = %v, want 0.4; body=%s", got, reqCap.body)
				}
				if got := ojson.GetBytesNoCopy(reqCap.body, "top_p").Float(); got != 0.85 {
					t.Fatalf("top_p = %v, want 0.85; body=%s", got, reqCap.body)
				}
			}

			// Non-stream SSE fallback
			mu.Lock()
			sseFallbackMode = true
			mu.Unlock()
			respSSE, errSSE := exec.Execute(context.Background(), auth, req, opts)
			if errSSE != nil {
				t.Fatalf("Execute() SSE fallback error = %v", errSSE)
			}
			if len(respSSE.Payload) == 0 {
				t.Fatalf("Execute() SSE fallback returned empty payload")
			}

			// Streaming
			mu.Lock()
			sseFallbackMode = false
			mu.Unlock()
			streamOpts := opts
			streamOpts.Stream = true
			streamRes, errStream := exec.ExecuteStream(context.Background(), auth, req, streamOpts)
			if errStream != nil {
				t.Fatalf("ExecuteStream() error = %v", errStream)
			}
			var chunks [][]byte
			for ch := range streamRes.Chunks {
				if ch.Err != nil {
					t.Fatalf("stream chunk error = %v", ch.Err)
				}
				if len(ch.Payload) > 0 {
					chunks = append(chunks, ch.Payload)
				}
			}
			tc.checkStreamOut(t, chunks)

			// CountTokens
			tokResp, errTok := exec.CountTokens(context.Background(), auth, req, opts)
			if errTok != nil {
				t.Fatalf("CountTokens() error = %v", errTok)
			}
			tc.checkTokensOut(t, tokResp.Payload)
		})
	}
}

func TestOpenAIChatResponsesExecutor_PayloadFinalBarrier(t *testing.T) {
	var mu sync.Mutex
	var lastBody []byte

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ := io.ReadAll(r.Body)
		mu.Lock()
		lastBody = bytes.Clone(rawBody)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"resp_barrier","object":"response","status":"completed","model":"gpt-5-override","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}`)
	}))
	defer server.Close()

	cfg := &config.Config{
		OpenAIChatResponses: []config.OpenAIChatResponses{
			{
				Name:                  "primary",
				BaseURL:               server.URL + "/v1",
				SupportPromptCacheKey: true,
				APIKeyEntries: []config.OpenAIChatResponsesAPIKey{
					{APIKey: "sk-barrier"},
				},
			},
		},
		Payload: config.PayloadConfig{
			Default: []config.PayloadRule{
				{
					Models: []config.PayloadModelRule{{Name: "gpt-5*"}},
					Params: map[string]any{"temperature": 0.25},
				},
			},
			Override: []config.PayloadRule{
				{
					Models: []config.PayloadModelRule{{Name: "gpt-5*"}},
					Params: map[string]any{
						"model":            "gpt-5-override",
						"stream":           false,
						"reasoning.effort": "low",
					},
				},
			},
			Filter: []config.PayloadFilterRule{
				{
					Models: []config.PayloadModelRule{{Name: "gpt-5*"}},
					Params: []string{"prompt_cache_key"},
				},
			},
		},
	}

	auth := &cliproxyauth.Auth{
		ID:       "auth-barrier",
		Provider: "openai-chat-responses-primary",
		Attributes: map[string]string{
			"source":         "config",
			"config_index":   "0",
			"responses_name": "primary",
			"provider_key":   "openai-chat-responses-primary",
			"base_url":       server.URL + "/v1",
			"api_key":        "sk-barrier",
		},
	}

	exec := NewOpenAIChatResponsesExecutor("openai-chat-responses-primary", cfg)
	req := cliproxyexecutor.Request{
		Model:    "gpt-5(high)",
		Payload:  []byte(`{"model":"gpt-5(high)","prompt_cache_key":"caller-key","messages":[{"role":"user","content":"hello"}]}`),
		Metadata: map[string]any{cliproxyexecutor.ExecutionSessionMetadataKey: "sess-123"},
	}
	opts := cliproxyexecutor.Options{
		SourceFormat: sdktranslator.FormatOpenAI,
	}

	if _, err := exec.Execute(context.Background(), auth, req, opts); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	mu.Lock()
	body := bytes.Clone(lastBody)
	mu.Unlock()

	if got := ojson.GetBytesNoCopy(body, "model").String(); got != "gpt-5-override" {
		t.Fatalf("model = %q, want gpt-5-override; body=%s", got, body)
	}
	if ojson.GetBytesNoCopy(body, "stream").Bool() {
		t.Fatalf("stream = true, want false from override; body=%s", body)
	}
	if got := ojson.GetBytesNoCopy(body, "reasoning.effort").String(); got != "low" {
		t.Fatalf("reasoning.effort = %q, want low; body=%s", got, body)
	}
	if got := ojson.GetBytesNoCopy(body, "temperature").Float(); got != 0.25 {
		t.Fatalf("temperature = %v, want 0.25 from default; body=%s", got, body)
	}
	if ojson.GetBytesNoCopy(body, "prompt_cache_key").Exists() {
		t.Fatalf("prompt_cache_key should have been filtered by FinalizePayloadDoc; body=%s", body)
	}

	// Verify ExecuteStream also does not overwrite payload override on stream=false or model/reasoning/prompt_cache_key.
	streamOpts := opts
	streamOpts.Stream = true
	streamRes, errStream := exec.ExecuteStream(context.Background(), auth, req, streamOpts)
	if errStream != nil {
		t.Fatalf("ExecuteStream() error = %v", errStream)
	}
	// Upstream returned JSON (not SSE), drain channel cleanly (truncation expected or closed).
	for range streamRes.Chunks {
	}
	mu.Lock()
	streamBody := bytes.Clone(lastBody)
	mu.Unlock()
	if got := ojson.GetBytesNoCopy(streamBody, "model").String(); got != "gpt-5-override" {
		t.Fatalf("stream model = %q, want gpt-5-override; body=%s", got, streamBody)
	}
	if ojson.GetBytesNoCopy(streamBody, "stream").Bool() {
		t.Fatalf("stream override to false was overwritten; body=%s", streamBody)
	}
	if got := ojson.GetBytesNoCopy(streamBody, "reasoning.effort").String(); got != "low" {
		t.Fatalf("stream reasoning.effort = %q, want low; body=%s", got, streamBody)
	}
	if ojson.GetBytesNoCopy(streamBody, "prompt_cache_key").Exists() {
		t.Fatalf("stream prompt_cache_key should remain filtered; body=%s", streamBody)
	}
}

func TestOpenAIChatResponsesExecutor_HeadersAndErrors(t *testing.T) {
	t.Run("identifier and UsesConfig", func(t *testing.T) {
		cfg := &config.Config{}
		exec := NewOpenAIChatResponsesExecutor("openai-chat-responses-team", cfg)
		if got := exec.Identifier(); got != "openai-chat-responses-team" {
			t.Fatalf("Identifier() = %q, want openai-chat-responses-team", got)
		}
		if !exec.UsesConfig(cfg) {
			t.Fatalf("UsesConfig(cfg) = false, want true")
		}
		if exec.UsesConfig(&config.Config{}) {
			t.Fatalf("UsesConfig(other) = true, want false")
		}
		defaultExec := NewOpenAIChatResponsesExecutor("", nil)
		if got := defaultExec.Identifier(); got != constant.OpenAIChatResponses {
			t.Fatalf("default Identifier() = %q, want %q", got, constant.OpenAIChatResponses)
		}
	})

	t.Run("custom headers override defaults and keyless omits Authorization", func(t *testing.T) {
		var mu sync.Mutex
		var gotHeaders http.Header
		var gotPath string

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			gotHeaders = r.Header.Clone()
			gotPath = r.URL.Path
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"resp_hdr","object":"response","status":"completed","model":"gpt-5","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}`)
		}))
		defer server.Close()

		// 1. Keyless auth omits Authorization when unset, and applies custom headers.
		keylessAuth := &cliproxyauth.Auth{
			ID:       "auth-keyless",
			Provider: "openai-chat-responses-keyless",
			Attributes: map[string]string{
				"base_url":          server.URL + "/custom/v1/",
				"header:X-Custom":   "custom-val",
				"header:User-Agent": "custom-agent/1.0",
			},
		}
		exec := NewOpenAIChatResponsesExecutor("openai-chat-responses-keyless", &config.Config{})
		req := cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","input":"hi"}`),
		}
		if _, err := exec.Execute(context.Background(), keylessAuth, req, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAIResponse}); err != nil {
			t.Fatalf("Execute(keyless) error = %v", err)
		}

		mu.Lock()
		hdrs := gotHeaders
		path := gotPath
		mu.Unlock()

		if path != "/custom/v1/responses" {
			t.Fatalf("path = %q, want /custom/v1/responses", path)
		}
		if authHeader := hdrs.Get("Authorization"); authHeader != "" {
			t.Fatalf("keyless Authorization = %q, want empty", authHeader)
		}
		if got := hdrs.Get("X-Custom"); got != "custom-val" {
			t.Fatalf("X-Custom = %q, want custom-val", got)
		}
		if got := hdrs.Get("User-Agent"); got != "custom-agent/1.0" {
			t.Fatalf("User-Agent = %q, want custom-agent/1.0", got)
		}

		// 2. Custom Authorization header overrides Bearer api_key.
		overrideAuth := &cliproxyauth.Auth{
			ID:       "auth-override",
			Provider: "openai-chat-responses-override",
			Attributes: map[string]string{
				"base_url":             server.URL,
				"api_key":              "sk-default",
				"header:Authorization": "Custom token-xyz",
			},
		}
		if _, err := exec.Execute(context.Background(), overrideAuth, req, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAIResponse}); err != nil {
			t.Fatalf("Execute(override) error = %v", err)
		}
		mu.Lock()
		authOverride := gotHeaders.Get("Authorization")
		mu.Unlock()
		if authOverride != "Custom token-xyz" {
			t.Fatalf("Authorization = %q, want Custom token-xyz", authOverride)
		}
	})

	t.Run("non-2xx returns statusErr", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "12")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"rate limit exceeded","type":"rate_limit_error"}}`)
		}))
		defer server.Close()

		auth := &cliproxyauth.Auth{
			ID:       "auth-429",
			Provider: "openai-chat-responses-primary",
			Attributes: map[string]string{
				"base_url": server.URL,
				"api_key":  "sk-test",
			},
		}
		exec := NewOpenAIChatResponsesExecutor("openai-chat-responses-primary", &config.Config{})
		req := cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","input":"hi"}`),
		}

		_, errExec := exec.Execute(context.Background(), auth, req, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAIResponse})
		if errExec == nil {
			t.Fatalf("expected error on 429, got nil")
		}
		var sErr statusErr
		if !errors.As(errExec, &sErr) {
			t.Fatalf("expected statusErr, got %T: %v", errExec, errExec)
		}
		if sErr.StatusCode() != http.StatusTooManyRequests {
			t.Fatalf("StatusCode() = %d, want 429", sErr.StatusCode())
		}
		if sErr.RetryAfter() == nil || sErr.RetryAfter().Seconds() != 12 {
			t.Fatalf("RetryAfter() = %v, want 12s", sErr.RetryAfter())
		}

		_, errStream := exec.ExecuteStream(context.Background(), auth, req, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAIResponse, Stream: true})
		if errStream == nil {
			t.Fatalf("expected error on 429 stream, got nil")
		}
		var streamSErr statusErr
		if !errors.As(errStream, &streamSErr) || streamSErr.StatusCode() != http.StatusTooManyRequests {
			t.Fatalf("expected statusErr 429 from stream, got %T: %v", errStream, errStream)
		}
	})

	t.Run("PrepareRequest, HttpRequest, and Refresh", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if got := r.Header.Get("Authorization"); got != "Bearer sk-http" {
				t.Errorf("Authorization = %q, want Bearer sk-http", got)
			}
			if got := r.Header.Get("X-Test"); got != "1" {
				t.Errorf("X-Test = %q, want 1", got)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{}`)
		}))
		defer server.Close()

		auth := &cliproxyauth.Auth{
			ID:       "auth-http",
			Provider: "openai-chat-responses-primary",
			Attributes: map[string]string{
				"base_url":      server.URL,
				"api_key":       "sk-http",
				"header:X-Test": "1",
			},
		}
		exec := NewOpenAIChatResponsesExecutor("openai-chat-responses-primary", &config.Config{})
		httpReq, errNew := http.NewRequest(http.MethodGet, server.URL+"/v1/models", nil)
		if errNew != nil {
			t.Fatalf("http.NewRequest error = %v", errNew)
		}
		resp, errDo := exec.HttpRequest(context.Background(), auth, httpReq)
		if errDo != nil {
			t.Fatalf("HttpRequest error = %v", errDo)
		}
		_ = resp.Body.Close()

		refreshed, errRefresh := exec.Refresh(context.Background(), auth)
		if errRefresh != nil || refreshed != auth {
			t.Fatalf("Refresh() = (%v, %v), want (%v, nil)", refreshed, errRefresh, auth)
		}
	})
}

func TestOpenAIChatResponsesExecutor_PromptCacheKeyCompatAndStreamErrors(t *testing.T) {
	t.Run("support_prompt_cache_key config and attribute fallback", func(t *testing.T) {
		var mu sync.Mutex
		var bodies [][]byte

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawBody, _ := io.ReadAll(r.Body)
			mu.Lock()
			bodies = append(bodies, bytes.Clone(rawBody))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"resp_cache","object":"response","status":"completed","model":"gpt-5","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}`)
		}))
		defer server.Close()

		cfgEnabled := &config.Config{
			OpenAIChatResponses: []config.OpenAIChatResponses{
				{
					Name:                  "cached",
					BaseURL:               server.URL,
					SupportPromptCacheKey: true,
					APIKeyEntries:         []config.OpenAIChatResponsesAPIKey{{APIKey: "sk-cache"}},
				},
			},
		}
		authEnabled := &cliproxyauth.Auth{
			ID:       "auth-cache-cfg",
			Provider: "openai-chat-responses-cached",
			Attributes: map[string]string{
				"source":         "config",
				"config_index":   "0",
				"responses_name": "cached",
				"base_url":       server.URL,
				"api_key":        "sk-cache",
			},
		}
		execEnabled := NewOpenAIChatResponsesExecutor("openai-chat-responses-cached", cfgEnabled)
		req := cliproxyexecutor.Request{
			Model:    "gpt-5",
			Payload:  []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hello"}]}`),
			Metadata: map[string]any{cliproxyexecutor.ExecutionSessionMetadataKey: "sess-cache-1"},
		}
		if _, err := execEnabled.Execute(context.Background(), authEnabled, req, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI}); err != nil {
			t.Fatalf("Execute(cfgEnabled) error = %v", err)
		}

		// Attribute fallback when cfg has no matching group
		authAttrFallback := &cliproxyauth.Auth{
			ID:       "auth-cache-attr",
			Provider: "openai-chat-responses-attr",
			Attributes: map[string]string{
				"base_url":                 server.URL,
				"api_key":                  "sk-attr",
				"support_prompt_cache_key": "true",
			},
		}
		execAttr := NewOpenAIChatResponsesExecutor("openai-chat-responses-attr", &config.Config{})
		if _, err := execAttr.Execute(context.Background(), authAttrFallback, req, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI}); err != nil {
			t.Fatalf("Execute(attrFallback) error = %v", err)
		}

		// Disabled when neither config nor attr enables it
		authDisabled := &cliproxyauth.Auth{
			ID:       "auth-cache-off",
			Provider: "openai-chat-responses-off",
			Attributes: map[string]string{
				"base_url": server.URL,
				"api_key":  "sk-off",
			},
		}
		if _, err := execAttr.Execute(context.Background(), authDisabled, req, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI}); err != nil {
			t.Fatalf("Execute(disabled) error = %v", err)
		}

		mu.Lock()
		defer mu.Unlock()
		if len(bodies) != 3 {
			t.Fatalf("captured bodies = %d, want 3", len(bodies))
		}
		if key := ojson.GetBytesNoCopy(bodies[0], "prompt_cache_key").String(); key == "" {
			t.Fatalf("expected prompt_cache_key from config, got empty: %s", bodies[0])
		}
		if key := ojson.GetBytesNoCopy(bodies[1], "prompt_cache_key").String(); key == "" {
			t.Fatalf("expected prompt_cache_key from attribute fallback, got empty: %s", bodies[1])
		}
		if ojson.GetBytesNoCopy(bodies[2], "prompt_cache_key").Exists() {
			t.Fatalf("expected no prompt_cache_key when disabled, got %s", bodies[2])
		}
	})

	t.Run("claude isCompat preserves empty-signature thinking blocks", func(t *testing.T) {
		var mu sync.Mutex
		var capturedBody []byte

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawBody, _ := io.ReadAll(r.Body)
			mu.Lock()
			capturedBody = bytes.Clone(rawBody)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"resp_compat","object":"response","status":"completed","model":"gpt-5","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}]}`)
		}))
		defer server.Close()

		auth := &cliproxyauth.Auth{
			ID:       "auth-compat",
			Provider: "openai-chat-responses-compat",
			Attributes: map[string]string{
				"base_url": server.URL,
				"api_key":  "sk-compat",
			},
		}
		exec := NewOpenAIChatResponsesExecutor("openai-chat-responses-compat", &config.Config{})
		req := cliproxyexecutor.Request{
			Model: "gpt-5",
			Payload: []byte(`{
				"model":"gpt-5",
				"max_tokens":128,
				"messages":[
					{"role":"user","content":"hi"},
					{"role":"assistant","content":[{"type":"thinking","thinking":"internal plan","signature":""},{"type":"text","text":"step 1"}]},
					{"role":"user","content":"continue"}
				]
			}`),
			Metadata: map[string]any{
				"cliproxy.resolved_api_key_model_info": &registry.ModelInfo{ID: "gpt-5", IsCompat: true},
			},
		}
		if _, err := exec.Execute(context.Background(), auth, req, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatClaude}); err != nil {
			t.Fatalf("Execute(claude isCompat) error = %v", err)
		}

		mu.Lock()
		body := bytes.Clone(capturedBody)
		mu.Unlock()
		foundReasoning := false
		for _, item := range ojson.GetBytesNoCopy(body, "input").Array() {
			if item.Get("type").String() == "reasoning" {
				foundReasoning = true
				break
			}
		}
		if !foundReasoning {
			t.Fatalf("expected reasoning item preserved under isCompat, got body=%s", body)
		}
	})

	t.Run("incomplete and truncated streams propagate status and error", func(t *testing.T) {
		mode := "incomplete"
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if mode == "incomplete" {
				_, _ = io.WriteString(w, "data: {\"type\":\"response.incomplete\",\"response\":{\"id\":\"resp_inc\",\"object\":\"response\",\"status\":\"incomplete\",\"incomplete_details\":{\"reason\":\"max_output_tokens\"},\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"partial\"}]}]}}\n\n")
				return
			}
			_, _ = io.WriteString(w, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_trunc\",\"object\":\"response\",\"status\":\"in_progress\"}}\n\n")
		}))
		defer server.Close()

		auth := &cliproxyauth.Auth{
			ID:       "auth-stream-edge",
			Provider: "openai-chat-responses-edge",
			Attributes: map[string]string{
				"base_url": server.URL,
				"api_key":  "sk-edge",
			},
		}
		exec := NewOpenAIChatResponsesExecutor("openai-chat-responses-edge", &config.Config{})
		req := cliproxyexecutor.Request{
			Model:   "gpt-5",
			Payload: []byte(`{"model":"gpt-5","input":"hi"}`),
		}
		opts := cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAIResponse, Stream: true}

		resInc, errInc := exec.ExecuteStream(context.Background(), auth, req, opts)
		if errInc != nil {
			t.Fatalf("ExecuteStream(incomplete) error = %v", errInc)
		}
		sawIncomplete := false
		for ch := range resInc.Chunks {
			if ch.Err != nil {
				t.Fatalf("unexpected chunk err on incomplete: %v", ch.Err)
			}
			if ch.Incomplete {
				sawIncomplete = true
			}
		}
		if !sawIncomplete {
			t.Fatalf("expected Incomplete=true chunk for response.incomplete")
		}

		mode = "truncated"
		resTrunc, errTrunc := exec.ExecuteStream(context.Background(), auth, req, opts)
		if errTrunc != nil {
			t.Fatalf("ExecuteStream(truncated) error = %v", errTrunc)
		}
		var sawTruncErr error
		for ch := range resTrunc.Chunks {
			if ch.Err != nil {
				sawTruncErr = ch.Err
			}
		}
		var sErr statusErr
		if !errors.As(sawTruncErr, &sErr) || !sErr.IsStreamTruncated() {
			t.Fatalf("expected streamTruncated statusErr, got %v", sawTruncErr)
		}
	})
}

type ocrUsageCapture struct {
	provider string
	authID   string
	records  chan usage.Record
}

func (c *ocrUsageCapture) HandleUsage(_ context.Context, record usage.Record) {
	if c == nil || record.Provider != c.provider || record.AuthID != c.authID {
		return
	}
	select {
	case c.records <- record:
	default:
	}
}

type ocrUsageNoop struct{}

func (ocrUsageNoop) HandleUsage(context.Context, usage.Record) {}

func TestOpenAIChatResponsesExecutor_StreamPublishesUsageWhenOmitted(t *testing.T) {
	const provider = "openai-chat-responses-usage-http"
	const authID = "auth-usage-http"

	capture := &ocrUsageCapture{provider: provider, authID: authID, records: make(chan usage.Record, 4)}
	usage.RegisterNamedPlugin(t.Name(), capture)
	t.Cleanup(func() { usage.RegisterNamedPlugin(t.Name(), ocrUsageNoop{}) })

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_no_usage\",\"object\":\"response\",\"status\":\"completed\",\"model\":\"gpt-5\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"ok\"}]}]}}\n\n")
	}))
	defer server.Close()

	exec := NewOpenAIChatResponsesExecutor(provider, &config.Config{})
	auth := &cliproxyauth.Auth{
		ID:       authID,
		Provider: provider,
		Attributes: map[string]string{
			"base_url": server.URL,
			"api_key":  "sk-usage-http",
		},
	}

	res, err := exec.ExecuteStream(context.Background(), auth, cliproxyexecutor.Request{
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
		t.Fatal("timed out waiting for EnsurePublished usage record when upstream omitted usage")
	}
}

func TestOpenAIChatResponsesExecutor_PromotesDiscoveredClaudeDeferredToolsToTopLevel(t *testing.T) {
	claudePayload := []byte(`{
		"model": "gpt-5",
		"max_tokens": 256,
		"tools": [
			{
				"name": "ToolSearch",
				"description": "Search deferred tools",
				"input_schema": {"type": "object", "properties": {"query": {"type": "string"}}, "required": ["query"]}
			},
			{
				"name": "mcp__tablepro__list_connections",
				"description": "List TablePro connections",
				"defer_loading": true,
				"input_schema": {"type": "object", "properties": {}}
			},
			{
				"name": "mcp__tablepro__unused_tool",
				"description": "Unused deferred tool",
				"defer_loading": true,
				"input_schema": {"type": "object", "properties": {}}
			}
		],
		"messages": [
			{"role": "user", "content": "List TablePro connections"},
			{
				"role": "assistant",
				"content": [
					{"type": "tool_use", "id": "call_ts_1", "name": "ToolSearch", "input": {"query": "select:mcp__tablepro__list_connections"}}
				]
			},
			{
				"role": "user",
				"content": [
					{
						"type": "tool_result",
						"tool_use_id": "call_ts_1",
						"content": [{"type": "tool_reference", "tool_name": "mcp__tablepro__list_connections"}]
					}
				]
			}
		]
	}`)

	var capturedBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, errRead := io.ReadAll(r.Body)
		if errRead != nil {
			http.Error(w, errRead.Error(), http.StatusBadRequest)
			return
		}
		capturedBody = rawBody
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"resp_tools","object":"response","status":"completed","model":"gpt-5","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}`)
	}))
	defer server.Close()

	exec := NewOpenAIChatResponsesExecutor("openai-chat-responses-tools", &config.Config{})
	auth := &cliproxyauth.Auth{
		ID:       "auth-tools",
		Provider: "openai-chat-responses-tools",
		Attributes: map[string]string{
			"base_url": server.URL,
			"api_key":  "sk-tools",
		},
	}

	_, err := exec.Execute(context.Background(), auth, cliproxyexecutor.Request{
		Model:   "gpt-5",
		Payload: claudePayload,
	}, cliproxyexecutor.Options{
		SourceFormat:   sdktranslator.FormatClaude,
		ResponseFormat: sdktranslator.FormatClaude,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	assertPromotedBody := func(label string, body []byte) {
		t.Helper()
		ojson.GetBytes(body, "input").ForEach(func(_, item ojson.Result) bool {
			if item.Get("type").String() == "additional_tools" {
				t.Fatalf("%s: unexpected additional_tools item left in input[]: %s", label, string(body))
			}
			return true
		})

		toolNames := make(map[string]ojson.Result)
		ojson.GetBytes(body, "tools").ForEach(func(_, tool ojson.Result) bool {
			toolNames[tool.Get("name").String()] = tool
			return true
		})
		if _, ok := toolNames["ToolSearch"]; !ok {
			t.Fatalf("%s: missing ToolSearch in top-level tools[]: %s", label, string(body))
		}
		discovered, ok := toolNames["mcp__tablepro__list_connections"]
		if !ok {
			t.Fatalf("%s: discovered tool mcp__tablepro__list_connections was not promoted to top-level tools[]: %s", label, string(body))
		}
		if discovered.Get("defer_loading").Exists() {
			t.Fatalf("%s: promoted tool must not retain defer_loading: %s", label, discovered.Raw)
		}
		if _, ok := toolNames["mcp__tablepro__unused_tool"]; ok {
			t.Fatalf("%s: unreferenced deferred tool should remain withheld from tools[]: %s", label, string(body))
		}
	}

	assertPromotedBody("http", capturedBody)

	wsExec := NewOpenAIChatResponsesWebsocketsExecutor("openai-chat-responses-tools", &config.Config{})
	wsPrepared, errWS := wsExec.prepareWebsocketRequestDoc(context.Background(), auth, cliproxyexecutor.Request{
		Model:   "gpt-5",
		Payload: claudePayload,
	}, cliproxyexecutor.Options{
		SourceFormat:   sdktranslator.FormatClaude,
		ResponseFormat: sdktranslator.FormatClaude,
		Stream:         true,
	})
	if errWS != nil {
		t.Fatalf("prepareWebsocketRequestDoc() error = %v", errWS)
	}
	assertPromotedBody("websocket", wsPrepared.body)

	// Verify Responses passthrough also promotes additional_tools with top-level tools winning on duplicates.
	passthroughPrepared, errPT := exec.prepareRequestDoc(context.Background(), auth, cliproxyexecutor.Request{
		Model: "gpt-5",
		Payload: []byte(`{
			"model": "gpt-5",
			"tools": [{"type": "function", "name": "lookup", "description": "top-level"}],
			"input": [
				{"type": "additional_tools", "role": "developer", "tools": [
					{"type": "function", "name": "lookup", "description": "duplicate"},
					{"type": "function", "name": "extra_tool", "description": "promoted"}
				]},
				{"type": "message", "role": "user", "content": "hi"}
			]
		}`),
	}, cliproxyexecutor.Options{
		SourceFormat:   sdktranslator.FormatOpenAIResponse,
		ResponseFormat: sdktranslator.FormatOpenAIResponse,
	}, false)
	if errPT != nil {
		t.Fatalf("prepareRequestDoc(passthrough) error = %v", errPT)
	}
	if ojson.GetBytes(passthroughPrepared.body, `input.#(type=="additional_tools")`).Exists() {
		t.Fatalf("passthrough: unexpected additional_tools left in input: %s", string(passthroughPrepared.body))
	}
	if desc := ojson.GetBytes(passthroughPrepared.body, `tools.#(name=="lookup").description`).String(); desc != "top-level" {
		t.Fatalf("passthrough: lookup description = %q, want top-level", desc)
	}
	if count := len(ojson.GetBytes(passthroughPrepared.body, `tools.#(name=="lookup")#`).Array()); count != 1 {
		t.Fatalf("passthrough: lookup count = %d, want 1", count)
	}
	if !ojson.GetBytes(passthroughPrepared.body, `tools.#(name=="extra_tool")`).Exists() {
		t.Fatalf("passthrough: missing promoted extra_tool: %s", string(passthroughPrepared.body))
	}
}
