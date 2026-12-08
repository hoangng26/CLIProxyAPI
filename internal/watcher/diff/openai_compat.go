package diff

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

// DiffLiteLLM produces human-readable change descriptions for LiteLLM providers.
func DiffLiteLLM(oldList, newList []config.LiteLLMProvider) []string {
	toCompat := func(list []config.LiteLLMProvider) []config.OpenAICompatibility {
		out := make([]config.OpenAICompatibility, len(list))
		for i := range list {
			item := list[i]
			out[i] = config.OpenAICompatibility{
				Name:                item.Name,
				Priority:            item.Priority,
				Disabled:            item.Disabled,
				Prefix:              item.Prefix,
				BaseURL:             item.BaseURL,
				APIKeyEntries:       item.APIKeyEntries,
				ConnectionPool:      item.ConnectionPool,
				Models:              item.Models,
				Headers:             item.Headers,
				DisableCooling:      item.DisableCooling,
				RequestRetry:        item.RequestRetry,
				RequestScopedErrors: item.RequestScopedErrors,
			}
		}
		return out
	}
	return DiffOpenAICompatibility(toCompat(oldList), toCompat(newList))
}

type providerGroupSummary struct {
	name          string
	baseURL       string
	models        []config.OpenAICompatibilityModel
	headers       map[string]string
	apiKeys       []string
	keyPools      []*config.ProxyConnectionPoolConfig
	groupPool     *config.ProxyConnectionPoolConfig
	fallbackLabel string
}

func openAICompatSummary(entry config.OpenAICompatibility) providerGroupSummary {
	apiKeys := make([]string, len(entry.APIKeyEntries))
	keyPools := make([]*config.ProxyConnectionPoolConfig, len(entry.APIKeyEntries))
	for i := range entry.APIKeyEntries {
		apiKeys[i] = entry.APIKeyEntries[i].APIKey
		keyPools[i] = entry.APIKeyEntries[i].ConnectionPool
	}
	return providerGroupSummary{
		name:          entry.Name,
		baseURL:       entry.BaseURL,
		models:        entry.Models,
		headers:       entry.Headers,
		apiKeys:       apiKeys,
		keyPools:      keyPools,
		groupPool:     entry.ConnectionPool,
		fallbackLabel: "compat-",
	}
}

func openAIChatResponsesSummary(entry config.OpenAIChatResponses) providerGroupSummary {
	apiKeys := make([]string, len(entry.APIKeyEntries))
	keyPools := make([]*config.ProxyConnectionPoolConfig, len(entry.APIKeyEntries))
	for i := range entry.APIKeyEntries {
		apiKeys[i] = entry.APIKeyEntries[i].APIKey
		keyPools[i] = entry.APIKeyEntries[i].ConnectionPool
	}
	return providerGroupSummary{
		name:          entry.Name,
		baseURL:       entry.BaseURL,
		models:        entry.Models,
		headers:       entry.Headers,
		apiKeys:       apiKeys,
		keyPools:      keyPools,
		groupPool:     entry.ConnectionPool,
		fallbackLabel: "chat-responses-",
	}
}

