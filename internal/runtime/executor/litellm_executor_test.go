package executor

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

func TestLiteLLMExecutor_RequestToFormat(t *testing.T) {
	e := NewLiteLLMExecutor("litellm-primary", &config.Config{})
	for _, tc := range []struct {
		src  sdktranslator.Format
		want sdktranslator.Format
	}{
		{src: sdktranslator.FormatOpenAI, want: sdktranslator.FormatOpenAI},
		{src: sdktranslator.FormatOpenAIResponse, want: sdktranslator.FormatOpenAIResponse},
		{src: sdktranslator.FormatClaude, want: sdktranslator.FormatClaude},
		{src: sdktranslator.FormatGemini, want: ""},
		{src: sdktranslator.FormatInteractions, want: ""},
	} {
		if got := e.RequestToFormat(cliproxyexecutor.Request{}, cliproxyexecutor.Options{SourceFormat: tc.src}); got != tc.want {
			t.Fatalf("RequestToFormat(%q) = %q, want %q", tc.src, got, tc.want)
		}
	}
}

func TestLiteLLMExecutor_ExecuteAndStreamAllProtocols(t *testing.T) {
	var seenPaths []string
	var seenAuth []string
	var seenModels []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPaths = append(seenPaths, r.URL.Path)
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		bodyBytes, _ := io.ReadAll(r.Body)
		seenModels = append(seenModels, ojson.GetBytes(bodyBytes, "model").String())

		switch r.URL.Path {
		case "/v1/chat/completions":
			if ojson.GetBytes(bodyBytes, "stream").Bool() {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte("data: {\"id\":\"1\",\"model\":\"openai/gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"))
				_, _ = w.Write([]byte("data: {\"id\":\"1\",\"model\":\"openai/gpt-4o\",\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2,\"total_tokens\":5}}\n\n"))
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"1","model":"openai/gpt-4o","choices":[{"message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`))
		case "/v1/responses":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"resp_1","model":"openai/gpt-4o","usage":{"input_tokens":4,"output_tokens":3,"total_tokens":7}}`))
		case "/v1/messages":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"msg_1","model":"anthropic/claude-sonnet-4","usage":{"input_tokens":5,"output_tokens":4}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := &config.Config{
		LiteLLM: []config.LiteLLMProvider{
			{
				Name:    "primary",
				BaseURL: srv.URL + "/v1",
				Models: []config.OpenAICompatibilityModel{
					{Name: "openai/gpt-4o", Alias: "litellm-gpt-4o", ForceMapping: true},
					{Name: "anthropic/claude-sonnet-4", Alias: "litellm-claude"},
				},
			},
		},
	}
	e := NewLiteLLMExecutor("litellm-primary", cfg)
	keyedAuth := &cliproxyauth.Auth{
		Provider: "litellm-primary",
		Attributes: map[string]string{
			"base_url":    srv.URL + "/v1",
			"api_key":     "sk-litellm",
			"compat_name": "primary",
		},
	}

	// OpenAI non-stream with force-mapping
	resp, err := e.Execute(context.Background(), keyedAuth, cliproxyexecutor.Request{
		Model:   "litellm-gpt-4o",
		Payload: []byte(`{"model":"litellm-gpt-4o","messages":[{"role":"user","content":"hi"}]}`),
	}, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI})
	if err != nil {
		t.Fatalf("Execute(OpenAI) error = %v", err)
	}
	if got := ojson.GetBytes(resp.Payload, "model").String(); got != "litellm-gpt-4o" {
		t.Fatalf("force-mapping model = %q, want %q", got, "litellm-gpt-4o")
	}

	// OpenAI stream with keyless auth
	keylessAuth := &cliproxyauth.Auth{
		Provider: "litellm-primary",
		Attributes: map[string]string{
			"base_url":    srv.URL,
			"compat_name": "primary",
		},
	}
	streamRes, errStream := e.ExecuteStream(context.Background(), keylessAuth, cliproxyexecutor.Request{
		Model:   "litellm-gpt-4o",
		Payload: []byte(`{"model":"litellm-gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`),
	}, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI})
	if errStream != nil {
		t.Fatalf("ExecuteStream(OpenAI) error = %v", errStream)
	}
	var chunks []string
	for ch := range streamRes.Chunks {
		if ch.Err != nil {
			t.Fatalf("stream chunk err = %v", ch.Err)
		}
		chunks = append(chunks, string(ch.Payload))
	}
	joined := strings.Join(chunks, "\n")
	if strings.Contains(joined, "data: ") || strings.Contains(joined, "[DONE]") {
		t.Fatalf("OpenAI stream chunks must be raw JSON without SSE data:/DONE framing, got %v", chunks)
	}
	if !strings.Contains(joined, `"model":"litellm-gpt-4o"`) {
		t.Fatalf("expected force-mapping in stream chunks, got %v", chunks)
	}

	// OpenAI Responses & Claude Messages non-stream
	if _, err := e.Execute(context.Background(), keyedAuth, cliproxyexecutor.Request{
		Model:   "litellm-gpt-4o",
		Payload: []byte(`{"model":"litellm-gpt-4o","input":"hi"}`),
	}, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAIResponse}); err != nil {
		t.Fatalf("Execute(OpenAIResponse) error = %v", err)
	}
	if _, err := e.Execute(context.Background(), keyedAuth, cliproxyexecutor.Request{
		Model:   "litellm-claude",
		Payload: []byte(`{"model":"litellm-claude","messages":[{"role":"user","content":"hi"}]}`),
	}, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatClaude}); err != nil {
		t.Fatalf("Execute(Claude) error = %v", err)
	}

	if len(seenPaths) != 4 || seenPaths[0] != "/v1/chat/completions" || seenPaths[2] != "/v1/responses" || seenPaths[3] != "/v1/messages" {
		t.Fatalf("unexpected paths: %v", seenPaths)
	}
	if seenAuth[0] != "Bearer sk-litellm" || seenAuth[1] != "" {
		t.Fatalf("unexpected auth headers: %v", seenAuth)
	}
	if seenModels[0] != "openai/gpt-4o" || seenModels[3] != "anthropic/claude-sonnet-4" {
		t.Fatalf("unexpected upstream models: %v", seenModels)
	}
}

