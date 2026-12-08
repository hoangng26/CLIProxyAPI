# LiteLLM Native Provider Design (v8 Architecture + Management Center)

**Date:** 2026-12-08  
**Status:** Draft — awaiting user spec review  
**Repositories:**
- Backend: `CLIProxyAPI` (`github.com/router-for-me/CLIProxyAPI/v8`), targeting `main` (`81d7c1353`)
- Frontend: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`, targeting `main` (`d4c948e9`, `v1.29.5`)
- References (behavior/UI): `/Users/MAC/Workspace/CLIProxyAPI` (`worktree-feat+litellm-upstream-provider`) & `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center` (`feature/litellm-provider`)

---

## 1. Purpose & Success Criteria

Add `litellm` as a first-class named multi-key upstream provider on the v8 CLIProxyAPI backend and v8 Management Center UI, forwarding native OpenAI Chat Completions, OpenAI Responses, and Anthropic Messages requests directly to a LiteLLM Proxy instance while strictly adhering to v8 architecture and `AGENTS.md` conventions.

### Goals
1. **v8 named multi-key provider groups (`api-keys.litellm`):** Configure named LiteLLM Proxy blocks with shared settings, explicit static model aliases/thinking/modalities, `excluded-models`, `connection-pool`, and a `keys` list (`api-key`, `weight`, `proxy-url`, `connection-pool`), synthesizing one runtime `Auth` per key (or one keyless `Auth` when `keys` is empty) under `litellm-<lowercase-name>`.
2. **3-format native protocol passthrough (stream & non-stream):** Forward OpenAI Chat Completions (`openai` → `/v1/chat/completions`), OpenAI Responses (`openai-response` → `/v1/responses`), and Anthropic Messages (`claude` → `/v1/messages`) natively without cross-protocol translation, plus `CountTokens` for OpenAI Chat Completions.
3. **Normalized `base-url` resolution:** Accept both root URLs (`https://litellm.example.com`) and `/v1`-suffixed URLs (`https://litellm.example.com/v1`), stripping trailing `/` and `/v1` during normalization so upstream paths resolve cleanly to `.../v1/chat/completions`, `.../v1/responses`, and `.../v1/messages`.
4. **Management Center (`v1.29.5`) parity:** Add `litellm` as a first-class named multi-key provider brand (`supportsApiKeyEntries: true`, `supportsTestModel: true`), including `/v1/models` discovery in the drawer, per-key `POST .../v1/chat/completions` connectivity checks, routing member support, and the LiteLLM logo.
5. **Strict `AGENTS.md` compliance:** Zero `tidwall/{gjson,sjson}` or stdlib `encoding/json`, `encoding/base64`, `regexp` in new/modified Go files; single-exit `*ojson.Doc` mutation; user `payload` rules applied once as the final semantic barrier; helpers under `internal/runtime/executor/helps/`; zero post-connect network timeouts; zero edits to deprecated `/v0/management` endpoints.

### Non-Goals
- Cross-protocol translation (e.g., Gemini, Google Interactions, or translating between OpenAI and Claude formats).
- Adding a global managed model catalog (`models.*-catalog`); models are configured per provider group and optionally imported in the UI drawer via `/v1/models` discovery.
- WebSocket transport or image generation endpoints.
- Modifying deprecated `/v0/management` routes (`internal/api/handlers/management/config_lists.go`).
- Adding new TUI `keys_tab` editors.

---

## 2. Configuration, v8 Schema, Auth Synthesis & Management API

### 2.1 v8 YAML / JSON Schema (`api-keys.litellm`)
```yaml
api-keys:
  litellm:
    - name: litellm-primary
      base-url: "https://litellm.example.com" # or https://litellm.example.com/v1 (normalized to root)
      prefix: ""
      priority: 0
      disabled: false
      disable-cooling: false
      request-retry: -1
      request-scoped-errors: []
      connection-pool: {}
      headers: {}
      excluded-models: []
      models:
        - name: "gpt-4o"
          alias: "litellm-gpt-4o"
          display-name: "GPT-4o (LiteLLM)"
          max-context-length: 128000
          force-mapping: false
          input-modalities: ["text", "image"]
          output-modalities: ["text"]
          is-compat: false
          thinking:
            levels: ["low", "medium", "high"]
      keys:
        - api-key: "sk-litellm-..."
          weight: 1
          proxy-url: ""
          connection-pool: {}
```

