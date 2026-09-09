package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	executor "github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/api/handlers"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	sdkconfig "github.com/router-for-me/CLIProxyAPI/v7/sdk/config"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
)

func TestOpenAIChatResponsesProtocolExecutionUsesOneResponsesUpstream(t *testing.T) {
	const upstreamResponse = `{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"gpt-5","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}`
	paths := make(chan string, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		paths <- r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, upstreamResponse)
	}))
	defer server.Close()

	provider := "openai-chat-responses-prod"
	manager := coreauth.NewManager(nil, nil, nil)
	manager.RegisterExecutor(executor.NewOpenAIChatResponsesExecutor(provider, &sdkconfig.Config{}))
	auth := &coreauth.Auth{ID: "openai-chat-responses-test", Provider: provider, Status: coreauth.StatusActive, Attributes: map[string]string{
		"api_key": "secret", "base_url": server.URL, "config_index": "0", "provider_key": provider,
	}}
	if _, err := manager.Register(context.Background(), auth); err != nil {
		t.Fatal(err)
	}
	registry.GetGlobalRegistry().RegisterClient(auth.ID, provider, []*registry.ModelInfo{{ID: "gpt-5", Type: "openai-chat-responses"}})
	defer registry.GetGlobalRegistry().UnregisterClient(auth.ID)

	base := handlers.NewBaseAPIHandlers(&sdkconfig.SDKConfig{}, manager)
	cases := []struct {
		entry sdktranslator.Format
		body  string
	}{
		{entry: sdktranslator.FormatOpenAI, body: `{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`},
		{entry: sdktranslator.FormatOpenAIResponse, body: `{"model":"gpt-5","input":"hi"}`},
		{entry: sdktranslator.FormatClaude, body: `{"model":"gpt-5","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`},
	}
	for _, tc := range cases {
		resp, errMsg := base.ExecuteProtocolWithAuthManager(context.Background(), handlers.ProtocolExecutionRequest{
			EntryProtocol: tc.entry.String(), ExitProtocol: tc.entry.String(), Model: "gpt-5", Body: []byte(tc.body),
		})
		if errMsg != nil {
			t.Fatalf("%s execution error: %+v", tc.entry, errMsg)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d", tc.entry, resp.StatusCode)
		}
	}
	for range cases {
		if path := <-paths; path != "/v1/responses" {
			t.Fatalf("upstream path = %q, want /v1/responses", path)
		}
	}
}
