package diff

import (
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func TestDiffOpenAIChatResponsesDoesNotPrintKey(t *testing.T) {
	oldList := []config.OpenAIChatResponsesProvider{{Name: "prod", BaseURL: "http://one", APIKeyEntries: []config.OpenAIChatResponsesAPIKey{{APIKey: "secret-old"}}}}
	newList := []config.OpenAIChatResponsesProvider{{Name: "prod", BaseURL: "http://two", APIKeyEntries: []config.OpenAIChatResponsesAPIKey{{APIKey: "secret-new"}}}}
	joined := strings.Join(DiffOpenAIChatResponses(oldList, newList), "\n")
	if strings.Contains(joined, "secret-old") || strings.Contains(joined, "secret-new") {
		t.Fatalf("diff leaked key: %s", joined)
	}
	if !strings.Contains(joined, "base-url") {
		t.Fatalf("diff omitted base URL change: %s", joined)
	}
}

func TestComputeOpenAIChatResponsesModelsHashChanges(t *testing.T) {
	first := []config.OpenAIChatResponsesModel{{Name: "upstream", Alias: "public"}}
	second := []config.OpenAIChatResponsesModel{{Name: "upstream", Alias: "public", DisplayName: "Public"}}
	if ComputeOpenAIChatResponsesModelsHash(first) == ComputeOpenAIChatResponsesModelsHash(second) {
		t.Fatal("model metadata change did not change hash")
	}
}