### 2.2 Internal Config & v8 Boundary Mapping
- **Constant (`internal/constant/constant.go`):** Add `LiteLLM = "litellm"`.
- **Provider Key (`internal/util/provider.go`):**
  - Add `LiteLLMProviderKey(name string) string` returning `"litellm-" + strings.ToLower(strings.TrimSpace(name))` (or `"litellm"` when empty).
  - Update `ResolveProviderDisplayName` / `ParseProviderName` helpers so `litellm-*` resolves cleanly.
- **Types (`internal/config/config_types.go`, `internal/config/config.go`, `sdk/config/config.go`):**
  - Add `LiteLLM []LiteLLMProvider` (`yaml:"litellm" json:"litellm"`) to `Config` (and re-export in `sdk/config/config.go`).
  - Define `LiteLLMProvider` reusing `OpenAICompatibilityAPIKey` (`APIKey`, `Weight`, `ProxyURL`, `ConnectionPool`) and `OpenAICompatibilityModel` (`Name`, `Alias`, `DisplayName`, `MaxContextLength`, `ForceMapping`, `InputModalities`, `OutputModalities`, `IsCompat`, `Thinking`), with fields:
    - `Name`, `Priority`, `Disabled`, `Prefix`, `BaseURL`, `APIKeyEntries []OpenAICompatibilityAPIKey`, `ConnectionPool *ProxyConnectionPoolConfig`, `Models []OpenAICompatibilityModel`, `Headers map[string]string`, `ExcludedModels []string`, `DisableCooling *bool`, `RequestRetry *int`, `RequestScopedErrors []RequestScopedErrorRule`.
- **v8 Key Family Registration (`internal/config/config_v8.go`, `config_yaml.go`, `parse.go`, `weight.go`, `clone.go`):**
  - Register `{"litellm", "litellm"}` in `v8KeyFamilies`.
  - Handle `"litellm"` identically to `"openai-compatibility"` in `expandV8Groups` / `groupLegacyKeys` (`keys` in v8 YAML/JSON ↔ `api-key-entries` in `Config`, stripping `auth_index`/`auth-index` on write, validating weight bounds `1..1_000_000`, secret redaction/archiving), and in YAML comment/style preservation and deep cloning.
- **Normalization & Validation (`internal/config/config_normalization.go`, `config_load.go`):**
  - `ValidateLiteLLMProviders()`: reject entries with empty `name`, case-insensitive duplicate `name`, or invalid/non-HTTP(S) `base-url` (empty host or unsupported scheme).
  - `SanitizeLiteLLM()`: trim `name`, `base-url`, `prefix`, `api-key`, `proxy-url`; normalize `base-url` by stripping trailing `/` and trailing `/v1` (case-insensitive); normalize `headers`, `models`, `excluded-models`, `connection-pool`, and `request-scoped-errors`; preserve keyless entries (`keys: []` or empty `api-key` when `base-url` is valid), matching `openai-compatibility`.
- **Documentation (`config.example.yaml`):** Document `api-keys.litellm` alongside `api-keys.openai-compatibility`.

### 2.3 Watcher, Synthesizer & Management API (v8 Only)
- **Synthesizer (`internal/watcher/synthesizer/config.go` & `litellm.go`):**
  - Skip groups with `Disabled: true`.
  - Synthesize one `*coreauth.Auth` per `APIKeyEntries` element (or one keyless `Auth` when `APIKeyEntries` is empty) with:
    - `Provider: util.LiteLLMProviderKey(group.Name)`
    - `Label: group.Name`, `Prefix: group.Prefix`, `ProxyURL: entry.ProxyURL`, `ProxyConnectionPool: mergedGroupAndKeyPool`
    - `Attributes`: `source`, `base_url`, `compat_name` (`group.Name`), `provider_key` (`util.LiteLLMProviderKey(group.Name)`), `config_index`, `api_key` (when non-empty), `priority`, `weight`, `models_hash`, `header:*`
    - `Metadata`: `disable_cooling`, `request_retry`, `request_scoped_errors`
- **Diff & Reload (`internal/watcher/diff/config_diff.go`, `internal/watcher/clients.go`, `internal/api/server_reload.go`):**
  - Compute diffs for `cfg.LiteLLM` so config reloads refresh affected auths cleanly, and log active LiteLLM key counts.
