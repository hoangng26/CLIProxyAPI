package executor

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/google/uuid"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	_ "github.com/router-for-me/CLIProxyAPI/v8/internal/translator"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

func TestCommandCodeExecutorHeadersAndOverride(t *testing.T) {
	var gotPath string
	var gotAuth string
	var gotSessionID string
	var gotVersion string
	var gotEnv string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotSessionID = r.Header.Get("x-session-id")
		gotVersion = r.Header.Get("x-command-code-version")
		gotEnv = r.Header.Get("x-cli-environment")
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = io.WriteString(w, `{"type":"text-delta","text":"ok"}`+"\n"+`{"type":"finish","finishReason":"stop","totalUsage":{"promptTokens":1,"completionTokens":1}}`+"\n")
	}))
	defer srv.Close()

	exec := NewCommandCodeExecutor(&config.Config{})
	if exec.Identifier() != "commandcode" {
		t.Fatalf("Identifier() = %q, want %q", exec.Identifier(), "commandcode")
	}
	auth := &cliproxyauth.Auth{
		Attributes: map[string]string{
			"base_url":                 srv.URL,
			"api_key":                  "user_123",
			"header:x-cli-environment": "custom",
		},
	}
	req := cliproxyexecutor.Request{
		Model:   "anthropic/claude-sonnet-4",
		Payload: []byte(`{"model":"anthropic/claude-sonnet-4","messages":[{"role":"user","content":"hi"}]}`),
	}
	opts := cliproxyexecutor.Options{
		SourceFormat: sdktranslator.FormatOpenAI,
	}

	if _, err := exec.Execute(context.Background(), auth, req, opts); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if gotPath != "/alpha/generate" {
		t.Fatalf("path = %q, want /alpha/generate", gotPath)
	}
	if gotAuth != "Bearer user_123" {
		t.Fatalf("Authorization = %q, want %q", gotAuth, "Bearer user_123")
	}
	if gotSessionID == "" {
		t.Fatal("x-session-id is empty")
	}
	if _, err := uuid.Parse(gotSessionID); err != nil {
		t.Fatalf("x-session-id = %q is not a valid UUID: %v", gotSessionID, err)
	}
	if gotVersion != "1.96.1" {
		t.Fatalf("x-command-code-version = %q, want %q", gotVersion, "1.96.1")
	}
	if gotEnv != "custom" {
		t.Fatalf("x-cli-environment = %q, want %q", gotEnv, "custom")
	}

	// Also verify default headers when not overridden.
	reqDefault, err := http.NewRequest(http.MethodPost, srv.URL+"/alpha/generate", nil)
	if err != nil {
		t.Fatalf("NewRequest error = %v", err)
	}
	if err := exec.PrepareRequest(reqDefault, &cliproxyauth.Auth{Attributes: map[string]string{"api_key": "user_123"}}); err != nil {
		t.Fatalf("PrepareRequest error = %v", err)
	}
	if got := reqDefault.Header.Get("x-cli-environment"); got != "production" {
		t.Fatalf("default x-cli-environment = %q, want %q", got, "production")
	}
	if got := reqDefault.Header.Get("User-Agent"); got != "cli" {
		t.Fatalf("default User-Agent = %q, want %q", got, "cli")
	}
	if got := reqDefault.Header.Get("x-cli-surface"); got != "cli" {
		t.Fatalf("default x-cli-surface = %q, want %q", got, "cli")
	}
	if got := reqDefault.Header.Get("x-taste-learning"); got != "false" {
		t.Fatalf("default x-taste-learning = %q, want %q", got, "false")
	}
	if got := reqDefault.Header.Get("x-project-slug"); got == "" {
		t.Fatal("default x-project-slug is empty")
	}
}