func diffProviderGroups[T any](
	oldList, newList []T,
	toSummary func(T) providerGroupSummary,
	describeUpdate func(T, T) string,
) []string {
	type indexedEntry struct {
		raw     T
		summary providerGroupSummary
		label   string
	}

	buildMap := func(list []T) map[string]indexedEntry {
		m := make(map[string]indexedEntry, len(list))
		for idx, entry := range list {
			summary := toSummary(entry)
			key, label := uniqueProviderGroupKey(m, summary, idx)
			m[key] = indexedEntry{raw: entry, summary: summary, label: label}
		}
		return m
	}

	oldMap := buildMap(oldList)
	newMap := buildMap(newList)

	keySet := make(map[string]struct{}, len(oldMap)+len(newMap))
	for key := range oldMap {
		keySet[key] = struct{}{}
	}
	for key := range newMap {
		keySet[key] = struct{}{}
	}
	orderedKeys := make([]string, 0, len(keySet))
	for key := range keySet {
		orderedKeys = append(orderedKeys, key)
	}
	sort.Strings(orderedKeys)

	changes := make([]string, 0)
	for _, key := range orderedKeys {
		oldItem, oldOk := oldMap[key]
		newItem, newOk := newMap[key]
		label := oldItem.label
		if label == "" {
			label = newItem.label
		}
		switch {
		case !oldOk:
			changes = append(changes, fmt.Sprintf("provider added: %s (api-keys=%d, models=%d)", label, countNonEmptyAPIKeys(newItem.summary.apiKeys), countOpenAIModels(newItem.summary.models)))
		case !newOk:
			changes = append(changes, fmt.Sprintf("provider removed: %s (api-keys=%d, models=%d)", label, countNonEmptyAPIKeys(oldItem.summary.apiKeys), countOpenAIModels(oldItem.summary.models)))
		default:
			if detail := describeUpdate(oldItem.raw, newItem.raw); detail != "" {
				changes = append(changes, fmt.Sprintf("provider updated: %s %s", label, detail))
			}
		}
	}
	return changes
}

// DiffOpenAICompatibility produces human-readable change descriptions.
func DiffOpenAICompatibility(oldList, newList []config.OpenAICompatibility) []string {
	return diffProviderGroups(oldList, newList, openAICompatSummary, describeOpenAICompatibilityUpdate)
}

// DiffOpenAIChatResponses produces human-readable change descriptions for OpenAI Chat-to-Responses providers.
func DiffOpenAIChatResponses(oldList, newList []config.OpenAIChatResponses) []string {
	return diffProviderGroups(oldList, newList, openAIChatResponsesSummary, describeOpenAIChatResponsesUpdate)
}

func uniqueProviderGroupKey[V any](existing map[string]V, summary providerGroupSummary, index int) (string, string) {
	key, label := providerGroupKey(summary, index)
	baseKey := key
	for duplicateIndex := 1; ; duplicateIndex++ {
		if _, exists := existing[key]; !exists {
			return key, label
		}
		key = fmt.Sprintf("duplicate:%s:%d", baseKey, duplicateIndex)
	}
}

func describeOpenAICompatibilityUpdate(oldEntry, newEntry config.OpenAICompatibility) string {
	oldSummary := openAICompatSummary(oldEntry)
	newSummary := openAICompatSummary(newEntry)
	oldKeyCount := countNonEmptyAPIKeys(oldSummary.apiKeys)
	newKeyCount := countNonEmptyAPIKeys(newSummary.apiKeys)
	oldModelCount := countOpenAIModels(oldEntry.Models)
	newModelCount := countOpenAIModels(newEntry.Models)
	details := make([]string, 0, 3)
	if oldEntry.Disabled != newEntry.Disabled {
		details = append(details, fmt.Sprintf("disabled %t -> %t", oldEntry.Disabled, newEntry.Disabled))
	}
	if oldEntry.SupportPromptCacheKey != newEntry.SupportPromptCacheKey {
		details = append(details, fmt.Sprintf("support-prompt-cache-key %t -> %t", oldEntry.SupportPromptCacheKey, newEntry.SupportPromptCacheKey))
	}
	if !optionalBoolEqual(oldEntry.DisableCooling, newEntry.DisableCooling) {
		details = append(details, fmt.Sprintf("disable-cooling %s -> %s", formatOptionalBool(oldEntry.DisableCooling), formatOptionalBool(newEntry.DisableCooling)))
	}
	if !optionalIntEqual(oldEntry.RequestRetry, newEntry.RequestRetry) {
		details = append(details, fmt.Sprintf("request-retry %s -> %s", formatOptionalInt(oldEntry.RequestRetry), formatOptionalInt(newEntry.RequestRetry)))
	}
	if oldKeyCount != newKeyCount {
		details = append(details, fmt.Sprintf("api-keys %d -> %d", oldKeyCount, newKeyCount))
	}
	if oldModelCount != newModelCount {
		details = append(details, fmt.Sprintf("models %d -> %d", oldModelCount, newModelCount))
	}
	if !equalStringMap(oldEntry.Headers, newEntry.Headers) {
		details = append(details, "headers updated")
	}
	if openAICompatAccountIDChanged(oldEntry, newEntry) {
		details = append(details, "account-id updated")
	}
	if openAICompatConnectionPoolChanged(oldEntry, newEntry) {
		details = append(details, "connection-pool updated")
	}
	if len(details) == 0 {
		return ""
	}
	return "(" + strings.Join(details, ", ") + ")"
}

