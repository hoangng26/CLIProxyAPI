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
}