- **v8 Management Helpers (`internal/api/handlers/management/`):**
  - `/v8/management/config/api-keys/litellm` (`GET`, `PUT`, `PATCH`, `DELETE`, ETag, secret redaction/preservation) works automatically via the v8 config handler.
  - `config_auth_index.go`: index `litellm` keys and keyless groups identically to `openai-compatibility`.
  - `api_tools.go`: resolve credentials for `litellm` auths during `/api-call` (`Bearer $TOKEN$` injection when `api_key` is present).
  - Do **not** modify `/v0/management` routes (`config_lists.go`).

---

## 3. Runtime Executor, Routing & Payload Barrier

### 3.1 SDK Wiring & Model Routing (`sdk/cliproxy/` & `sdk/cliproxy/auth/`)
- **Executor Registration (`sdk/cliproxy/service_executors.go`):**
  - Add `liteLLMRegistrationCache` parallel to `openAICompatibilityRegistrationCache`, binding `executor.NewLiteLLMExecutor(entry.providerKey, cfg)` for each active `litellm-<lowercase-name>` auth.
  - Keep Home-mode and `pluginHostHasAuthProvider` checks isolated.
- **Model Registration (`sdk/cliproxy/service_models.go`, `providers.go`, `types.go`):**
  - Register per-auth static models with `Type: "litellm"`, applying `alias`, `display-name`, `max-context-length`, `input-modalities`, `output-modalities`, `thinking`, `is-compat`, `excluded-models`, and `prefix`.
- **Auth Helpers (`sdk/cliproxy/auth/conductor_models.go`, `api_key_model_capabilities.go`, `conductor_request_scoped_errors.go`):**
  - Resolve upstream model names/pools, `force-mapping`, and per-auth `request-scoped-errors` for `litellm-*` providers.

### 3.2 `LiteLLMExecutor` (`internal/runtime/executor/litellm_executor*.go` & `helps/litellm.go`)
- **File layout (`AGENTS.md` compliant):**
  - `internal/runtime/executor/litellm_executor.go`: `LiteLLMExecutor`, `Identifier()` (returns bound `litellm-<lowercase-name>`, defaulting to `"litellm"`), `RequestToFormat()`, `PrepareRequest()`, `HttpRequest()`, `Refresh()`.
  - `internal/runtime/executor/litellm_executor_request.go`: native request preparation (`*ojson.Doc` single-exit mutation, upstream model rewrite, thinking application, final `PayloadFinalizer` barrier).
  - `internal/runtime/executor/litellm_executor_execute.go`: non-streaming `Execute()` and `CountTokens()`.
  - `internal/runtime/executor/litellm_executor_stream.go`: streaming `ExecuteStream()`.
  - `internal/runtime/executor/helps/litellm.go`: stateless helpers for base URL normalization, native protocol path resolution, and `force-mapping` response model rewriting using `github.com/MoeForge/moego/ojson`.
- **Protocol Passthrough (`RequestToFormat`):**
  - `sdktranslator.FormatOpenAI` → `FormatOpenAI` (`/v1/chat/completions`)
  - `sdktranslator.FormatOpenAIResponse` → `FormatOpenAIResponse` (`/v1/responses`)
  - `sdktranslator.FormatClaude` → `FormatClaude` (`/v1/messages`)
  - Any other format returns `""` (and `Execute`/`ExecuteStream` return an unsupported-format error).
- **Request Preparation & Final Payload Barrier:**
  - Parse `req.Payload` once with `ojson.NewDoc`.
  - Rewrite `"model"` to the resolved upstream model name when `"model"` exists.
  - Apply thinking configuration (`helps.ApplyRequestThinkingDoc` / `thinking.ApplyThinking`) on the `*ojson.Doc`.
  - Evaluate user `payload` rules (`helps.ApplyPayloadConfigWithRequestDoc` / `ApplyPayloadConfigWithRequest`) **once as the final semantic barrier**, then serialize once with `doc.Bytes()`.
  - Use only `github.com/MoeForge/moego/{json,ojson,base64,regexp}` — zero `tidwall/*` or stdlib `encoding/json` / `regexp`.
