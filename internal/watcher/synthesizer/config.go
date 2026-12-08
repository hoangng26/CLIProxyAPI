package synthesizer

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/constant"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/watcher/diff"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/credentials"
)

// ConfigSynthesizer generates Auth entries from configuration API keys.
// It handles Gemini, Interactions, Claude, Codex, xAI, Meta, CommandCode,
// OpenAI-compat, OpenAI-chat-responses, and Vertex-compat providers.
type ConfigSynthesizer struct{}

// NewConfigSynthesizer creates a new ConfigSynthesizer instance.
func NewConfigSynthesizer() *ConfigSynthesizer {
	return &ConfigSynthesizer{}
}

// authProxyConnectionPool converts a per-credential pool override from config into
// the SDK representation carried on the auth record. Values are copied so the auth
// snapshot never aliases a live config field.
func authProxyConnectionPool(pool *config.ProxyConnectionPoolConfig) *coreauth.ProxyConnectionPoolOverride {
	return credentials.ConnectionPoolOverride(pool)
}

func mergeConnectionPool(group, entry *config.ProxyConnectionPoolConfig) *config.ProxyConnectionPoolConfig {
	if entry == nil {
		return group
	}
	merged := *entry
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

// ConfigCredential retains the exact source position even when an earlier
// entry was filtered. KeyIndex is -1 unless a nested compatibility key was used.
type ConfigCredential struct {
	Auth     *coreauth.Auth
	Family   string
	Index    int
	KeyIndex int
}

// OpenAICompatConnectionPool resolves the effective connection-pool config for an OpenAI-compatible entry.
func OpenAICompatConnectionPool(compat *config.OpenAICompatibility, entry *config.OpenAICompatibilityAPIKey) *config.ProxyConnectionPoolConfig {
	return openAICompatConnectionPool(compat, entry)
}

func openAICompatConnectionPool(compat *config.OpenAICompatibility, entry *config.OpenAICompatibilityAPIKey) *config.ProxyConnectionPoolConfig {
	var groupPool, entryPool *config.ProxyConnectionPoolConfig
	if compat != nil {
		groupPool = compat.ConnectionPool
	}
	if entry != nil {
		entryPool = entry.ConnectionPool
	}
	return mergeConnectionPool(groupPool, entryPool)
}

// OpenAIChatResponsesConnectionPool resolves the effective connection-pool config for an OpenAI Chat-to-Responses entry.
func OpenAIChatResponsesConnectionPool(group *config.OpenAIChatResponses, entry *config.OpenAIChatResponsesAPIKey) *config.ProxyConnectionPoolConfig {
	var groupPool, entryPool *config.ProxyConnectionPoolConfig
	if group != nil {
		groupPool = group.ConnectionPool
	}
	if entry != nil {
		entryPool = entry.ConnectionPool
	}
	return mergeConnectionPool(groupPool, entryPool)
}

// Synthesize generates Auth entries from config API keys.
func (s *ConfigSynthesizer) Synthesize(ctx *SynthesisContext) ([]*coreauth.Auth, error) {
	rows, err := s.ConfigCredentials(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*coreauth.Auth, len(rows))
	for i := range rows {
		out[i] = rows[i].Auth
	}
	return out, nil
}

// ConfigCredentials returns the generated auths and their configuration origins.
func (s *ConfigSynthesizer) ConfigCredentials(ctx *SynthesisContext) ([]ConfigCredential, error) {
	out := make([]ConfigCredential, 0, 32)
	if ctx == nil || ctx.Config == nil {
		return out, nil
	}
	if ctx.IDGenerator == nil {
		local := *ctx
		local.IDGenerator = NewStableIDGenerator()
		ctx = &local
	}
	if errValidate := ctx.Config.ValidateCredentialWeights(); errValidate != nil {
		return nil, fmt.Errorf("synthesize config API key auths: %w", errValidate)
	}

	// Gemini API Keys
	out = append(out, s.synthesizeGeminiKeys(ctx)...)
	// Native Interactions API Keys
	out = append(out, s.synthesizeInteractionsKeys(ctx)...)
	// Claude API Keys
	out = append(out, s.synthesizeClaudeKeys(ctx)...)
	// Codex API Keys
	out = append(out, s.synthesizeCodexKeys(ctx)...)
	// xAI API Keys
	out = append(out, s.synthesizeXAIKeys(ctx)...)
	// Meta API Keys
	out = append(out, s.synthesizeMetaKeys(ctx)...)
	// CommandCode API Keys
	out = append(out, s.synthesizeCommandCodeKeys(ctx)...)
	// OpenAI-compat
	out = append(out, s.synthesizeOpenAICompat(ctx)...)
	// LiteLLM Proxy
	out = append(out, s.synthesizeLiteLLM(ctx)...)
	// OpenAI-chat-responses
	out = append(out, s.synthesizeOpenAIChatResponses(ctx)...)
	// Vertex-compat
	out = append(out, s.synthesizeVertexCompat(ctx)...)

	return out, nil
}

// synthesizeGeminiKeys creates Auth entries for Gemini API keys.
func (s *ConfigSynthesizer) synthesizeGeminiKeys(ctx *SynthesisContext) []ConfigCredential {
	return s.synthesizeGeminiKeyEntries(ctx, ctx.Config.GeminiKey, "gemini:apikey", "gemini", "gemini-apikey", constant.Gemini)
}

// synthesizeInteractionsKeys creates Auth entries for native Interactions API keys.
func (s *ConfigSynthesizer) synthesizeInteractionsKeys(ctx *SynthesisContext) []ConfigCredential {
	return s.synthesizeGeminiKeyEntries(ctx, ctx.Config.InteractionsKey, "gemini-interactions:apikey", "interactions", "interactions-apikey", constant.GeminiInteractions)
}

func (s *ConfigSynthesizer) synthesizeGeminiKeyEntries(ctx *SynthesisContext, entries []config.GeminiKey, idKind, sourceName, label, provider string) []ConfigCredential {
	now := ctx.Now
	idGen := ctx.IDGenerator

	out := make([]ConfigCredential, 0, len(entries))
	for i := range entries {
		entry := entries[i]
		key := strings.TrimSpace(entry.APIKey)
		base := strings.TrimSpace(entry.BaseURL)
		if key == "" && base == "" {
			continue
		}
		prefix := strings.TrimSpace(entry.Prefix)
		proxyURL := strings.TrimSpace(entry.ProxyURL)
		idParts := []string{key, base, proxyURL, prefix, config.FormatSortedHeaders(entry.Headers)}
		if poolID := config.FormatConnectionPoolDedupID(entry.ConnectionPool); poolID != "" {
			idParts = append(idParts, poolID)
		}
		id, token := idGen.Next(idKind, idParts...)
		attrs := map[string]string{
			"source":       fmt.Sprintf("config:%s[%s]", sourceName, token),
			"config_index": strconv.Itoa(i),
		}
		if key != "" {
			attrs["api_key"] = key
		}
		metadata := map[string]any{}
		if entry.DisableCooling != nil {
			metadata["disable_cooling"] = *entry.DisableCooling
		}
		addRequestRetryToMetadata(entry.RequestRetry, metadata)
		addRequestScopedErrorsToMetadata(entry.RequestScopedErrors, metadata)
		if entry.Priority != 0 {
			attrs["priority"] = strconv.Itoa(entry.Priority)
		}
		credentials.ApplyAccountID(entry.AccountID, attrs)
		credentials.ApplyWeight(entry.Weight, attrs)
		if base != "" {
			attrs["base_url"] = base
		}
		credentials.ApplyGeminiOptions(entry, attrs)
		if hash := diff.ComputeGeminiModelsHash(entry.Models); hash != "" {
			attrs["models_hash"] = hash
		}
		addConfigHeadersToAttrs(entry.Headers, attrs)
		a := &coreauth.Auth{
			ID:         id,
			Provider:   provider,
			Label:      label,
			Prefix:     prefix,
			Status:     coreauth.StatusActive,
			ProxyURL:   proxyURL,
			Attributes: attrs,
			Metadata:   metadata,
			CreatedAt:  now,
			UpdatedAt:  now,

			ProxyConnectionPool: authProxyConnectionPool(entry.ConnectionPool),
		}
		ApplyAuthExcludedModelsMeta(a, entry.ExcludedModels, "apikey")
		if len(a.Metadata) == 0 {
			a.Metadata = nil
		}
		out = append(out, ConfigCredential{Auth: a, Family: a.Provider, Index: i, KeyIndex: -1})
	}
	return out
}

// synthesizeClaudeKeys creates Auth entries for Claude API keys.
func (s *ConfigSynthesizer) synthesizeClaudeKeys(ctx *SynthesisContext) []ConfigCredential {
	cfg := ctx.Config
	now := ctx.Now
	idGen := ctx.IDGenerator

	out := make([]ConfigCredential, 0, len(cfg.ClaudeKey))
	for i := range cfg.ClaudeKey {
		ck := cfg.ClaudeKey[i]
		key := strings.TrimSpace(ck.APIKey)
		base := strings.TrimSpace(ck.BaseURL)
		if key == "" && base == "" {
			continue
		}
		prefix := strings.TrimSpace(ck.Prefix)
		proxyURL := strings.TrimSpace(ck.ProxyURL)
		idParts := []string{key, base, proxyURL, prefix, config.FormatSortedHeaders(ck.Headers)}
		if poolID := config.FormatConnectionPoolDedupID(ck.ConnectionPool); poolID != "" {
			idParts = append(idParts, poolID)
		}
		id, token := idGen.Next("claude:apikey", idParts...)
		attrs := map[string]string{
			"source":       fmt.Sprintf("config:claude[%s]", token),
			"config_index": strconv.Itoa(i),
		}
		if key != "" {
			attrs["api_key"] = key
		}
		metadata := map[string]any{}
		if ck.DisableCooling != nil {
			metadata["disable_cooling"] = *ck.DisableCooling
		}
		addRequestRetryToMetadata(ck.RequestRetry, metadata)
		addRequestScopedErrorsToMetadata(ck.RequestScopedErrors, metadata)
		if ck.Priority != 0 {
			attrs["priority"] = strconv.Itoa(ck.Priority)
		}
		credentials.ApplyAccountID(ck.AccountID, attrs)
		credentials.ApplyWeight(ck.Weight, attrs)
		if base != "" {
			attrs["base_url"] = base
		}
		credentials.ApplyClaudeAttributes(ck, attrs)
		if hash := diff.ComputeClaudeModelsHash(ck.Models); hash != "" {
			attrs["models_hash"] = hash
		}
		addConfigHeadersToAttrs(ck.Headers, attrs)
		a := &coreauth.Auth{
			ID:         id,
			Provider:   "claude",
			Label:      "claude-apikey",
			Prefix:     prefix,
			Status:     coreauth.StatusActive,
			ProxyURL:   proxyURL,
			Attributes: attrs,
			Metadata:   metadata,
			CreatedAt:  now,
			UpdatedAt:  now,

			ProxyConnectionPool: authProxyConnectionPool(ck.ConnectionPool),
		}
		ApplyAuthExcludedModelsMeta(a, ck.ExcludedModels, "apikey")
		if len(a.Metadata) == 0 {
			a.Metadata = nil
		}
		out = append(out, ConfigCredential{Auth: a, Family: a.Provider, Index: i, KeyIndex: -1})
	}
	return out
}

// synthesizeCodexKeys creates Auth entries for Codex API keys.
func (s *ConfigSynthesizer) synthesizeCodexKeys(ctx *SynthesisContext) []ConfigCredential {
	return s.synthesizeCodexStyleKeys(ctx, ctx.Config.CodexKey, "codex")
}

// synthesizeXAIKeys creates Auth entries for xAI API keys.
func (s *ConfigSynthesizer) synthesizeXAIKeys(ctx *SynthesisContext) []ConfigCredential {
	return s.synthesizeCodexStyleKeys(ctx, ctx.Config.XAIKey, "xai")
}

// synthesizeMetaKeys creates Auth entries for Meta API keys.
func (s *ConfigSynthesizer) synthesizeMetaKeys(ctx *SynthesisContext) []ConfigCredential {
	return s.synthesizeCodexStyleKeys(ctx, ctx.Config.MetaKey, "meta")
}

// synthesizeCommandCodeKeys creates Auth entries for CommandCode API keys.
func (s *ConfigSynthesizer) synthesizeCommandCodeKeys(ctx *SynthesisContext) []ConfigCredential {
	return s.synthesizeCodexStyleKeys(ctx, ctx.Config.CommandCodeKey, "commandcode")
}

func (s *ConfigSynthesizer) synthesizeCodexStyleKeys(ctx *SynthesisContext, entries []config.CodexKey, provider string) []ConfigCredential {
	now := ctx.Now
	idGen := ctx.IDGenerator

	out := make([]ConfigCredential, 0, len(entries))
	for i := range entries {
		entry := entries[i]
		key := strings.TrimSpace(entry.APIKey)
		baseURL := strings.TrimSpace(entry.BaseURL)
		if key == "" && baseURL == "" {
			continue
		}
		prefix := strings.TrimSpace(entry.Prefix)
		proxyURL := strings.TrimSpace(entry.ProxyURL)
		idParts := []string{key, baseURL, proxyURL, prefix, config.FormatSortedHeaders(entry.Headers)}
		if poolID := config.FormatConnectionPoolDedupID(entry.ConnectionPool); poolID != "" {
			idParts = append(idParts, poolID)
		}
		id, token := idGen.Next(provider+":apikey", idParts...)
		attrs := map[string]string{
			"source":       fmt.Sprintf("config:%s[%s]", provider, token),
			"config_index": strconv.Itoa(i),
		}
		if key != "" {
			attrs["api_key"] = key
		}
		metadata := map[string]any{}
		if entry.DisableCooling != nil {
			metadata["disable_cooling"] = *entry.DisableCooling
		}
		addRequestRetryToMetadata(entry.RequestRetry, metadata)
		addRequestScopedErrorsToMetadata(entry.RequestScopedErrors, metadata)
		if entry.Priority != 0 {
			attrs["priority"] = strconv.Itoa(entry.Priority)
		}
		credentials.ApplyAccountID(entry.AccountID, attrs)
		credentials.ApplyWeight(entry.Weight, attrs)
		if baseURL != "" {
			attrs["base_url"] = baseURL
		}
		credentials.ApplyCodexOptions(provider, entry, attrs)
		if hash := diff.ComputeCodexModelsHash(entry.Models); hash != "" {
			attrs["models_hash"] = hash
		}
		addConfigHeadersToAttrs(entry.Headers, attrs)
		a := &coreauth.Auth{
			ID:                  id,
			Provider:            provider,
			Label:               provider + "-apikey",
			Prefix:              prefix,
			Status:              coreauth.StatusActive,
			ProxyURL:            strings.TrimSpace(entry.ProxyURL),
			Attributes:          attrs,
			Metadata:            metadata,
			CreatedAt:           now,
			UpdatedAt:           now,
			ProxyConnectionPool: authProxyConnectionPool(entry.ConnectionPool),
		}
		ApplyAuthExcludedModelsMeta(a, entry.ExcludedModels, "apikey")
		if len(a.Metadata) == 0 {
			a.Metadata = nil
		}
		out = append(out, ConfigCredential{Auth: a, Family: a.Provider, Index: i, KeyIndex: -1})
	}
	return out
}

type groupAuthEntry struct {
	apiKey         string
	accountID      string
	weight         *int
	proxyURL       string
	connectionPool *config.ProxyConnectionPoolConfig
	extraAttrs     map[string]string
}

type groupAuthConfig struct {
	family              string
	name                string
	accountID           string
	defaultProviderName string
	idKindPrefix        string
	nameAttrKey         string
	providerKeyFunc     func(string) string
	disabled            bool
	priority            int
	prefix              string
	baseURL             string
	connectionPool      *config.ProxyConnectionPoolConfig
	models              []config.OpenAICompatibilityModel
	headers             map[string]string
	disableCooling      *bool
	requestRetry        *int
	requestScopedErrors []config.RequestScopedErrorRule
	entries             []groupAuthEntry
	fallbackExtraAttrs  map[string]string
}

func (s *ConfigSynthesizer) synthesizeGroupAuths(ctx *SynthesisContext, groups []groupAuthConfig) []ConfigCredential {
	now := ctx.Now
	idGen := ctx.IDGenerator

	out := make([]ConfigCredential, 0)
	for i := range groups {
		group := &groups[i]
		if group.disabled {
			continue
		}
		prefix := strings.TrimSpace(group.prefix)
		providerName := strings.ToLower(strings.TrimSpace(group.name))
		if providerName == "" {
			providerName = group.defaultProviderName
		}
		internalProviderKey := group.providerKeyFunc(providerName)
		base := strings.TrimSpace(group.baseURL)
		idKind := fmt.Sprintf("%s:%s", group.idKindPrefix, providerName)
		modelsHash := diff.ComputeOpenAICompatModelsHash(group.models)

		buildAuth := func(entry *groupAuthEntry) *coreauth.Auth {
			var key, proxyURL string
			var entryPool *config.ProxyConnectionPoolConfig
			var idParts []string
			if entry != nil {
				key = strings.TrimSpace(entry.apiKey)
				proxyURL = strings.TrimSpace(entry.proxyURL)
				entryPool = entry.connectionPool
				idParts = []string{key, base, proxyURL}
			} else {
				idParts = []string{base}
			}
			effectivePool := mergeConnectionPool(group.connectionPool, entryPool)
			if poolID := config.FormatConnectionPoolDedupID(effectivePool); poolID != "" {
				idParts = append(idParts, poolID)
			}
			id, token := idGen.Next(idKind, idParts...)
			attrs := map[string]string{
				"source":          fmt.Sprintf("config:%s[%s]", providerName, token),
				"base_url":        base,
				group.nameAttrKey: group.name,
				"provider_key":    internalProviderKey,
				"config_index":    strconv.Itoa(i),
			}
			metadata := map[string]any{}
			if group.disableCooling != nil {
				metadata["disable_cooling"] = *group.disableCooling
			}
			addRequestRetryToMetadata(group.requestRetry, metadata)
			addRequestScopedErrorsToMetadata(group.requestScopedErrors, metadata)
			if group.priority != 0 {
				attrs["priority"] = strconv.Itoa(group.priority)
			}
			accountID := strings.TrimSpace(group.accountID)
			if entry != nil {
				if v := strings.TrimSpace(entry.accountID); v != "" {
					accountID = v
				}
				credentials.ApplyWeight(entry.weight, attrs)
				if key != "" {
					attrs["api_key"] = key
				}
				for k, v := range entry.extraAttrs {
					attrs[k] = v
				}
			} else {
				for k, v := range group.fallbackExtraAttrs {
					attrs[k] = v
				}
			}
			credentials.ApplyAccountID(accountID, attrs)
			if modelsHash != "" {
				attrs["models_hash"] = modelsHash
			}
			addConfigHeadersToAttrs(group.headers, attrs)
			a := &coreauth.Auth{
				ID:                  id,
				Provider:            internalProviderKey,
				Label:               group.name,
				Prefix:              prefix,
				Status:              coreauth.StatusActive,
				ProxyURL:            proxyURL,
				Attributes:          attrs,
				Metadata:            metadata,
				CreatedAt:           now,
				UpdatedAt:           now,
				ProxyConnectionPool: authProxyConnectionPool(effectivePool),
			}
			if len(a.Metadata) == 0 {
				a.Metadata = nil
			}
			return a
		}

		if len(group.entries) > 0 {
			for j := range group.entries {
				out = append(out, ConfigCredential{Auth: buildAuth(&group.entries[j]), Family: group.family, Index: i, KeyIndex: j})
			}
			continue
		}
		out = append(out, ConfigCredential{Auth: buildAuth(nil), Family: group.family, Index: i, KeyIndex: -1})
	}
	return out
}

// synthesizeOpenAICompat creates Auth entries for OpenAI-compatible providers.
func (s *ConfigSynthesizer) synthesizeOpenAICompat(ctx *SynthesisContext) []ConfigCredential {
	compatList := ctx.Config.OpenAICompatibility
	groups := make([]groupAuthConfig, len(compatList))
	for i := range compatList {
		compat := &compatList[i]
		entries := make([]groupAuthEntry, len(compat.APIKeyEntries))
		for j := range compat.APIKeyEntries {
			entry := &compat.APIKeyEntries[j]
			entries[j] = groupAuthEntry{
				apiKey:         entry.APIKey,
				accountID:      entry.AccountID,
				weight:         entry.Weight,
				proxyURL:       entry.ProxyURL,
				connectionPool: entry.ConnectionPool,
			}
		}
		groups[i] = groupAuthConfig{
			family:              "openai-compatibility",
			name:                compat.Name,
			accountID:           compat.AccountID,
			defaultProviderName: "openai-compatibility",
			idKindPrefix:        "openai-compatibility",
			nameAttrKey:         "compat_name",
			providerKeyFunc:     util.OpenAICompatibleProviderKey,
			disabled:            compat.Disabled,
			priority:            compat.Priority,
			prefix:              compat.Prefix,
			baseURL:             compat.BaseURL,
			connectionPool:      compat.ConnectionPool,
			models:              compat.Models,
			headers:             compat.Headers,
			disableCooling:      compat.DisableCooling,
			requestRetry:        compat.RequestRetry,
			requestScopedErrors: compat.RequestScopedErrors,
			entries:             entries,
		}
	}
	return s.synthesizeGroupAuths(ctx, groups)
}

// synthesizeOpenAIChatResponses creates Auth entries for OpenAI Chat-to-Responses providers.
func (s *ConfigSynthesizer) synthesizeOpenAIChatResponses(ctx *SynthesisContext) []ConfigCredential {
	list := ctx.Config.OpenAIChatResponses
	groups := make([]groupAuthConfig, len(list))
	for i := range list {
		group := &list[i]
		entries := make([]groupAuthEntry, len(group.APIKeyEntries))
		for j := range group.APIKeyEntries {
			entry := &group.APIKeyEntries[j]
			resolvedWS := group.Websockets
			if entry.Websockets != nil {
				resolvedWS = *entry.Websockets
			}
			entries[j] = groupAuthEntry{
				apiKey:         entry.APIKey,
				weight:         entry.Weight,
				proxyURL:       entry.ProxyURL,
				connectionPool: entry.ConnectionPool,
				extraAttrs: map[string]string{
					"websockets": strconv.FormatBool(resolvedWS),
				},
			}
		}
		groups[i] = groupAuthConfig{
			family:              constant.OpenAIChatResponses,
			name:                group.Name,
			defaultProviderName: constant.OpenAIChatResponses,
			idKindPrefix:        constant.OpenAIChatResponses,
			nameAttrKey:         "responses_name",
			providerKeyFunc:     util.OpenAIChatResponsesProviderKey,
			disabled:            group.Disabled,
			priority:            group.Priority,
			prefix:              group.Prefix,
			baseURL:             group.BaseURL,
			connectionPool:      group.ConnectionPool,
			models:              group.Models,
			headers:             group.Headers,
			disableCooling:      group.DisableCooling,
			requestRetry:        group.RequestRetry,
			requestScopedErrors: group.RequestScopedErrors,
			entries:             entries,
			fallbackExtraAttrs: map[string]string{
				"websockets": strconv.FormatBool(group.Websockets),
			},
		}
	}
	return s.synthesizeGroupAuths(ctx, groups)
}

// synthesizeVertexCompat creates Auth entries for Vertex-compatible providers.
func (s *ConfigSynthesizer) synthesizeVertexCompat(ctx *SynthesisContext) []ConfigCredential {
	cfg := ctx.Config
	now := ctx.Now
	idGen := ctx.IDGenerator

	out := make([]ConfigCredential, 0, len(cfg.VertexCompatAPIKey))
	for i := range cfg.VertexCompatAPIKey {
		compat := &cfg.VertexCompatAPIKey[i]
		providerName := "vertex"
		base := strings.TrimSpace(compat.BaseURL)

		key := strings.TrimSpace(compat.APIKey)
		prefix := strings.TrimSpace(compat.Prefix)
		proxyURL := strings.TrimSpace(compat.ProxyURL)
		idKind := "vertex:apikey"
		idParts := []string{key, base, proxyURL}
		if poolID := config.FormatConnectionPoolDedupID(compat.ConnectionPool); poolID != "" {
			idParts = append(idParts, poolID)
		}
		id, token := idGen.Next(idKind, idParts...)
		attrs := map[string]string{
			"source":       fmt.Sprintf("config:vertex-apikey[%s]", token),
			"base_url":     base,
			"provider_key": providerName,
			"config_index": strconv.Itoa(i),
		}
		if compat.Priority != 0 {
			attrs["priority"] = strconv.Itoa(compat.Priority)
		}
		credentials.ApplyAccountID(compat.AccountID, attrs)
		credentials.ApplyWeight(compat.Weight, attrs)
		if key != "" {
			attrs["api_key"] = key
		}
		if hash := diff.ComputeVertexCompatModelsHash(compat.Models); hash != "" {
			attrs["models_hash"] = hash
		}
		credentials.ApplyVertexAttributes(*compat, attrs)
		addConfigHeadersToAttrs(compat.Headers, attrs)
		metadata := map[string]any{}
		if compat.DisableCooling != nil {
			metadata["disable_cooling"] = *compat.DisableCooling
		}
		addRequestRetryToMetadata(compat.RequestRetry, metadata)
		addRequestScopedErrorsToMetadata(compat.RequestScopedErrors, metadata)
		a := &coreauth.Auth{
			ID:         id,
			Provider:   providerName,
			Label:      "vertex-apikey",
			Prefix:     prefix,
			Status:     coreauth.StatusActive,
			ProxyURL:   proxyURL,
			Attributes: attrs,
			Metadata:   metadata,
			CreatedAt:  now,
			UpdatedAt:  now,

			ProxyConnectionPool: authProxyConnectionPool(compat.ConnectionPool),
		}
		ApplyAuthExcludedModelsMeta(a, compat.ExcludedModels, "apikey")
		if len(a.Metadata) == 0 {
			a.Metadata = nil
		}
		out = append(out, ConfigCredential{Auth: a, Family: a.Provider, Index: i, KeyIndex: -1})
	}
	return out
}