func openAICompatAccountIDChanged(oldEntry, newEntry config.OpenAICompatibility) bool {
	if strings.TrimSpace(oldEntry.AccountID) != strings.TrimSpace(newEntry.AccountID) {
		return true
	}
	if len(oldEntry.APIKeyEntries) != len(newEntry.APIKeyEntries) {
		for _, item := range oldEntry.APIKeyEntries {
			if strings.TrimSpace(item.AccountID) != "" {
				return true
			}
		}
		for _, item := range newEntry.APIKeyEntries {
			if strings.TrimSpace(item.AccountID) != "" {
				return true
			}
		}
		return false
	}
	for i := range oldEntry.APIKeyEntries {
		if strings.TrimSpace(oldEntry.APIKeyEntries[i].AccountID) != strings.TrimSpace(newEntry.APIKeyEntries[i].AccountID) {
			return true
		}
	}
	return false
}

func openAICompatConnectionPoolChanged(oldEntry, newEntry config.OpenAICompatibility) bool {
	if !connectionPoolConfigEqual(oldEntry.ConnectionPool, newEntry.ConnectionPool) {
		return true
	}
	if len(oldEntry.APIKeyEntries) != len(newEntry.APIKeyEntries) {
		for _, item := range oldEntry.APIKeyEntries {
			if item.ConnectionPool != nil {
				return true
			}
		}
		for _, item := range newEntry.APIKeyEntries {
			if item.ConnectionPool != nil {
				return true
			}
		}
		return false
	}
	for i := range oldEntry.APIKeyEntries {
		if !connectionPoolConfigEqual(oldEntry.APIKeyEntries[i].ConnectionPool, newEntry.APIKeyEntries[i].ConnectionPool) {
			return true
		}
	}
	return false
}

