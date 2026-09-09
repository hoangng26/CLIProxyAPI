package executor

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
	"github.com/tidwall/gjson"
)

const openAIChatResponsesTestResponse = `{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"gpt-5","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}`

func TestOpenAIChatResponsesExecutorRequestToFormat(t *testing.T) {
	exec := NewOpenAIChatResponsesExecutor("openai-chat-responses-prod", &config.Config{})
	for _, source := range []sdktranslator.Format{sdktranslator.FormatOpenAI, sdktranslator.FormatOpenAIResponse, sdktranslator.FormatClaude} {
		if got := exec.RequestToFormat(cliproxyexecutor.Request{}, cliproxyexecutor.Options{SourceFormat: source}); got != sdktranslator.FormatOpenAIResponse {
			t.Fatalf("source %q => %q", source, got)
		}
	}
	if got := exec.RequestToFormat(cliproxyexecutor.Request{}, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatGemini}); got != "" {
		t.Fatalf("Gemini format = %q", got)
	}
}

func TestOpenAIChatResponsesExecutorUsesResponsesEndpointAndTranslatesRequests(t *testing.T) {
	type received struct {
		path   string
		body   []byte
		auth   string
		custom string
	}
	receivedCh := make(chan received, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		receivedCh <- received{path: r.URL.Path, body: body, auth: r.Header.Get("Authorization"), custom: r.Header.Get("X-Test")}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(openAIChatResponsesTestResponse))
	}))
	defer server.Close()

	exec := NewOpenAIChatResponsesExecutor("openai-chat-responses-prod", &config.Config{})
	auth := &cliproxyauth.Auth{Provider: "openai-chat-responses-prod", Attributes: map[string]string{
		"base_url": server.URL, "api_key": "secret", "header:X-Test": "yes",
	}}
	cases := []struct {
		name   string
		source sdktranslator.Format
		body   string
		check  func(t *testing.T, body []byte)
	}{
		{name: "chat", source: sdktranslator.FormatOpenAI, body: `{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`, check: func(t *testing.T, body []byte) {
			if got := gjson.GetBytes(body, "input.0.content.0.text").String(); got != "hi" {
				t.Fatalf("input text = %q; body=%s", got, body)
			}
		}},
		{name: "responses", source: sdktranslator.FormatOpenAIResponse, body: `{"model":"gpt-5","input":"hi"}`, check: func(t *testing.T, body []byte) {
			if got := gjson.GetBytes(body, "input").String(); got != "hi" {
				t.Fatalf("input = %q; body=%s", got, body)
			}
		}},
		{name: "claude", source: sdktranslator.FormatClaude, body: `{"model":"gpt-5","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`, check: func(t *testing.T, body []byte) {
			if got := gjson.GetBytes(body, "input.0.content.0.text").String(); got != "hi" {
				t.Fatalf("input text = %q; body=%s", got, body)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := exec.Execute(context.Background(), auth, cliproxyexecutor.Request{Model: "gpt-5", Payload: []byte(tc.body)}, cliproxyexecutor.Options{SourceFormat: tc.source, ResponseFormat: tc.source, OriginalRequest: []byte(tc.body)})
			if err != nil {
				t.Fatal(err)
			}
			got := <-receivedCh
			if got.path != "/v1/responses" || got.auth != "Bearer secret" || got.custom != "yes" {
				t.Fatalf("received = %+v", got)
			}
			tc.check(t, got.body)
		})
	}
}

func TestOpenAIChatResponsesExecutorTranslatesCompletedResponses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(openAIChatResponsesTestResponse))
	}))
	defer server.Close()
	exec := NewOpenAIChatResponsesExecutor("openai-chat-responses-prod", &config.Config{})
	auth := &cliproxyauth.Auth{Attributes: map[string]string{"base_url": server.URL, "api_key": "secret"}}
	request := []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`)
	for _, responseFormat := range []sdktranslator.Format{sdktranslator.FormatOpenAI, sdktranslator.FormatOpenAIResponse, sdktranslator.FormatClaude} {
		t.Run(responseFormat.String(), func(t *testing.T) {
			resp, err := exec.Execute(context.Background(), auth, cliproxyexecutor.Request{Model: "gpt-5", Payload: request}, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, ResponseFormat: responseFormat, OriginalRequest: request})
			if err != nil {
				t.Fatal(err)
			}
			switch responseFormat {
			case sdktranslator.FormatOpenAI:
				if got := gjson.GetBytes(resp.Payload, "choices.0.message.content").String(); got != "hello" {
					t.Fatalf("chat content = %q; body=%s", got, resp.Payload)
				}
			case sdktranslator.FormatClaude:
				if got := gjson.GetBytes(resp.Payload, "content.0.text").String(); got != "hello" {
					t.Fatalf("Claude content = %q; body=%s", got, resp.Payload)
				}
			default:
				if got := gjson.GetBytes(resp.Payload, "id").String(); got != "resp_1" {
					t.Fatalf("Responses id = %q; body=%s", got, resp.Payload)
				}
			}
		})
	}
}

func TestOpenAIChatResponsesExecutorStreamsNativeResponsesAndChat(t *testing.T) {
	const stream = "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\"}}\n\nevent: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\"}}\n\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, stream)
	}))
	defer server.Close()
	exec := NewOpenAIChatResponsesExecutor("openai-chat-responses-prod", &config.Config{})
	auth := &cliproxyauth.Auth{Attributes: map[string]string{"base_url": server.URL, "api_key": "secret"}}
	for _, responseFormat := range []sdktranslator.Format{sdktranslator.FormatOpenAIResponse, sdktranslator.FormatOpenAI} {
		t.Run(responseFormat.String(), func(t *testing.T) {
			request := []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`)
			result, err := exec.ExecuteStream(context.Background(), auth, cliproxyexecutor.Request{Model: "gpt-5", Payload: request}, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, ResponseFormat: responseFormat, Stream: true, OriginalRequest: request})
			if err != nil {
				t.Fatal(err)
			}
			var got bytes.Buffer
			for chunk := range result.Chunks {
				if chunk.Err != nil {
					t.Fatal(chunk.Err)
				}
				got.Write(chunk.Payload)
			}
			if responseFormat == sdktranslator.FormatOpenAIResponse {
				if !strings.Contains(got.String(), "event: response.output_text.delta") {
					t.Fatalf("native stream lost event framing: %q", got.String())
				}
			} else if !strings.Contains(got.String(), "chat.completion") {
				t.Fatalf("chat stream = %q", got.String())
			}
		})
	}
}

func TestOpenAIChatResponsesExecutorPropagatesErrorsAndMissingCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate limited"}`))
	}))
	defer server.Close()
	exec := NewOpenAIChatResponsesExecutor("openai-chat-responses-prod", &config.Config{})
	_, err := exec.Execute(context.Background(), &cliproxyauth.Auth{Attributes: map[string]string{"base_url": server.URL, "api_key": "secret"}}, cliproxyexecutor.Request{Model: "gpt-5", Payload: []byte(`{"model":"gpt-5"}`)}, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAIResponse})
	if err == nil || !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("error = %v", err)
	}
	_, err = exec.Execute(context.Background(), nil, cliproxyexecutor.Request{Model: "gpt-5", Payload: []byte(`{"model":"gpt-5"}`)}, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatOpenAIResponse})
	if err == nil || !strings.Contains(err.Error(), "missing OpenAI Chat Responses credentials") {
		t.Fatalf("missing credential error = %v", err)
	}
}
