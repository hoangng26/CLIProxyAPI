package modelconfig

import (
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
)

func TestComputeOpenAIChatResponsesModelsHashStableAndSensitive(t *testing.T) {
	base := []config.OpenAIChatResponsesModel{{
		Name: "gpt-5", Alias: "public", DisplayName: "GPT-5",
		MaxContextLength: 400000, ForceMapping: true, IsCompat: true,
		InputModalities:  []string{"text", "image"},
		OutputModalities: []string{"text"},
		Thinking:         &registry.ThinkingSupport{Levels: []string{"low", "high"}},
	}}
	first := ComputeOpenAIChatResponsesModelsHash(base)
	second := ComputeOpenAIChatResponsesModelsHash(base)
	if first == "" || first != second {
		t.Fatalf("hash not stable: %q vs %q", first, second)
	}

	reordered := []config.OpenAIChatResponsesModel{base[0]}
	if got := ComputeOpenAIChatResponsesModelsHash(reordered); got != first {
		t.Fatalf("single-model hash changed: %q vs %q", got, first)
	}

	cases := []struct {
		name string
		mut  func(*config.OpenAIChatResponsesModel)
	}{
		{name: "name", mut: func(m *config.OpenAIChatResponsesModel) { m.Name = "gpt-5.1" }},
		{name: "alias", mut: func(m *config.OpenAIChatResponsesModel) { m.Alias = "other" }},
		{name: "display", mut: func(m *config.OpenAIChatResponsesModel) { m.DisplayName = "Other" }},
		{name: "context", mut: func(m *config.OpenAIChatResponsesModel) { m.MaxContextLength = 200000 }},
		{name: "force-mapping", mut: func(m *config.OpenAIChatResponsesModel) { m.ForceMapping = false }},
		{name: "is-compat", mut: func(m *config.OpenAIChatResponsesModel) { m.IsCompat = false }},
		{name: "input modality", mut: func(m *config.OpenAIChatResponsesModel) { m.InputModalities = []string{"text"} }},
		{name: "output modality", mut: func(m *config.OpenAIChatResponsesModel) { m.OutputModalities = []string{"text", "image"} }},
		{name: "thinking", mut: func(m *config.OpenAIChatResponsesModel) {
			m.Thinking = &registry.ThinkingSupport{Levels: []string{"medium"}}
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			models := []config.OpenAIChatResponsesModel{base[0]}
			test.mut(&models[0])
			if got := ComputeOpenAIChatResponsesModelsHash(models); got == first {
				t.Fatalf("hash did not change for %s", test.name)
			}
		})
	}
}