func TestCommandCodeExecutorPayloadRulesAreFinalBarrier(t *testing.T) {
	var upstreamBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = io.WriteString(w, `{"type":"finish","finishReason":"stop"}`+"\n")
	}))
	defer srv.Close()

	cfg := &config.Config{
		Payload: config.PayloadConfig{
			Override: []config.PayloadRule{
				{
					Models: []config.PayloadModelRule{
						{Name: "anthropic/claude-sonnet-4", Protocol: "commandcode"},
					},
					Params: map[string]any{
						"params.temperature": 0.9,
						"params.stream":      false,
					},
				},
			},
		},
	}
	exec := NewCommandCodeExecutor(cfg)
	auth := &cliproxyauth.Auth{
		Attributes: map[string]string{
			"base_url": srv.URL,
			"api_key":  "user_123",
		},
	}
	req := cliproxyexecutor.Request{
		Model:   "anthropic/claude-sonnet-4",
		Payload: []byte(`{"model":"anthropic/claude-sonnet-4","temperature":0.2,"messages":[{"role":"user","content":"hi"}]}`),
	}
	opts := cliproxyexecutor.Options{
		SourceFormat: sdktranslator.FormatOpenAI,
	}
	if _, err := exec.Execute(context.Background(), auth, req, opts); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	temp := ojson.GetBytesNoCopy(upstreamBody, "params.temperature")
	if !temp.Exists() || temp.Float() != 0.9 {
		t.Fatalf("upstream params.temperature = %v (exists=%v), want 0.9; body=%s", temp.Raw, temp.Exists(), string(upstreamBody))
	}
	stream := ojson.GetBytesNoCopy(upstreamBody, "params.stream")
	if !stream.Exists() || stream.Bool() != false {
		t.Fatalf("upstream params.stream = %v (exists=%v), want false; body=%s", stream.Raw, stream.Exists(), string(upstreamBody))
	}
}

