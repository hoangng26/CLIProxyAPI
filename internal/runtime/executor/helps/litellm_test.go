package helps

import (
	"testing"

	"github.com/MoeForge/moego/ojson"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

func TestNormalizeLiteLLMBaseURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: "https://litellm.example.com", want: "https://litellm.example.com"},
		{in: "https://LiteLLM.local:4000/V1/", want: "https://LiteLLM.local:4000"},
		{in: "https://proxy.example.com/litellm/v1", want: "https://proxy.example.com/litellm"},
		{in: "  http://127.0.0.1:4000/  ", want: "http://127.0.0.1:4000"},
	}
	for _, tc := range cases {
		if got := NormalizeLiteLLMBaseURL(tc.in); got != tc.want {
			t.Fatalf("NormalizeLiteLLMBaseURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestLiteLLMTargetPath(t *testing.T) {
	cases := []struct {
		format sdktranslator.Format
		want   string
		ok     bool
	}{
		{format: sdktranslator.FormatOpenAI, want: "/v1/chat/completions", ok: true},
		{format: sdktranslator.FormatOpenAIResponse, want: "/v1/responses", ok: true},
		{format: sdktranslator.FormatClaude, want: "/v1/messages", ok: true},
		{format: sdktranslator.FormatGemini, want: "", ok: false},
		{format: sdktranslator.FormatInteractions, want: "", ok: false},
	}
	for _, tc := range cases {
		got, ok := LiteLLMTargetPath(tc.format)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("LiteLLMTargetPath(%q) = (%q, %v), want (%q, %v)", tc.format, got, ok, tc.want, tc.ok)
		}
	}
}

func TestRewriteResponseModelDoc(t *testing.T) {
	raw := []byte(`{"id":"1","model":"openai/gpt-4o","choices":[]}`)
	out := RewriteResponseModelDoc(raw, "litellm-gpt-4o")
	if got := ojson.GetBytes(out, "model").String(); got != "litellm-gpt-4o" {
		t.Fatalf("model = %q, want %q", got, "litellm-gpt-4o")
	}
	// Empty alias leaves payload unchanged.
	unchanged := RewriteResponseModelDoc(raw, "")
	if got := ojson.GetBytes(unchanged, "model").String(); got != "openai/gpt-4o" {
		t.Fatalf("model = %q, want %q", got, "openai/gpt-4o")
	}

	// Rewrites nested message.model and response.model for Claude / Responses SSE payloads.
	claudeStart := []byte(`data: {"type":"message_start","message":{"id":"msg_1","model":"anthropic/claude-sonnet-4"}}`)
	rewrittenClaude := RewriteLiteLLMStreamLine(claudeStart, "litellm-claude")
	if !ojson.GetBytes(rewrittenClaude[len("data: "):], "message.model").Exists() || ojson.GetBytes(rewrittenClaude[len("data: "):], "message.model").String() != "litellm-claude" {
		t.Fatalf("claude message.model not rewritten: %s", rewrittenClaude)
	}

	respCreated := []byte(`data: {"type":"response.created","response":{"id":"resp_1","model":"openai/gpt-4o"}}`)
	rewrittenResp := RewriteLiteLLMStreamLine(respCreated, "litellm-gpt-4o")
	if ojson.GetBytes(rewrittenResp[len("data: "):], "response.model").String() != "litellm-gpt-4o" {
		t.Fatalf("responses response.model not rewritten: %s", rewrittenResp)
	}
}

func TestParseLiteLLMResponsesStreamUsage(t *testing.T) {
	line := []byte(`data: {"type":"response.completed","response":{"id":"resp_1","usage":{"input_tokens":12,"output_tokens":8,"total_tokens":20}}}`)
	detail, ok := ParseLiteLLMResponsesStreamUsage(line)
	if !ok || detail.InputTokens != 12 || detail.OutputTokens != 8 || detail.TotalTokens != 20 {
		t.Fatalf("ParseLiteLLMResponsesStreamUsage() = (%+v, %v), want (12/8/20, true)", detail, ok)
	}
}
