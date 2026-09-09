package cliproxy

import (
	"strconv"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/modelconfig"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/config"
)

func (s *Service) resolveConfigOpenAIChatResponses(authEntry *auth.Auth) *config.OpenAIChatResponsesProvider {
	if s == nil || s.cfg == nil || authEntry == nil {
		return nil
	}
	if authEntry.Attributes != nil {
		if rawIndex := strings.TrimSpace(authEntry.Attributes[auth.AttributeConfigIndex]); rawIndex != "" {
			if index, err := strconv.Atoi(rawIndex); err == nil && index >= 0 && index < len(s.cfg.OpenAIChatResponses) && !s.cfg.OpenAIChatResponses[index].Disabled {
				return &s.cfg.OpenAIChatResponses[index]
			}
		}
		if name := strings.TrimSpace(authEntry.Attributes["config_name"]); name != "" {
			for index := range s.cfg.OpenAIChatResponses {
				if !s.cfg.OpenAIChatResponses[index].Disabled && strings.EqualFold(strings.TrimSpace(s.cfg.OpenAIChatResponses[index].Name), name) {
					return &s.cfg.OpenAIChatResponses[index]
				}
			}
		}
	}
	provider := strings.ToLower(strings.TrimSpace(authEntry.Provider))
	for index := range s.cfg.OpenAIChatResponses {
		name := strings.ToLower(strings.TrimSpace(s.cfg.OpenAIChatResponses[index].Name))
		if !s.cfg.OpenAIChatResponses[index].Disabled && provider == "openai-chat-responses-"+name {
			return &s.cfg.OpenAIChatResponses[index]
		}
	}
	return nil
}

func buildOpenAIChatResponsesConfigModels(provider *config.OpenAIChatResponsesProvider) []*ModelInfo {
	if provider == nil || len(provider.Models) == 0 {
		return nil
	}
	models := make([]*ModelInfo, 0, len(provider.Models))
	seen := make(map[string]struct{}, len(provider.Models))
	for _, model := range provider.Models {
		name := strings.TrimSpace(model.Name)
		alias := strings.TrimSpace(model.Alias)
		if alias == "" {
			alias = name
		}
		if name == "" || alias == "" {
			continue
		}
		key := strings.ToLower(alias)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		info := &ModelInfo{
			ID:                        alias,
			Object:                    "model",
			Created:                   time.Now().Unix(),
			OwnedBy:                   provider.Name,
			Type:                      "openai-chat-responses",
			DisplayName:               strings.TrimSpace(model.DisplayName),
			UserDefined:               true,
			ContextLength:             model.MaxContextLength,
			MaxContextLength:          model.MaxContextLength,
			IsCompat:                  model.IsCompat,
			SupportedInputModalities:  normalizeCompatConfigModalities(model.InputModalities),
			SupportedOutputModalities: normalizeCompatConfigModalities(model.OutputModalities),
		}
		if info.DisplayName == "" {
			info.DisplayName = alias
		}
		thinking := model.Thinking
		if thinking == nil {
			thinking = &registry.ThinkingSupport{Levels: []string{"low", "medium", "high"}}
		}
		info.Thinking = modelconfig.NormalizeThinkingSupport(thinking)
		models = append(models, info)
	}
	return models
}

var _ = modelconfig.NormalizeThinkingSupport
var _ = time.Now
var _ = registry.ThinkingSupport{}