func TestCommandCodeExecutorStreamLargeLineAndDataPrefix(t *testing.T) {
	largeInput := fmt.Sprintf(`{"data":"%s"}`, strings.Repeat("a", 100*1024))
	toolLine := fmt.Sprintf(`{"type":"tool-call","toolCallId":"call_1","toolName":"big_tool","input":%s}`, largeInput)
	finishLine := `data: {"type":"finish","finishReason":"tool-calls","totalUsage":{"promptTokens":10,"completionTokens":20}}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = io.WriteString(w, toolLine+"\n"+finishLine+"\n")
	}))
	defer srv.Close()

	exec := NewCommandCodeExecutor(&config.Config{})
	auth := &cliproxyauth.Auth{
		Attributes: map[string]string{
			"base_url": srv.URL,
			"api_key":  "user_123",
		},
	}
	req := cliproxyexecutor.Request{
		Model:   "anthropic/claude-sonnet-4",
		Payload: []byte(`{"model":"anthropic/claude-sonnet-4","messages":[{"role":"user","content":"hi"}]}`),
	}
	opts := cliproxyexecutor.Options{
		SourceFormat: sdktranslator.FormatOpenAI,
		Stream:       true,
	}

	res, err := exec.ExecuteStream(context.Background(), auth, req, opts)
	if err != nil {
		t.Fatalf("ExecuteStream() error = %v", err)
	}

	var payloads [][]byte
	for chunk := range res.Chunks {
		if chunk.Err != nil {
			t.Fatalf("unexpected stream chunk err: %v", chunk.Err)
		}
		if len(chunk.Payload) > 0 {
			payloads = append(payloads, chunk.Payload)
		}
	}
	if len(payloads) == 0 {
		t.Fatal("expected stream chunks, got 0")
	}

	terminalCount := 0
	for _, p := range payloads {
		raw := strings.TrimSpace(string(p))
		raw = strings.TrimPrefix(raw, "data:")
		raw = strings.TrimSpace(raw)
		if raw == "" || raw == "[DONE]" {
			continue
		}
		fr := ojson.GetBytesNoCopy([]byte(raw), "choices.0.finish_reason")
		if fr.Exists() && fr.Type != ojson.Null && fr.String() != "" {
			terminalCount++
			if fr.String() != "tool_calls" {
				t.Fatalf("finish_reason = %q, want %q", fr.String(), "tool_calls")
			}
		}
	}
	if terminalCount != 1 {
		t.Fatalf("terminal finish_reason chunk count = %d, want 1", terminalCount)
	}
}

func TestCommandCodeExecutorStreamSyntheticFinishOnTruncatedEOF(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = io.WriteString(w, `{"type":"text-delta","text":"hi"}`+"\n")
	}))
	defer srv.Close()

	exec := NewCommandCodeExecutor(&config.Config{})
	auth := &cliproxyauth.Auth{
		Attributes: map[string]string{
			"base_url": srv.URL,
			"api_key":  "user_123",
		},
	}
	req := cliproxyexecutor.Request{
		Model:   "anthropic/claude-sonnet-4",
		Payload: []byte(`{"model":"anthropic/claude-sonnet-4","messages":[{"role":"user","content":"hi"}]}`),
	}
	opts := cliproxyexecutor.Options{
		SourceFormat: sdktranslator.FormatOpenAI,
		Stream:       true,
	}

	res, err := exec.ExecuteStream(context.Background(), auth, req, opts)
	if err != nil {
		t.Fatalf("ExecuteStream() error = %v", err)
	}

	sawStop := false
	for chunk := range res.Chunks {
		if chunk.Err != nil {
			t.Fatalf("unexpected chunk err: %v", chunk.Err)
		}
		raw := strings.TrimSpace(string(chunk.Payload))
		raw = strings.TrimPrefix(raw, "data:")
		raw = strings.TrimSpace(raw)
		if raw == "" || raw == "[DONE]" {
			continue
		}
		fr := ojson.GetBytesNoCopy([]byte(raw), "choices.0.finish_reason")
		if fr.Exists() && fr.String() == "stop" {
			sawStop = true
		}
	}
	if !sawStop {
		t.Fatal("expected synthesized terminal chunk with finish_reason: \"stop\"")
	}
}

func TestCommandCodeExecutorNonStreamFoldAndErrors(t *testing.T) {
	t.Run("folds NDJSON into chat.completion", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = io.WriteString(w, `{"type":"text-delta","text":"hello "}`+"\n"+`{"type":"text-delta","text":"world"}`+"\n"+`{"type":"finish","finishReason":"stop","totalUsage":{"promptTokens":5,"completionTokens":2}}`+"\n")
		}))
		defer srv.Close()

		exec := NewCommandCodeExecutor(&config.Config{})
		auth := &cliproxyauth.Auth{
			Attributes: map[string]string{
				"base_url": srv.URL,
				"api_key":  "user_123",
			},
		}
		req := cliproxyexecutor.Request{
			Model:   "anthropic/claude-sonnet-4",
			Payload: []byte(`{"model":"anthropic/claude-sonnet-4","messages":[{"role":"user","content":"hi"}]}`),
		}
		opts := cliproxyexecutor.Options{
			SourceFormat: sdktranslator.FormatOpenAI,
		}
		resp, err := exec.Execute(context.Background(), auth, req, opts)
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		obj := ojson.GetBytesNoCopy(resp.Payload, "object").String()
		if obj != "chat.completion" {
			t.Fatalf("object = %q, want chat.completion; payload=%s", obj, string(resp.Payload))
		}
		content := ojson.GetBytesNoCopy(resp.Payload, "choices.0.message.content").String()
		if content != "hello world" {
			t.Fatalf("content = %q, want %q", content, "hello world")
		}
	})

	t.Run("missing api_key returns 401", func(t *testing.T) {
		exec := NewCommandCodeExecutor(&config.Config{})
		auth := &cliproxyauth.Auth{Attributes: map[string]string{}}
		req := cliproxyexecutor.Request{
			Model:   "anthropic/claude-sonnet-4",
			Payload: []byte(`{"model":"anthropic/claude-sonnet-4","messages":[{"role":"user","content":"hi"}]}`),
		}
		_, err := exec.Execute(context.Background(), auth, req, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI})
		if err == nil {
			t.Fatal("expected error for missing api_key")
		}
		se, ok := err.(interface{ StatusCode() int })
		if !ok || se.StatusCode() != http.StatusUnauthorized {
			t.Fatalf("StatusCode() = %v (ok=%v), want 401", err, ok)
		}
	})

	t.Run("non-2xx upstream returns matching StatusCode", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":"rate limited"}`)
		}))
		defer srv.Close()

		exec := NewCommandCodeExecutor(&config.Config{})
		auth := &cliproxyauth.Auth{
			Attributes: map[string]string{
				"base_url": srv.URL,
				"api_key":  "user_123",
			},
		}
		req := cliproxyexecutor.Request{
			Model:   "anthropic/claude-sonnet-4",
			Payload: []byte(`{"model":"anthropic/claude-sonnet-4","messages":[{"role":"user","content":"hi"}]}`),
		}
		_, err := exec.Execute(context.Background(), auth, req, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI})
		if err == nil {
			t.Fatal("expected error for 429 upstream")
		}
		se, ok := err.(interface{ StatusCode() int })
		if !ok || se.StatusCode() != http.StatusTooManyRequests {
			t.Fatalf("StatusCode() = %v (ok=%v), want 429", err, ok)
		}
	})

	t.Run("CountTokens returns 501", func(t *testing.T) {
		exec := NewCommandCodeExecutor(&config.Config{})
		_, err := exec.CountTokens(context.Background(), nil, cliproxyexecutor.Request{}, cliproxyexecutor.Options{})
		if err == nil {
			t.Fatal("expected error from CountTokens")
		}
		se, ok := err.(interface{ StatusCode() int })
		if !ok || se.StatusCode() != http.StatusNotImplemented {
			t.Fatalf("StatusCode() = %v (ok=%v), want 501", err, ok)
		}
	})
}
