package diff

import (
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

func TestDiffOpenAIChatResponses(t *testing.T) {
	wsTrue := true
	wsFalse := false

	t.Run("detects add remove and unchanged", func(t *testing.T) {
		oldList := []config.OpenAIChatResponses{
			{
				Name:          "resp-a",
				BaseURL:       "https://a.example.com/v1",
				APIKeyEntries: []config.OpenAIChatResponsesAPIKey{{APIKey: "k1"}},
				Models:        []config.OpenAICompatibilityModel{{Name: "gpt-5"}},
			},
		}
		if changes := DiffOpenAIChatResponses(oldList, oldList); len(changes) != 0 {
			t.Fatalf("expected no changes, got %v", changes)
		}

		newList := []config.OpenAIChatResponses{
			{
				Name:          "resp-b",
				BaseURL:       "https://b.example.com/v1",
				APIKeyEntries: []config.OpenAIChatResponsesAPIKey{{APIKey: "k2"}},
			},
		}
		changes := DiffOpenAIChatResponses(oldList, newList)
		expectContains(t, changes, "provider removed: resp-a (api-keys=1, models=1)")
		expectContains(t, changes, "provider added: resp-b (api-keys=1, models=0)")
	})

	t.Run("detects group websockets and per-key websockets", func(t *testing.T) {
		oldList := []config.OpenAIChatResponses{
			{
				Name:       "resp-ws",
				BaseURL:    "https://api.example.com/v1",
				Websockets: false,
				APIKeyEntries: []config.OpenAIChatResponsesAPIKey{
					{APIKey: "k1", Websockets: nil},
					{APIKey: "k2", Websockets: &wsTrue},
				},
			},
		}
		newList := []config.OpenAIChatResponses{
			{
				Name:       "resp-ws",
				BaseURL:    "https://api.example.com/v1",
				Websockets: true,
				APIKeyEntries: []config.OpenAIChatResponsesAPIKey{
					{APIKey: "k1", Websockets: &wsFalse},
					{APIKey: "k2", Websockets: &wsTrue},
				},
			},
		}
		changes := DiffOpenAIChatResponses(oldList, newList)
		joined := strings.Join(changes, "\n")
		if !strings.Contains(joined, "websockets false -> true") {
			t.Fatalf("expected group websockets diff, got %v", changes)
		}
		if !strings.Contains(joined, "api-key[0].websockets inherit -> false") {
			t.Fatalf("expected per-key websockets diff, got %v", changes)
		}
	})

	t.Run("detects base-url changes and redacts credentials", func(t *testing.T) {
		oldList := []config.OpenAIChatResponses{
			{
				Name:    "resp-url",
				BaseURL: "https://user:secret@old.example.com/v1?token=abc",
			},
		}
		newList := []config.OpenAIChatResponses{
			{
				Name:    "resp-url",
				BaseURL: "https://user2:secret2@new.example.com/v1?token=xyz",
			},
		}
		changes := DiffOpenAIChatResponses(oldList, newList)
		joined := strings.Join(changes, "\n")
		if !strings.Contains(joined, "base-url https://old.example.com -> https://new.example.com") {
			t.Fatalf("expected redacted base-url diff, got %v", changes)
		}
		for _, sensitive := range []string{"secret", "token", "abc", "xyz"} {
			if strings.Contains(joined, sensitive) {
				t.Fatalf("diff leaked %q in %s", sensitive, joined)
			}
		}
	})

	t.Run("detects models count and content changes", func(t *testing.T) {
		oldList := []config.OpenAIChatResponses{
			{
				Name:   "resp-models",
				Models: []config.OpenAICompatibilityModel{{Name: "gpt-5", Alias: "g5"}},
			},
		}
		// Same count, different model name
		newSameCount := []config.OpenAIChatResponses{
			{
				Name:   "resp-models",
				Models: []config.OpenAICompatibilityModel{{Name: "gpt-5.1", Alias: "g5"}},
			},
		}
		changes := DiffOpenAIChatResponses(oldList, newSameCount)
		if len(changes) == 0 || !strings.Contains(changes[0], "models updated") {
			t.Fatalf("expected models content change to be detected, got %v", changes)
		}

		// Count changed
		newMore := []config.OpenAIChatResponses{
			{
				Name:   "resp-models",
				Models: []config.OpenAICompatibilityModel{{Name: "gpt-5"}, {Name: "gpt-5-mini"}},
			},
		}
		changes = DiffOpenAIChatResponses(oldList, newMore)
		if len(changes) == 0 || !strings.Contains(changes[0], "models 1 -> 2") {
			t.Fatalf("expected models count change to be detected, got %v", changes)
		}
	})

	t.Run("detects api-key-entries count and content changes without leaking keys", func(t *testing.T) {
		oldList := []config.OpenAIChatResponses{
			{
				Name: "resp-keys",
				APIKeyEntries: []config.OpenAIChatResponsesAPIKey{
					{APIKey: "secret-key-1"},
				},
			},
		}
		// Same count, rotated key
		newRotated := []config.OpenAIChatResponses{
			{
				Name: "resp-keys",
				APIKeyEntries: []config.OpenAIChatResponsesAPIKey{
					{APIKey: "secret-key-2"},
				},
			},
		}
		changes := DiffOpenAIChatResponses(oldList, newRotated)
		joined := strings.Join(changes, "\n")
		if len(changes) == 0 || !strings.Contains(joined, "api-keys updated") {
			t.Fatalf("expected rotated api-key change to be detected, got %v", changes)
		}
		if strings.Contains(joined, "secret-key-1") || strings.Contains(joined, "secret-key-2") {
			t.Fatalf("diff leaked API key material: %s", joined)
		}

		// Count changed
		newCount := []config.OpenAIChatResponses{
			{
				Name: "resp-keys",
				APIKeyEntries: []config.OpenAIChatResponsesAPIKey{
					{APIKey: "secret-key-1"},
					{APIKey: "secret-key-2"},
				},
			},
		}
		changes = DiffOpenAIChatResponses(oldList, newCount)
		if len(changes) == 0 || !strings.Contains(changes[0], "api-keys 1 -> 2") {
			t.Fatalf("expected api-keys count diff, got %v", changes)
		}
	})

	t.Run("BuildConfigChangeDetails summarizes openai-chat-responses", func(t *testing.T) {
		oldCfg := &config.Config{
			OpenAIChatResponses: []config.OpenAIChatResponses{
				{
					Name:       "provider-a",
					BaseURL:    "https://old.example.com/v1",
					Websockets: false,
					APIKeyEntries: []config.OpenAIChatResponsesAPIKey{
						{APIKey: "k1"},
					},
				},
			},
		}
		newCfg := &config.Config{
			OpenAIChatResponses: []config.OpenAIChatResponses{
				{
					Name:       "provider-a",
					BaseURL:    "https://new.example.com/v1",
					Websockets: true,
					APIKeyEntries: []config.OpenAIChatResponsesAPIKey{
						{APIKey: "k1"},
						{APIKey: "k2"},
					},
				},
			},
		}
		details := BuildConfigChangeDetails(oldCfg, newCfg)
		expectContains(t, details, "openai-chat-responses:")
		joined := strings.Join(details, "\n")
		if !strings.Contains(joined, "provider updated: provider-a") ||
			!strings.Contains(joined, "websockets false -> true") ||
			!strings.Contains(joined, "base-url https://old.example.com -> https://new.example.com") ||
			!strings.Contains(joined, "api-keys 1 -> 2") {
			t.Fatalf("unexpected BuildConfigChangeDetails output: %v", details)
		}
	})
}
