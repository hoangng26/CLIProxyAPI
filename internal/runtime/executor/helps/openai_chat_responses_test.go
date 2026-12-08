package helps

import (
	"testing"

	"github.com/MoeForge/moego/ojson"
)

func TestResolveOpenAIChatResponsesURLs(t *testing.T) {
	tests := []struct {
		name     string
		baseURL  string
		wantHTTP string
		wantWS   string
	}{
		{
			name:     "root https url",
			baseURL:  "https://api.openai.com",
			wantHTTP: "https://api.openai.com/v1/responses",
			wantWS:   "wss://api.openai.com/v1/responses",
		},
		{
			name:     "v1 https url",
			baseURL:  "https://api.openai.com/v1",
			wantHTTP: "https://api.openai.com/v1/responses",
			wantWS:   "wss://api.openai.com/v1/responses",
		},
		{
			name:     "custom v1 with trailing slash",
			baseURL:  "https://gw.test/custom/v1/",
			wantHTTP: "https://gw.test/custom/v1/responses",
			wantWS:   "wss://gw.test/custom/v1/responses",
		},
		{
			name:     "already ends with responses",
			baseURL:  "https://gw.test/v1/responses",
			wantHTTP: "https://gw.test/v1/responses",
			wantWS:   "wss://gw.test/v1/responses",
		},
		{
			name:     "http localhost",
			baseURL:  "http://localhost:8080",
			wantHTTP: "http://localhost:8080/v1/responses",
			wantWS:   "ws://localhost:8080/v1/responses",
		},
		{
			name:     "empty url",
			baseURL:  "   ",
			wantHTTP: "",
			wantWS:   "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if gotHTTP := ResolveOpenAIChatResponsesEndpointURL(tc.baseURL); gotHTTP != tc.wantHTTP {
				t.Fatalf("ResolveOpenAIChatResponsesEndpointURL(%q) = %q, want %q", tc.baseURL, gotHTTP, tc.wantHTTP)
			}
			if gotWS := ResolveOpenAIChatResponsesWebsocketURL(tc.baseURL); gotWS != tc.wantWS {
				t.Fatalf("ResolveOpenAIChatResponsesWebsocketURL(%q) = %q, want %q", tc.baseURL, gotWS, tc.wantWS)
			}
		})
	}
}

func TestWrapOpenAIResponsesObjectAsTerminalEvent(t *testing.T) {
	t.Run("wraps completed response object", func(t *testing.T) {
		raw := []byte(`{"id":"resp_1","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}]}`)
		wrapped, ok := WrapOpenAIResponsesObjectAsTerminalEvent(raw)
		if !ok {
			t.Fatalf("expected ok=true, got false")
		}
		if gotType := ojson.GetBytesNoCopy(wrapped, "type").String(); gotType != "response.completed" {
			t.Fatalf("type = %q, want %q", gotType, "response.completed")
		}
		if gotID := ojson.GetBytesNoCopy(wrapped, "response.id").String(); gotID != "resp_1" {
			t.Fatalf("response.id = %q, want %q", gotID, "resp_1")
		}
	})

	t.Run("wraps incomplete response object", func(t *testing.T) {
		raw := []byte(`{"id":"resp_2","object":"response","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[]}`)
		wrapped, ok := WrapOpenAIResponsesObjectAsTerminalEvent(raw)
		if !ok {
			t.Fatalf("expected ok=true, got false")
		}
		if gotType := ojson.GetBytesNoCopy(wrapped, "type").String(); gotType != "response.incomplete" {
			t.Fatalf("type = %q, want %q", gotType, "response.incomplete")
		}
		if gotID := ojson.GetBytesNoCopy(wrapped, "response.id").String(); gotID != "resp_2" {
			t.Fatalf("response.id = %q, want %q", gotID, "resp_2")
		}
	})

	t.Run("leaves existing terminal event untouched", func(t *testing.T) {
		raw := []byte(`{"type":"response.completed","response":{"id":"resp_3","object":"response","status":"completed","output":[]}}`)
		wrapped, ok := WrapOpenAIResponsesObjectAsTerminalEvent(raw)
		if !ok {
			t.Fatalf("expected ok=true, got false")
		}
		if string(wrapped) != string(raw) {
			t.Fatalf("wrapped = %s, want untouched %s", wrapped, raw)
		}
	})

	t.Run("rejects failed or non-response payloads", func(t *testing.T) {
		for _, raw := range [][]byte{
			[]byte(`{"id":"resp_fail","object":"response","status":"failed","error":{"message":"boom"}}`),
			[]byte(`{"error":{"message":"bad request"}}`),
			[]byte(`not json`),
		} {
			if _, ok := WrapOpenAIResponsesObjectAsTerminalEvent(raw); ok {
				t.Fatalf("expected ok=false for %s", raw)
			}
		}
	})
}
