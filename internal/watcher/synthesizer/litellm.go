package synthesizer

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/watcher/diff"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/credentials"
)

func mergeConnectionPoolConfig(group, override *config.ProxyConnectionPoolConfig) *config.ProxyConnectionPoolConfig {
	if override == nil {
		return group
	}
	merged := *override
	if group != nil {
		if merged.Enabled == nil {
			merged.Enabled = group.Enabled
		}
		if strings.TrimSpace(merged.IdleConnTimeout) == "" {
			merged.IdleConnTimeout = group.IdleConnTimeout
		}
		if merged.MaxIdleConnsPerHost == nil {
			merged.MaxIdleConnsPerHost = group.MaxIdleConnsPerHost
		}
	}
	return &merged
}

// synthesizeLiteLLM creates Auth entries for LiteLLM Proxy provider groups, including keyless groups.
func (s *ConfigSynthesizer) synthesizeLiteLLM(ctx *SynthesisContext) []ConfigCredential {
	cfg := ctx.Config
	now := ctx.Now
	idGen := ctx.IDGenerator

	out := make([]ConfigCredential, 0)
	for i := range cfg.LiteLLM {
		group := &cfg.LiteLLM[i]
		if group.Disabled {
			continue
		}
		prefix := strings.TrimSpace(group.Prefix)
		providerName := strings.ToLower(strings.TrimSpace(group.Name))
		if providerName == "" {
			providerName = "litellm"
		}
		internalProviderKey := util.LiteLLMProviderKey(providerName)
		base := strings.TrimSpace(group.BaseURL)
		modelsHash := diff.ComputeOpenAICompatModelsHash(group.Models)

		buildAuth := func(id string, token string, key string, proxyURL string, weight *int, pool *config.ProxyConnectionPoolConfig) *coreauth.Auth {
			attrs := map[string]string{
				"source":       fmt.Sprintf("config:litellm:%s[%s]", providerName, token),
				"auth_kind":    "apikey",
				"base_url":     base,
				"compat_name":  group.Name,
				"provider_key": internalProviderKey,
				"config_index": strconv.Itoa(i),
			}
			if group.Priority != 0 {
				attrs["priority"] = strconv.Itoa(group.Priority)
			}
			credentials.ApplyWeight(weight, attrs)
			if key != "" {
				attrs["api_key"] = key
			}
			if modelsHash != "" {
				attrs["models_hash"] = modelsHash
			}
			if len(group.ExcludedModels) > 0 {
				attrs["excluded_models"] = strings.Join(group.ExcludedModels, ",")
			}
			addConfigHeadersToAttrs(group.Headers, attrs)
			metadata := map[string]any{}
			if group.DisableCooling != nil {
				metadata["disable_cooling"] = *group.DisableCooling
			}
			addRequestRetryToMetadata(group.RequestRetry, metadata)
			addRequestScopedErrorsToMetadata(group.RequestScopedErrors, metadata)
			a := &coreauth.Auth{
				ID:                  id,
				Provider:            internalProviderKey,
				Label:               group.Name,
				Prefix:              prefix,
				Status:              coreauth.StatusActive,
				ProxyURL:            proxyURL,
				Attributes:          attrs,
				Metadata:            metadata,
				CreatedAt:           now,
				UpdatedAt:           now,
				ProxyConnectionPool: authProxyConnectionPool(pool),
			}
			ApplyAuthExcludedModelsMeta(a, group.ExcludedModels, "apikey")
			if len(a.Metadata) == 0 {
				a.Metadata = nil
			}
			return a
		}

		idKind := fmt.Sprintf("litellm:%s", providerName)
		createdEntries := 0
		for j := range group.APIKeyEntries {
			entry := &group.APIKeyEntries[j]
			key := strings.TrimSpace(entry.APIKey)
			proxyURL := strings.TrimSpace(entry.ProxyURL)
			effectivePool := mergeConnectionPoolConfig(group.ConnectionPool, entry.ConnectionPool)
			idParts := []string{key, base, proxyURL}
			if poolID := config.FormatConnectionPoolDedupID(effectivePool); poolID != "" {
				idParts = append(idParts, poolID)
			}
			id, token := idGen.Next(idKind, idParts...)
			out = append(out, ConfigCredential{Auth: buildAuth(id, token, key, proxyURL, entry.Weight, effectivePool), Family: "litellm", Index: i, KeyIndex: j})
			createdEntries++
		}
		if createdEntries == 0 {
			effectivePool := mergeConnectionPoolConfig(group.ConnectionPool, nil)
			idParts := []string{base}
			if poolID := config.FormatConnectionPoolDedupID(effectivePool); poolID != "" {
				idParts = append(idParts, poolID)
			}
			id, token := idGen.Next(idKind, idParts...)
			out = append(out, ConfigCredential{Auth: buildAuth(id, token, "", "", nil, effectivePool), Family: "litellm", Index: i, KeyIndex: -1})
		}
	}
	return out
}