func describeOpenAIChatResponsesUpdate(oldEntry, newEntry config.OpenAIChatResponses) string {
	oldSummary := openAIChatResponsesSummary(oldEntry)
	newSummary := openAIChatResponsesSummary(newEntry)
	oldKeyCount := countNonEmptyAPIKeys(oldSummary.apiKeys)
	newKeyCount := countNonEmptyAPIKeys(newSummary.apiKeys)
	oldModelCount := countOpenAIModels(oldEntry.Models)
	newModelCount := countOpenAIModels(newEntry.Models)
	details := make([]string, 0, 6)
	if oldEntry.Disabled != newEntry.Disabled {
		details = append(details, fmt.Sprintf("disabled %t -> %t", oldEntry.Disabled, newEntry.Disabled))
	}
	if oldEntry.Priority != newEntry.Priority {
		details = append(details, fmt.Sprintf("priority %d -> %d", oldEntry.Priority, newEntry.Priority))
	}
	if strings.TrimSpace(oldEntry.Prefix) != strings.TrimSpace(newEntry.Prefix) {
		details = append(details, fmt.Sprintf("prefix %s -> %s", displayOptionalValue(oldEntry.Prefix), displayOptionalValue(newEntry.Prefix)))
	}
	if strings.TrimSpace(oldEntry.BaseURL) != strings.TrimSpace(newEntry.BaseURL) {
		details = append(details, fmt.Sprintf("base-url %s -> %s", formatURL(oldEntry.BaseURL), formatURL(newEntry.BaseURL)))
	}
	if oldEntry.Websockets != newEntry.Websockets {
		details = append(details, fmt.Sprintf("websockets %t -> %t", oldEntry.Websockets, newEntry.Websockets))
	}
	if oldEntry.SupportPromptCacheKey != newEntry.SupportPromptCacheKey {
		details = append(details, fmt.Sprintf("support-prompt-cache-key %t -> %t", oldEntry.SupportPromptCacheKey, newEntry.SupportPromptCacheKey))
	}
	if !optionalBoolEqual(oldEntry.DisableCooling, newEntry.DisableCooling) {
		details = append(details, fmt.Sprintf("disable-cooling %s -> %s", formatOptionalBool(oldEntry.DisableCooling), formatOptionalBool(newEntry.DisableCooling)))
	}
	if !optionalIntEqual(oldEntry.RequestRetry, newEntry.RequestRetry) {
		details = append(details, fmt.Sprintf("request-retry %s -> %s", formatOptionalInt(oldEntry.RequestRetry), formatOptionalInt(newEntry.RequestRetry)))
	}
	switch {
	case oldKeyCount != newKeyCount:
		details = append(details, fmt.Sprintf("api-keys %d -> %d", oldKeyCount, newKeyCount))
	case len(oldEntry.APIKeyEntries) != len(newEntry.APIKeyEntries):
		details = append(details, fmt.Sprintf("api-key-entries %d -> %d", len(oldEntry.APIKeyEntries), len(newEntry.APIKeyEntries)))
	default:
		keyMetaChanged := false
		for i := range oldEntry.APIKeyEntries {
			o := oldEntry.APIKeyEntries[i]
			n := newEntry.APIKeyEntries[i]
			if strings.TrimSpace(o.APIKey) != strings.TrimSpace(n.APIKey) ||
				strings.TrimSpace(o.ProxyURL) != strings.TrimSpace(n.ProxyURL) ||
				!optionalIntEqual(o.Weight, n.Weight) {
				keyMetaChanged = true
			}
			if !optionalBoolEqual(o.Websockets, n.Websockets) {
				details = append(details, fmt.Sprintf("api-key[%d].websockets %s -> %s", i, formatOptionalBool(o.Websockets), formatOptionalBool(n.Websockets)))
			}
		}
		if keyMetaChanged {
			details = append(details, "api-keys updated")
		}
	}
	switch {
	case oldModelCount != newModelCount:
		details = append(details, fmt.Sprintf("models %d -> %d", oldModelCount, newModelCount))
	case ComputeOpenAICompatModelsHash(oldEntry.Models) != ComputeOpenAICompatModelsHash(newEntry.Models):
		details = append(details, "models updated")
	}
	if !equalStringMap(oldEntry.Headers, newEntry.Headers) {
		details = append(details, "headers updated")
	}
	if providerGroupConnectionPoolChanged(oldSummary, newSummary) {
		details = append(details, "connection-pool updated")
	}
	if !equalRequestScopedErrorRules(oldEntry.RequestScopedErrors, newEntry.RequestScopedErrors) {
		details = append(details, fmt.Sprintf("request-scoped-errors updated (%d -> %d entries)", len(oldEntry.RequestScopedErrors), len(newEntry.RequestScopedErrors)))
	}
	if len(details) == 0 {
		return ""
	}
	return "(" + strings.Join(details, ", ") + ")"
}

func providerGroupConnectionPoolChanged(oldEntry, newEntry providerGroupSummary) bool {
	if !connectionPoolConfigEqual(oldEntry.groupPool, newEntry.groupPool) {
		return true
	}
	if len(oldEntry.keyPools) != len(newEntry.keyPools) {
		for _, pool := range oldEntry.keyPools {
			if pool != nil {
				return true
			}
		}
		for _, pool := range newEntry.keyPools {
			if pool != nil {
				return true
			}
		}
		return false
	}
	for i := range oldEntry.keyPools {
		if !connectionPoolConfigEqual(oldEntry.keyPools[i], newEntry.keyPools[i]) {
			return true
		}
	}
	return false
}

