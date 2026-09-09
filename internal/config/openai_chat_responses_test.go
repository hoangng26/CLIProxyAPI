package config

import (
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestParseConfigBytesOpenAIChatResponses(t *testing.T) {
	cfg, err := ParseConfigBytes([]byte(`
openai-chat-responses:
  - name: production
    base-url: http://localhost:4000/
    api-key-entries:
      - api-key: key-1
        weight: 2
    models:
      - name: gpt-5
        alias: public-gpt
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.OpenAIChatResponses) != 1 || cfg.OpenAIChatResponses[0].Name != "production" {
		t.Fatalf("unexpected providers: %+v", cfg.OpenAIChatResponses)
	}
	if cfg.OpenAIChatResponses[0].BaseURL != "http://localhost:4000" {
		t.Fatalf("base URL = %q", cfg.OpenAIChatResponses[0].BaseURL)
	}
	if len(cfg.OpenAIChatResponses[0].APIKeyEntries) != 1 || cfg.OpenAIChatResponses[0].APIKeyEntries[0].APIKey != "key-1" {
		t.Fatalf("unexpected api key entries: %+v", cfg.OpenAIChatResponses[0].APIKeyEntries)
	}
	if len(cfg.OpenAIChatResponses[0].Models) != 1 || cfg.OpenAIChatResponses[0].Models[0].Name != "gpt-5" || cfg.OpenAIChatResponses[0].Models[0].Alias != "public-gpt" {
		t.Fatalf("unexpected models: %+v", cfg.OpenAIChatResponses[0].Models)
	}
}

func TestParseConfigBytesRejectsOpenAIChatResponsesBaseURLWithV1(t *testing.T) {
	_, err := ParseConfigBytes([]byte(`
openai-chat-responses:
  - name: production
    base-url: http://localhost:4000/v1
    api-key-entries: [{api-key: key}]
`))
	if err == nil || !strings.Contains(err.Error(), "base-url") {
		t.Fatalf("error = %v", err)
	}
}

func TestParseConfigBytesAcceptsOpenAIChatResponsesAliasPool(t *testing.T) {
	aliasPool := []byte(`openai-chat-responses:
  - name: prod
    base-url: http://one
    api-key-entries: [{api-key: a}]
    models: [{name: one, alias: same}, {name: two, alias: same}, {name: one, alias: same}]
`)
	cfg, err := ParseConfigBytes(aliasPool)
	if err != nil || len(cfg.OpenAIChatResponses[0].Models) != 2 {
		t.Fatalf("alias pool rejected or not deduplicated: cfg=%+v err=%v", cfg, err)
	}
}

func TestSanitizeOpenAIChatResponsesKeepsDisabledKeylessAndDropsEmptyEnabled(t *testing.T) {
	cfg := &Config{OpenAIChatResponses: []OpenAIChatResponsesProvider{
		{Name: " disabled ", BaseURL: " https://one/ ", Disabled: true},
		{Name: "empty", BaseURL: "https://two"},
		{Name: "ready", BaseURL: "https://three", APIKeyEntries: []OpenAIChatResponsesAPIKey{{APIKey: " key "}}},
	}}
	cfg.SanitizeOpenAIChatResponses()
	if len(cfg.OpenAIChatResponses) != 2 || cfg.OpenAIChatResponses[0].Name != "disabled" || cfg.OpenAIChatResponses[1].Name != "ready" {
		t.Fatalf("providers = %+v", cfg.OpenAIChatResponses)
	}
	if cfg.OpenAIChatResponses[0].BaseURL != "https://one" || cfg.OpenAIChatResponses[1].APIKeyEntries[0].APIKey != "key" {
		t.Fatalf("normalization = %+v", cfg.OpenAIChatResponses)
	}
}

func TestValidateOpenAIChatResponsesRejectsDuplicateNamesAndInvalidURL(t *testing.T) {
	cfg := &Config{OpenAIChatResponses: []OpenAIChatResponsesProvider{
		{Name: "Prod", BaseURL: "https://one", APIKeyEntries: []OpenAIChatResponsesAPIKey{{APIKey: "a"}}},
		{Name: "prod", BaseURL: "localhost:4000/v1", APIKeyEntries: []OpenAIChatResponsesAPIKey{{APIKey: "b"}}},
	}}
	if err := cfg.ValidateOpenAIChatResponses(); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("error = %v", err)
	}
	cfg.OpenAIChatResponses = []OpenAIChatResponsesProvider{{Name: "prod", BaseURL: "localhost:4000", APIKeyEntries: []OpenAIChatResponsesAPIKey{{APIKey: "a"}}}}
	if err := cfg.ValidateOpenAIChatResponses(); err == nil || !strings.Contains(err.Error(), "base-url") {
		t.Fatalf("error = %v", err)
	}
	cfg.OpenAIChatResponses = []OpenAIChatResponsesProvider{{Name: "prod", BaseURL: "ftp://localhost:4000", APIKeyEntries: []OpenAIChatResponsesAPIKey{{APIKey: "a"}}}}
	if err := cfg.ValidateOpenAIChatResponses(); err == nil || !strings.Contains(err.Error(), "base-url") {
		t.Fatalf("error = %v", err)
	}
}

func TestOpenAIChatResponsesNestedWeightValidation(t *testing.T) {
	_, err := ParseConfigBytes([]byte(`openai-chat-responses:
  - name: prod
    base-url: http://one
    api-key-entries:
      - api-key: a
        weight: 1.5
`))
	if err == nil || !strings.Contains(err.Error(), "openai-chat-responses[0].api-key-entries[0].weight") {
		t.Fatalf("error = %v", err)
	}

	cfg := &Config{OpenAIChatResponses: []OpenAIChatResponsesProvider{{
		Name:          "prod",
		APIKeyEntries: []OpenAIChatResponsesAPIKey{{APIKey: "a", Weight: weightPtr(1000001)}},
	}}}
	if err := cfg.ValidateCredentialWeights(); err == nil || !strings.Contains(err.Error(), "openai-chat-responses[0].api-key-entries[0].weight") {
		t.Fatalf("error = %v", err)
	}
}

func weightPtr(v int) *int { return &v }

func TestOpenAIChatResponsesSanitizationTrimsFieldsAndHeaders(t *testing.T) {
	cfg := &Config{OpenAIChatResponses: []OpenAIChatResponsesProvider{{
		Name:          " prod ",
		Prefix:        "team-a/",
		BaseURL:       " https://one//// ",
		Headers:       map[string]string{" X-Test ": "  v  ", "empty": "  "},
		APIKeyEntries: []OpenAIChatResponsesAPIKey{{APIKey: " key ", ProxyURL: " http://proxy "}},
		Models: []OpenAIChatResponsesModel{
			{Name: " upstream ", Alias: " pub "},
			{Name: "  ", Alias: ""},
		},
	}}}
	cfg.SanitizeOpenAIChatResponses()
	provider := cfg.OpenAIChatResponses[0]
	if provider.Name != "prod" || provider.Prefix != "team-a" || provider.BaseURL != "https://one" {
		t.Fatalf("normalization = %+v", provider)
	}
	if len(provider.Headers) != 1 || provider.Headers["X-Test"] != "v" {
		t.Fatalf("headers = %+v", provider.Headers)
	}
	if len(provider.APIKeyEntries) != 1 || provider.APIKeyEntries[0].APIKey != "key" || provider.APIKeyEntries[0].ProxyURL != "http://proxy" {
		t.Fatalf("api key entries = %+v", provider.APIKeyEntries)
	}
	if len(provider.Models) != 1 || provider.Models[0].Name != "upstream" || provider.Models[0].Alias != "pub" {
		t.Fatalf("models = %+v", provider.Models)
	}
}

func TestCloneForRuntimeCopiesOpenAIChatResponses(t *testing.T) {
	cfg := &Config{OpenAIChatResponses: []OpenAIChatResponsesProvider{{
		Name: "prod", BaseURL: "http://localhost:4000",
		Headers:       map[string]string{"X-Test": "one"},
		APIKeyEntries: []OpenAIChatResponsesAPIKey{{APIKey: "key"}},
		Models:        []OpenAIChatResponsesModel{{Name: "upstream", Alias: "public"}},
	}}}
	clone := cfg.CloneForRuntime()
	clone.OpenAIChatResponses[0].Headers["X-Test"] = "two"
	clone.OpenAIChatResponses[0].APIKeyEntries[0].APIKey = "changed"
	clone.OpenAIChatResponses[0].Models[0].Alias = "changed"
	if cfg.OpenAIChatResponses[0].Headers["X-Test"] != "one" || cfg.OpenAIChatResponses[0].APIKeyEntries[0].APIKey != "key" || cfg.OpenAIChatResponses[0].Models[0].Alias != "public" {
		t.Fatal("clone shares nested OpenAIChatResponses state")
	}
}

func TestOpenAIChatResponsesModelCapabilityMethods(t *testing.T) {
	m := OpenAIChatResponsesModel{
		Name: "gpt-5", Alias: "public", DisplayName: "GPT-5",
		MaxContextLength: 400000, ForceMapping: true, IsCompat: true,
	}
	if m.GetName() != "gpt-5" || m.GetAlias() != "public" || m.GetDisplayName() != "GPT-5" {
		t.Fatalf("capability getters = %+v", m)
	}
	if m.GetMaxContextLength() != 400000 || !m.GetForceMapping() || !m.GetIsCompat() {
		t.Fatalf("capability getters = %+v", m)
	}
	if m.GetThinking() != nil {
		t.Fatalf("GetThinking() = %+v, want nil", m.GetThinking())
	}
}

func TestOpenAIChatResponsesModelConfigDecoding(t *testing.T) {
	const yamlConfig = `openai-chat-responses:
  - name: prod
    base-url: https://one
    api-key-entries:
      - api-key: key
    models:
      - name: gpt-5
        alias: gpt-5
        display-name: GPT-5
        max-context-length: 400000
        force-mapping: true
        is-compat: true
        input-modalities: [text, image]
        output-modalities: [text]
`
	var cfg Config
	if err := yaml.Unmarshal([]byte(yamlConfig), &cfg); err != nil {
		t.Fatalf("decode: %v", err)
	}
	model := cfg.OpenAIChatResponses[0].Models[0]
	if model.DisplayName != "GPT-5" || model.MaxContextLength != 400000 || !model.ForceMapping || !model.IsCompat {
		t.Fatalf("model = %+v", model)
	}
	if !reflect.DeepEqual(model.InputModalities, []string{"text", "image"}) || !reflect.DeepEqual(model.OutputModalities, []string{"text"}) {
		t.Fatalf("modalities = %+v / %+v", model.InputModalities, model.OutputModalities)
	}
}
