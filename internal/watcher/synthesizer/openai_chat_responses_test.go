package synthesizer

import (
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func TestSynthesizeOpenAIChatResponsesKeys(t *testing.T) {
	weight := 2
	cfg := &config.Config{OpenAIChatResponses: []config.OpenAIChatResponsesProvider{{
		Name: "Production", BaseURL: "http://localhost:4000", Priority: 3,
		Headers:       map[string]string{"X-Test": "yes"},
		APIKeyEntries: []config.OpenAIChatResponsesAPIKey{{APIKey: "key-a", Weight: &weight, ProxyURL: "direct"}, {APIKey: "key-b"}},
		Models:        []config.OpenAIChatResponsesModel{{Name: "gpt-5", Alias: "public-gpt"}},
	}}}
	auths, err := NewConfigSynthesizer().Synthesize(&SynthesisContext{Config: cfg, Now: time.Now(), IDGenerator: NewStableIDGenerator()})
	if err != nil {
		t.Fatal(err)
	}
	if len(auths) != 2 {
		t.Fatalf("auth count = %d", len(auths))
	}
	if auths[0].Provider != "openai-chat-responses-production" {
		t.Fatalf("provider = %q", auths[0].Provider)
	}
	if auths[0].Attributes["config_name"] != "Production" || auths[0].Attributes["provider_key"] != "openai-chat-responses-production" {
		t.Fatalf("attrs = %#v", auths[0].Attributes)
	}
	if auths[0].Attributes["api_key"] != "key-a" || auths[0].ProxyURL != "direct" || auths[0].Attributes["weight"] != "2" {
		t.Fatalf("credential attrs = %#v proxy=%q", auths[0].Attributes, auths[0].ProxyURL)
	}
	if auths[0].Attributes["header:X-Test"] != "yes" {
		t.Fatalf("headers = %#v", auths[0].Attributes)
	}
	if auths[0].Attributes["models_hash"] == "" {
		t.Fatal("models_hash missing")
	}
}