func connectionPoolConfigEqual(a, b *config.ProxyConnectionPoolConfig) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return optionalBoolEqual(a.Enabled, b.Enabled) &&
		strings.TrimSpace(a.IdleConnTimeout) == strings.TrimSpace(b.IdleConnTimeout) &&
		optionalIntEqual(a.MaxIdleConnsPerHost, b.MaxIdleConnsPerHost)
}

func countNonEmptyAPIKeys(keys []string) int {
	count := 0
	for _, key := range keys {
		if strings.TrimSpace(key) != "" {
			count++
		}
	}
	return count
}

func countOpenAIModels(models []config.OpenAICompatibilityModel) int {
	count := 0
	for _, model := range models {
		name := strings.TrimSpace(model.Name)
		alias := strings.TrimSpace(model.Alias)
		if name == "" && alias == "" {
			continue
		}
		count++
	}
	return count
}

func openAICompatKey(entry config.OpenAICompatibility, index int) (string, string) {
	return providerGroupKey(openAICompatSummary(entry), index)
}

func providerGroupKey(entry providerGroupSummary, index int) (string, string) {
	name := strings.TrimSpace(entry.name)
	if name != "" {
		return "name:" + name, name
	}
	base := strings.TrimSpace(entry.baseURL)
	if base != "" {
		return "base:" + base, formatURL(base)
	}
	for _, model := range entry.models {
		alias := strings.TrimSpace(model.Alias)
		if alias == "" {
			alias = strings.TrimSpace(model.Name)
		}
		if alias != "" {
			return "alias:" + alias, alias
		}
	}
	sig := providerGroupSignature(entry)
	if sig == "" {
		return fmt.Sprintf("index:%d", index), fmt.Sprintf("entry-%d", index+1)
	}
	short := sig
	if len(short) > 8 {
		short = short[:8]
	}
	prefix := entry.fallbackLabel
	if prefix == "" {
		prefix = "compat-"
	}
	return "sig:" + sig, prefix + short
}

func openAICompatSignature(entry config.OpenAICompatibility) string {
	return providerGroupSignature(openAICompatSummary(entry))
}

func providerGroupSignature(entry providerGroupSummary) string {
	var parts []string

	if v := strings.TrimSpace(entry.name); v != "" {
		parts = append(parts, "name="+strings.ToLower(v))
	}
	if v := strings.TrimSpace(entry.baseURL); v != "" {
		parts = append(parts, "base="+v)
	}

	models := make([]string, 0, len(entry.models))
	for _, model := range entry.models {
		name := strings.TrimSpace(model.Name)
		alias := strings.TrimSpace(model.Alias)
		if name == "" && alias == "" {
			continue
		}
		models = append(models, strings.ToLower(name)+"|"+strings.ToLower(alias)+"|"+strings.TrimSpace(model.DisplayName)+"|"+fmt.Sprintf("image=%t", model.Image))
	}
	if len(models) > 0 {
		sort.Strings(models)
		parts = append(parts, "models="+strings.Join(models, ","))
	}

	if len(entry.headers) > 0 {
		keys := make([]string, 0, len(entry.headers))
		for k := range entry.headers {
			if trimmed := strings.TrimSpace(k); trimmed != "" {
				keys = append(keys, strings.ToLower(trimmed))
			}
		}
		if len(keys) > 0 {
			sort.Strings(keys)
			parts = append(parts, "headers="+strings.Join(keys, ","))
		}
	}

	// Intentionally exclude API key material; only count non-empty entries.
	if count := countNonEmptyAPIKeys(entry.apiKeys); count > 0 {
		parts = append(parts, fmt.Sprintf("api_keys=%d", count))
	}

	if len(parts) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])
}
