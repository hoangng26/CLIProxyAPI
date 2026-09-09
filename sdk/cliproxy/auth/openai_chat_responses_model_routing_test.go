package auth

import (
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func TestResolveUpstreamModelForOpenAIChatResponses(t *testing.T) {
	cfg := &config.Config{OpenAIChatResponses: []config.OpenAIChatResponsesProvider{{
		Name: "prod", Models: []config.OpenAIChatResponsesModel{{Name: "gpt-5", Alias: "public-gpt"}},
	}}}
	auth := &Auth{Provider: "openai-chat-responses-prod", Attributes: map[string]string{"config_index": "0"}}
	if got := resolveUpstreamModelForOpenAIChatResponses(cfg, auth, "public-gpt"); got != "gpt-5" {
		t.Fatalf("upstream model = %q", got)
	}
}
