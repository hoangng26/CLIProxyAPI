package diff

import (
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

func TestDiffLiteLLM(t *testing.T) {
	oldList := []config.LiteLLMProvider{
		{
			Name:    "primary",
			BaseURL: "https://litellm.example.com",
			APIKeyEntries: []config.OpenAICompatibilityAPIKey{
				{APIKey: "sk-1"},
			},
		},
	}
	newList := []config.LiteLLMProvider{
		{
			Name:    "primary",
			BaseURL: "https://litellm.example.com",
			APIKeyEntries: []config.OpenAICompatibilityAPIKey{
				{APIKey: "sk-1"},
				{APIKey: "sk-2"},
			},
		},
		{
			Name:    "secondary",
			BaseURL: "http://localhost:4000",
		},
	}

	changes := DiffLiteLLM(oldList, newList)
	if len(changes) != 2 {
		t.Fatalf("len(changes) = %d, want 2; got %v", len(changes), changes)
	}
}