func TestLiteLLMExecutor_PayloadBarrierAndErrors(t *testing.T) {
	var capturedBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate limited"}`))
	}))
	defer srv.Close()

	cfg := &config.Config{
		LiteLLM: []config.LiteLLMProvider{
			{
				Name:    "primary",
				BaseURL: srv.URL,
				Models: []config.OpenAICompatibilityModel{
					{
						Name:     "openai/gpt-4o",
						Alias:    "litellm-gpt-4o",
						Thinking: &registry.ThinkingSupport{Levels: []string{"low", "medium", "high"}},
					},
				},
			},
		},
		Payload: config.PayloadConfig{
			Override: []config.PayloadRule{
				{
					Models: []config.PayloadModelRule{{Name: "litellm-gpt-4o", Protocol: "openai"}},
					Params: map[string]any{"model": "forced-by-payload-rule"},
				},
			},
		},
	}
	e := NewLiteLLMExecutor("litellm-primary", cfg)
	auth := &cliproxyauth.Auth{
		Provider: "litellm-primary",
		Attributes: map[string]string{
			"base_url":    srv.URL,
			"api_key":     "sk-1",
			"compat_name": "primary",
		},
	}

	_, err := e.Execute(context.Background(), auth, cliproxyexecutor.Request{
		Model:   "litellm-gpt-4o",
		Payload: []byte(`{"model":"litellm-gpt-4o","messages":[{"role":"user","content":"hi"}]}`),
	}, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI})
	var sErr statusErr
	if !errors.As(err, &sErr) || sErr.code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 statusErr, got %v", err)
	}
	if got := ojson.GetBytes(capturedBody, "model").String(); got != "forced-by-payload-rule" {
		t.Fatalf("payload barrier model = %q, want %q", got, "forced-by-payload-rule")
	}

	// CountTokens unsupported format returns 501 statusErr
	_, errCount := e.CountTokens(context.Background(), auth, cliproxyexecutor.Request{
		Model:   "litellm-claude",
		Payload: []byte(`{"model":"litellm-claude"}`),
	}, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatClaude})
	if !errors.As(errCount, &sErr) || sErr.code != http.StatusNotImplemented {
		t.Fatalf("expected 501 statusErr for CountTokens(Claude), got %v", errCount)
	}
}

func TestLiteLLMExecutor_PrefixThinkingAndClaudeSSE(t *testing.T) {
	var seenModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seenModel = ojson.GetBytes(b, "model").String()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: message_start\n"))
		_, _ = w.Write([]byte("data: {\"type\":\"message_start\",\"message\":{\"id\":\"m1\",\"model\":\"anthropic/claude-sonnet-4\"}}\n\n"))
		_, _ = w.Write([]byte("event: message_stop\n"))
		_, _ = w.Write([]byte("data: {\"type\":\"message_stop\"}\n\n"))
	}))
	defer srv.Close()

	cfg := &config.Config{
		LiteLLM: []config.LiteLLMProvider{
			{
				Name:    "primary",
				Prefix:  "lt",
				BaseURL: srv.URL,
				Models: []config.OpenAICompatibilityModel{
					{Name: "anthropic/claude-sonnet-4", Alias: "claude-sonnet", ForceMapping: true},
				},
			},
		},
	}
	e := NewLiteLLMExecutor("litellm-primary", cfg)
	auth := &cliproxyauth.Auth{
		Provider: "litellm-primary",
		Prefix:   "lt",
		Attributes: map[string]string{
			"base_url":     srv.URL,
			"compat_name":  "primary",
			"config_index": "0",
		},
	}

	res, err := e.ExecuteStream(context.Background(), auth, cliproxyexecutor.Request{
		Model:   "lt/claude-sonnet(high)",
		Payload: []byte(`{"model":"lt/claude-sonnet(high)","stream":true,"messages":[{"role":"user","content":"hi"}]}`),
	}, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatClaude})
	if err != nil {
		t.Fatalf("ExecuteStream(Claude) error = %v", err)
	}
	var raw strings.Builder
	for ch := range res.Chunks {
		if ch.Err != nil {
			t.Fatalf("chunk err = %v", ch.Err)
		}
		raw.Write(ch.Payload)
	}
	if seenModel != "anthropic/claude-sonnet-4" {
		t.Fatalf("upstream model = %q, want %q", seenModel, "anthropic/claude-sonnet-4")
	}
	streamText := raw.String()
	if !strings.Contains(streamText, "event: message_start\ndata: ") || !strings.Contains(streamText, "\n\nevent: message_stop\n") {
		t.Fatalf("Claude SSE framing missing newlines/separators:\n%q", streamText)
	}
	if !strings.Contains(streamText, `"model":"claude-sonnet"`) {
		t.Fatalf("expected Claude message.model rewritten to claude-sonnet, got:\n%s", streamText)
	}
}