- **Execution, Streaming, Usage & Error Handling:**
  - Set `Content-Type: application/json`, `User-Agent: cli-proxy-litellm`, `Authorization: Bearer <api_key>` (when `api_key` is non-empty), custom group `headers`, and allowed client headers.
  - Execute via `helps.NewProxyAwareHTTPClient` with zero post-connect network timeouts.
  - Parse usage with `helps.ParseClaudeUsage` for `FormatClaude` and `helps.ParseOpenAIUsage` for OpenAI formats; support `force-mapping` rewriting of response `model` back to the requested alias when configured.
  - `CountTokens()` computes OpenAI chat token counts via `helps.TokenizerForModel` + `helps.CountOpenAIChatTokens` for `FormatOpenAI`, and returns `501 Not Implemented` (`statusErr`) for unsupported formats.
  - Non-2xx upstream responses return typed `statusErr` so conductor cooldown, retry, and `request-scoped-errors` rules apply uniformly.

---

## 4. Management Center Frontend (`Cli-Proxy-API-Management-Center`)

1. **v8 API, Store & Routing Types:**
   - Add `'litellm'` to `NamedOpenAIProviderFamily` and `ProviderFamily` (`src/services/api/providers.ts`), `ProviderBrand` and `ProviderResourceSelector` (`src/features/providers/types.ts`), `Config` (`src/types/config.ts`), `ProviderSource` (`src/types/provider.ts`), `ROUTING_*` (`src/types/routing.ts`), and `useConfigStore.ts`.
   - Wire `api-keys.litellm` in `src/services/api/transformers.ts` (v8 `keys` ↔ `apiKeyEntries`, `connection-pool`, `excluded-models`, `models`, `headers`, `prefix`, `priority`, `disabled`, `disable-cooling`, `request-retry`, `request-scoped-errors`), `src/services/api/routing.ts`, and `src/features/routing/components/MemberCard.tsx`.

2. **Workbench, Form, Brand Logo & i18n:**
   - Register `'litellm'` in `descriptors.ts`, `adapters.ts`, `useProviderWorkbench.ts`, `resourceView.ts`, `ProviderPicker.tsx`, `ResourceCard.tsx`, `ResourceDetailView.tsx`, `BaseProviderForm.tsx`, and dashboard display labels (`src/features/dashboard/utils.ts`, `useDashboardOverview.ts`).
   - Reuse the named multi-key form (`supportsApiKeyEntries: true`, `supportsTestModel: true`, `connectionPool`, `excludedModels`, keyless `keys: []` support).
   - Port `src/assets/icons/litellm.jpg` into `src/features/providers/brandLogos.ts` and add LiteLLM strings to `src/i18n/locales/{en,vi,zh-CN,zh-TW,ko,ru,tr}.json`.

3. **URL Helpers, Model Discovery & Connectivity Test:**
   - In `src/components/providers/utils.ts`, add LiteLLM root URL normalization (stripping trailing `/` and `/v1`) and endpoint builders for `/v1/models` and `/v1/chat/completions`.
   - In `useModelDiscovery.ts` and `useConnectivityTest.ts`, support `'litellm'` for in-drawer `/v1/models` discovery and per-key `POST .../v1/chat/completions` connectivity checks (including keyless entries via `/api-call`).

---

## 5. Verification Strategy

### Backend (`CLIProxyAPI`)
- Config/v8 unit tests: `api-keys.litellm` round-trip (`keys` ↔ `api-key-entries`), weight bounds, secret redaction, `/v1` `base-url` normalization, invalid URL/duplicate name rejection, keyless group preservation.
- Watcher/synthesizer/management tests: keyed and keyless `Auth` synthesis, `connection-pool` merge, config diffing, `auth_index` lookup, `/api-call` credential injection.
- Executor/SDK tests: `liteLLMRegistrationCache` binding, static model registration + `excluded-models` + `prefix`, native passthrough for all 3 formats (stream & non-stream), `force-mapping`, `PayloadFinalizer` final-barrier ordering, `CountTokens`, and `statusErr` propagation.
- Required commands: `gofmt -w .`, `go test ./...`, `go build -o test-output ./cmd/server && rm test-output`.

### Frontend (`Cli-Proxy-API-Management-Center`)
- Unit tests (`tests/litellmProvider.test.ts`): v8 `api-keys.litellm` normalization/serialization, keyless entries, `/v1` URL normalization, discovery/connectivity endpoint construction, and routing member mapping.
- Build & test verification: `bun test` and `bun run build`.
