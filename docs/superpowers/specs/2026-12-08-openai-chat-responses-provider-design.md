# OpenAI Chat Responses Provider Design (v8 Architecture + Management Center)

**Date:** 2026-12-08  
**Status:** Design approved in chat — awaiting written spec review  
**Repositories:**
- Backend: `/Users/MAC/orca/workspaces/CLIProxyAPI/feature-openai-chat-response-provider` (`github.com/router-for-me/CLIProxyAPI/v8`)
- Frontend: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center` (`main` at `v1.29.5`)
- References (behavior/UI): `/Users/MAC/Workspace/CLIProxyAPI` (`old-main` spec `2026-09-09-openai-chat-responses-provider-design.md` & `openai_chat_responses_executor.go`) and `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center` (`codex/openai-chat-responses-provider-ui`)

---

## 1. Purpose & Success Criteria

Add `openai-chat-responses` as a first-class named multi-key provider on the v8 CLIProxyAPI backend and v8 Management Center UI, routing client requests to upstream OpenAI Responses-compatible endpoints (`/v1/responses` or `/responses`) over HTTP and optional persistent Responses WebSockets.

### Goals
1. **v8 named multi-key provider groups (`api-keys.openai-chat-responses`):** Configure named provider blocks with shared settings, explicit static model aliases/thinking/modalities, `websockets` toggle, and a `keys` list (`api-key`, `weight`, `proxy-url`, `connection-pool`, optional per-key `websockets` override), synthesizing one runtime `Auth` per key (or one keyless `Auth` when `keys` is empty) under `openai-chat-responses-<lowercase-name>`.
2. **Full 5-format client parity (stream & non-stream):** Support incoming OpenAI Chat Completions (`openai`), OpenAI Responses (`openai-response`), Anthropic Messages (`claude`), Gemini (`gemini`), and Google Interactions (`interactions`) clients, plus `CountTokens`.
3. **Flexible `base-url` resolution:** Accept both root URLs (`https://api.openai.com`) and `/v1`-suffixed URLs (`https://api.openai.com/v1` or `https://gateway.example.com/custom/v1`), resolving cleanly to `.../responses` (and `ws://`/`wss://` for WebSockets).
4. **Responses WebSockets transport:** Add `OpenAIChatResponsesAutoExecutor` combining HTTP (`OpenAIChatResponsesExecutor`) and persistent Responses WebSockets (`OpenAIChatResponsesWebsocketsExecutor`) when downstream uses WebSocket and `websockets` is enabled on the selected credential.
5. **Management Center (`v1.29.5`) parity:** Add `openaiChatResponses` as a first-class named multi-key provider brand (`supportsApiKeyEntries: true`, `supportsTestModel: true`, `supportsWebsockets: true`), including remote `/v1/models` discovery in the drawer and per-key `POST .../responses` connectivity checks.
6. **Strict `AGENTS.md` compliance:** Zero `tidwall/{gjson,sjson}` or stdlib `encoding/json`, `encoding/base64`, `regexp` in new/modified Go files; single-exit `*ojson.Doc` mutation; user `payload` rules applied once as the final semantic barrier; helpers under `internal/runtime/executor/helps/`; zero new post-connect network timeouts; zero edits to deprecated `/v0/management` endpoints.

### Non-Goals
- Adding a global managed model catalog (`models.*-catalog`); models are configured per provider group and optionally imported in the UI drawer via `/v1/models` discovery.
- Modifying `openai-compatibility` semantics or mixing `openai-compatibility` and `openai-chat-responses` routing/metrics.
- Adding a server-side Responses session store beyond existing WebSocket session/replay handling.
- Modifying deprecated `/v0/management` routes (`internal/api/handlers/management/config_lists.go`).
- Adding new TUI `keys_tab` editors.

---

## 2. Configuration, v8 Schema, Auth Synthesis & Management API

### 2.1 v8 YAML / JSON Schema (`api-keys.openai-chat-responses`)
```yaml
api-keys:
  openai-chat-responses:
    - name: openai-primary
      base-url: "https://api.openai.com" # or https://api.openai.com/v1
      prefix: ""
      priority: 0
      disabled: false
      disable-cooling: false
      request-retry: -1
      request-scoped-errors: []
      websockets: false                  # group default for Responses WebSockets
      support-prompt-cache-key: false
      connection-pool: {}
      headers: {}
      models:
        - name: "gpt-5"
          alias: "gpt-5"
          display-name: "GPT-5"
          max-context-length: 400000
          input-modalities: ["text", "image"]
          output-modalities: ["text"]
          thinking:
            levels: ["low", "medium", "high"]
      keys:
        - api-key: "sk-..."
          weight: 1
          proxy-url: ""
          websockets: null               # optional per-key override; omitted/null inherits group
          connection-pool: {}
```

### 2.2 Internal Config & v8 Boundary Mapping
- **Constant (`internal/constant/constant.go`):** `OpenAIChatResponses = "openai-chat-responses"`.
- **Provider Key (`internal/util/provider.go`):** Add `OpenAIChatResponsesProviderKey(name string) string` returning `"openai-chat-responses-" + strings.ToLower(strings.TrimSpace(name))` (or `"openai-chat-responses"` when empty), and wire `ResolveProviderDisplayName` / `ParseProviderName` helpers where needed.
- **Types (`internal/config/config_types.go`, `internal/config/config.go`, `sdk/config/config.go`):**
  - Add `OpenAIChatResponses []OpenAIChatResponses` (`yaml:"openai-chat-responses" json:"openai-chat-responses"`) to `Config`.
  - Define `OpenAIChatResponses` mirroring `OpenAICompatibility`:
    - `Name`, `Priority`, `Disabled`, `Prefix`, `BaseURL`, `APIKeyEntries []OpenAIChatResponsesAPIKey`, `ConnectionPool *ProxyConnectionPoolConfig`, `Models []OpenAICompatibilityModel`, `Headers map[string]string`, `SupportPromptCacheKey bool`, `Websockets bool`, `DisableCooling *bool`, `RequestRetry *int`, `RequestScopedErrors []RequestScopedErrorRule`.
  - Define `OpenAIChatResponsesAPIKey` mirroring `OpenAICompatibilityAPIKey` (`APIKey`, `ProxyURL`, `Weight`, `ConnectionPool`) plus `Websockets *bool` (`yaml:"websockets,omitempty" json:"websockets,omitempty"`).
- **v8 Key Family Registration (`internal/config/config_v8.go`, `config_yaml.go`, `parse.go`, `weight.go`, `clone.go`):**
  - Register `{"openai-chat-responses", "openai-chat-responses"}` in `v8KeyFamilies`.
  - Handle `"openai-chat-responses"` identically to `"openai-compatibility"` in `expandV8Groups` / `groupLegacyKeys` (`keys` in v8 YAML/JSON ↔ `api-key-entries` in `Config`, stripping `auth_index`/`auth-index` on write, validating weight bounds `1..1_000_000`), and in YAML comment/style preservation and deep cloning.
- **Sanitization & Validation (`internal/config/config_normalization.go`):**
  - Trim `name`, `base-url`, `prefix`, `api-key`, `proxy-url`; normalize `headers`, `models`, `connection-pool`, `request-scoped-errors`.
  - Strip trailing slashes from `base-url`; reject entries with empty `name`, case-insensitive duplicate `name`, or invalid/non-HTTP(S) `base-url` (keeping flexible root or `/v1` URLs).
  - Preserve keyless entries (`keys: []` or empty `api-key` when `base-url` is valid), matching `openai-compatibility`.
- **Documentation (`config.example.yaml`):** Document `api-keys.openai-chat-responses` alongside `api-keys.openai-compatibility`.

### 2.3 Watcher, Synthesizer & SDK Wiring
- **Synthesizer (`internal/watcher/synthesizer/config.go`):**
  - Skip groups with `Disabled: true`.
  - Synthesize one `*coreauth.Auth` per `APIKeyEntries` element (or one keyless `Auth` when `APIKeyEntries` is empty) with:
    - `Provider: util.OpenAIChatResponsesProviderKey(group.Name)`
    - `Label: group.Name`, `Prefix: group.Prefix`, `ProxyURL: entry.ProxyURL`, `ProxyConnectionPool: mergedGroupAndKeyPool`
    - `Attributes`: `source`, `base_url`, `compat_name` (`group.Name`), `provider_key` (`util.OpenAIChatResponsesProviderKey(group.Name)`), `config_index`, `api_key` (when non-empty), `priority`, `weight`, `models_hash`, `header:*`, and `websockets` (`"true"`/`"false"` resolved from `*entry.Websockets` if non-nil, otherwise `group.Websockets`)
    - `Metadata`: `disable_cooling`, `request_retry`, `request_scoped_errors`
- **Diff & Reload (`internal/watcher/diff/config_diff.go`, `internal/watcher/clients.go`, `internal/api/server_reload.go`):**
  - Compute diffs for `cfg.OpenAIChatResponses` (including `Websockets` and key `Websockets`) so reloads refresh affected auths cleanly, and log active key counts.
- **SDK (`sdk/cliproxy/service_executors.go`, `sdk/cliproxy/service_models.go`, `sdk/cliproxy/providers.go`, `sdk/cliproxy/types.go`, `sdk/cliproxy/auth/`):**
  - Build an `openAIChatResponsesRegistrationCache` parallel to `openAICompatibilityRegistrationCache`.
  - Bind `OpenAIChatResponsesAutoExecutor` for `openai-chat-responses-*` auths (and ensure Home mode / non-config checks stay isolated).
  - Register per-auth static models, aliases, `display-name`, `max-context-length`, modalities, `thinking`, `is-compat`, `prefix`, and `request-scoped-errors` lookup with model type `"openai-chat-responses"`.

### 2.4 Management API (v8 Only)
- `/v8/management/config/api-keys/openai-chat-responses` (`GET`, `PUT`, `PATCH`, `DELETE`, ETag, secret redaction/preservation) works via the v8 config handler.
- Update shared v8 management helpers:
  - `internal/api/handlers/management/config_auth_index.go`: index `openai-chat-responses` keys and keyless groups identically to `openai-compatibility`.
  - `internal/api/handlers/management/api_tools.go`: resolve credentials for `openai-chat-responses` auths during `/api-call` (`Bearer $TOKEN$` injection when `api_key` is present).

---

## 3. Runtime Executor, Cross-Protocol Translators & Responses WebSockets

### 3.1 File Layout (`AGENTS.md` Compliant)
- `internal/runtime/executor/openai_chat_responses_executor.go`: `OpenAIChatResponsesAutoExecutor` (delegating between `OpenAIChatResponsesExecutor` and `OpenAIChatResponsesWebsocketsExecutor`), `Identifier()` (returns bound provider key `openai-chat-responses-<lowercase-name>`, defaulting to `"openai-chat-responses"` when unset), `UsesConfig()`, `PrepareRequest()`, `HttpRequest()`, `Refresh()`, credential/header helpers.
- `internal/runtime/executor/openai_chat_responses_executor_request.go`: 5-format request preparation, `*ojson.Doc` single-exit mutation, thinking application, `support-prompt-cache-key`, `apply_patch` normalization, and final `PayloadFinalizer` barrier.
- `internal/runtime/executor/openai_chat_responses_executor_execute.go`: Non-streaming `Execute()` and `CountTokens()`.
- `internal/runtime/executor/openai_chat_responses_executor_stream.go`: Streaming `ExecuteStream()`.
- `internal/runtime/executor/openai_chat_responses_websockets_executor.go`: `OpenAIChatResponsesWebsocketsExecutor` implementing persistent Responses WebSockets and session lifecycle methods (`CloseExecutionSession`, `SharesExecutionSessionsWith`, `CloseAuthExecutionSessions`, `UpstreamDisconnectChan`), reusing `codexWebsocketSessionStore`, `codexWebsocketSession`, and shared dial/write/session helpers.
- `internal/runtime/executor/helps/openai_chat_responses.go`: Stateless helpers built with `MoeForge/moego/ojson` for flexible HTTP/WS URL resolution and wrapping bare non-stream `Response` JSON objects into `response.completed` / `response.incomplete` envelopes.

### 3.2 Flexible URL & Header Resolution
- **HTTP URL (`helps.ResolveOpenAIChatResponsesEndpointURL(baseURL)`):**
  - Trim whitespace and trailing `/`.
  - If ending with `/responses` (case-insensitive) → keep as-is.
  - Else if ending with `/v1` (case-insensitive) → append `/responses`.
  - Else → append `/v1/responses`.
- **WebSocket URL (`helps.ResolveOpenAIChatResponsesWebsocketURL(baseURL)`):**
  - Resolve HTTP URL above and map `http://` → `ws://`, `https://` → `wss://`.
- **Headers & Transport:**
  - Set `Content-Type: application/json`, `Authorization: Bearer <apiKey>` (when `api_key != ""`), and on WebSocket dials set `OpenAI-Beta: responses_websockets=2026-02-06`.
  - Apply `util.ApplyCustomHeadersFromAttrs(req, attrs)` last so operator-configured `headers` override defaults.
  - Use `helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)` (zero post-connect HTTP timeouts).

### 3.3 Five-Format Request & Response Pipeline
- **Supported client formats (`opts.SourceFormat`):**
  1. `sdktranslator.FormatOpenAI` (Chat Completions)
  2. `sdktranslator.FormatOpenAIResponse` (OpenAI Responses)
  3. `sdktranslator.FormatClaude` (Anthropic Messages)
  4. `sdktranslator.FormatGemini` (Gemini)
  5. `sdktranslator.FormatInteractions` (Google Interactions)
- **Request Translation (preserving standard OpenAI Responses semantics):**
  - `FormatOpenAI`: translate via `codex/openai/chat-completions.ConvertOpenAIRequestToResponses` (preserving `temperature`, `top_p`, `service_tier`, `parallel_tool_calls`, `store`, without forcing Codex defaults).
  - `FormatClaude`: translate via `codex/claude.ConvertClaudeRequestToResponses` (respecting `isCompat` thinking-block compatibility when configured).
  - `FormatOpenAIResponse`: preserve caller's Responses payload directly (normalizing string `input` only if required, updating `model` and `stream`, and keeping `temperature`, `top_p`, `user`, `prompt_cache_retention`, `previous_response_id`, `tools`, `include` intact).
  - `FormatGemini` & `FormatInteractions`: translate via `sdktranslator` / `codex/gemini` (`ConvertGeminiRequestToCodex`) and `codex/interactions` (`ConvertInteractionsRequestToCodex`), keeping standard Responses fields.
  - Note: run `apply_patch` / Codex multi-agent-v2 helpers cleanly without mutating business fields after payload rules.
- **Thinking, Prompt Cache & Final Semantic Barrier:**
  - Parse model suffix via `thinking.ParseSuffix(req.Model).ModelName`.
  - Apply canonical thinking via `helps.ApplyRequestThinkingDoc(doc, req, opts, from.String(), sdktranslator.FormatCodex.String(), e.Identifier(), updatesChanged)`.
  - Inject `prompt_cache_key` when `support-prompt-cache-key` is enabled on the provider group and not already set.
  - Run `helps.NewPayloadFinalizer` / `helps.FinalizePayloadDoc` **once** as the final semantic barrier before `doc.Bytes()`.
- **Response Translation & Non-Stream Resilience:**
  - **Streaming (`ExecuteStream`):** Send `stream: true`. Scan SSE frames; pass `FormatOpenAIResponse` through with `helps.EnsureResponsesUsageDetails` on terminal events, and translate `FormatOpenAI`, `FormatClaude`, `FormatGemini`, and `FormatInteractions` via `sdktranslator.TranslateStream(ctx, sdktranslator.FormatCodex, responseFormat, ...)`. Buffer and publish token usage via `helps.StreamUsageBuffer`.
  - **Non-Streaming (`Execute`):** Send `stream: false` (unless overridden by `payload` rules). Handle **both**:
    - Standard JSON `Response` payloads (`{"id":...,"object":"response",...}`): return directly for `FormatOpenAIResponse` (with `EnsureResponsesUsageDetails`), or wrap into `{"type":"response.completed","response":...}` / `{"type":"response.incomplete","response":...}` via `helps` before calling `sdktranslator.TranslateNonStream(ctx, sdktranslator.FormatCodex, responseFormat, ...)`.
    - SSE fallback (`Content-Type: text/event-stream` or SSE lines): scan terminal `response.completed` / `response.incomplete` event (or fold `response.output_item.done`) and translate via `sdktranslator.TranslateNonStream`.
  - **Token Counting (`CountTokens`):** Translate to Responses JSON, tokenize using `tokenizer.Get(tokenizer.O200kBase)` / model tokenizer (matching `XAIExecutor.CountTokens`), and format via `sdktranslator.TranslateTokenCount(ctx, sdktranslator.FormatCodex, responseFormat, count, usageJSON)`.

### 3.4 Responses WebSockets (`OpenAIChatResponsesAutoExecutor`)
- When `cliproxyexecutor.DownstreamWebsocket(ctx) && openAIChatResponsesWebsocketsEnabled(auth)`:
  - `Execute` / `ExecuteStream` delegates to `OpenAIChatResponsesWebsocketsExecutor`.
- When `cliproxyexecutor.RequiredUpstreamWebsocket(ctx)` is true and WebSockets are disabled for the auth, return `cliproxyexecutor.NewUpstreamWebsocketReplayRequiredError()`.
- Reuse `codexWebsocketSessionStore` and `codexWebsocketSession` (extracting shared dial/write/session helpers rather than duplicating `codex`/`xai` WebSocket plumbing), sending `response.create` frames over `wss://.../responses`, tracking session `previous_response_id` / disconnect notifications, and closing sessions on `CloseExecutionSession` / `CloseAuthExecutionSessions`.

---

## 4. Management Center Frontend (`Cli-Proxy-API-Management-Center`)

### 4.1 Types, v8 API & Store
- **Types (`src/types/provider.ts`, `src/types/config.ts`, `src/features/providers/types.ts`):**
  - Add `'openaiChatResponses'` to `ProviderBrand` and `ProviderSelector` (`{ brand: 'openaiChatResponses'; name: string; index: number }`).
  - Add `OpenAIChatResponsesProviderConfig` (extending `OpenAIProviderConfig` with `websockets?: boolean`, `connectionPool?: ConnectionPool`) and optional `websockets?: boolean | null` / `connectionPool?: ConnectionPool` on `ApiKeyEntry` when preserved/edited per entry.
  - Add `openaiChatResponses?: OpenAIChatResponsesProviderConfig[]` to `Config`, `'openai-chat-responses'` to `RawConfigSection`, and wire `src/stores/useConfigStore.ts`.
- **v8 Provider API (`src/services/api/providers.ts`, `src/services/api/transformers.ts`):**
  - Add `'openai-chat-responses'` to `ProviderFamily` (excluded from `NativeProviderFamily`).
  - Parameterize the shared named-group CRUD & normalizer helpers (`normalizeProviderGroups`, `serializeNamedGroup`, `getOpenAIChatResponsesProviders`, `createOpenAIChatResponsesProvider`, `updateOpenAIChatResponsesProvider`, `updateOpenAIChatResponsesProviderDisabled`, `deleteOpenAIChatResponsesProvider`) against `/v8/management/config/api-keys/openai-chat-responses`, preserving untouched fields, `websockets`, `connection-pool`, `runtimePolicy` intent, and keyless members while stripping `auth-index`.
  - Normalize `at('api-keys.openai-chat-responses')` in `normalizeConfigResponse`.

### 4.2 Workbench, Descriptors & Forms
- **Descriptors (`src/features/providers/descriptors.ts`):**
  - Register `openaiChatResponses`:
    - `supportsName: true`, `supportsApiKey: false`, `supportsApiKeyEntries: true`
    - `supportsBaseUrl: true`, `baseUrlRequired: true`
    - `supportsPrefix: true`, `supportsPriority: true`, `supportsDisabled: true`
    - `supportsHeaders: true`, `supportsRequestScopedErrors: true`
    - `supportsModels: true`, `supportsTestModel: true`, `supportsWebsockets: true`
    - `supportsProxyUrl: false`, `supportsExcludedModels: false`, `supportsCloak: false`, `sheetSize: 'lg'`
  - Update `getProviderBehaviorCapabilities` (`supportPromptCacheKey`) and `getProviderModelCapabilities` (`modalities`) to include `'openaiChatResponses'`.
  - Add `'openaiChatResponses'` to `PROVIDER_BRAND_ORDER` after `'openaiCompatibility'`.
- **Adapters & Workbench (`src/features/providers/adapters.ts`, `brandLogos.ts`, `components/ProviderPicker.tsx`, `components/ResourceCard.tsx`, `resourceView.ts`, `useProviderWorkbench.ts`):**
  - Add `openaiChatResponsesToResource` adapter, add `'openaiChatResponses'` to `CUSTOM_BRANDS` and `PROVIDER_LOGOS` (reusing `openaiLightLogo` / `openaiDarkLogo`), and wire create/update/toggleDisabled/delete flows in `useProviderWorkbench.ts`.
- **Forms (`src/features/providers/sheets/forms/BaseProviderForm.tsx`, `ResourceDetailView.tsx`):**
  - Reuse the `openaiCompatibility` multi-key group form (`ApiKeyEntriesEditor`, models editor, headers, connection pool, runtime policy) while showing the `websockets` switch (`descriptor.supportsWebsockets`) and hiding single-key `weight`.
  - Display a base-URL hint explaining that both root URLs (`https://api.openai.com`) and `/v1` URLs (`https://api.openai.com/v1`) are supported and resolve to `.../v1/responses`.

### 4.3 Remote `/v1/models` Discovery & `test-model` Connectivity Checks
- **Model Discovery (`src/features/providers/sheets/forms/useModelDiscovery.ts`):**
  - Add `'openaiChatResponses'` to `MODEL_DISCOVERY_BRANDS`.
  - Resolve the first non-empty `apiKeyEntries` credential/authIndex/proxyUrl and call `modelsApi.fetchV1ModelsViaApiCall` (which resolves both root and `/v1` base URLs to `.../v1/models`), including the unauthenticated retry fallback if the first call fails.
- **Connectivity Probe (`src/features/providers/sheets/forms/useConnectivityTest.ts`, `src/components/providers/utils.ts`):**
  - Add `buildOpenAIChatResponsesEndpoint` (matching backend flexible `/responses` resolution).
  - Extend `runOpenAIKey` / `runOpenAIAllKeys` to support `'openaiChatResponses'`, sending `POST <endpoint>` via `/api-call` with `{ model, input: 'Hi', stream: false, max_output_tokens: 5 }`.

### 4.4 Dashboard, Routing & Localization
- **Dashboard & Routing (`src/features/dashboard/hooks/useDashboardOverview.ts`, `src/features/dashboard/utils.ts`, `src/features/routing/components/MemberCard.tsx`):**
  - Count `config.openaiChatResponses` API-key entries in dashboard key metrics and register `'openai-chat-responses'` label and brand mapping.
- **Localization (`src/i18n/locales/{en,ko,ru,tr,vi,zh-CN,zh-TW}.json`):**
  - Add `openaiChatResponses` (`OpenAI Chat Responses`) title, description, and base-URL hint across all 7 locale files.

---

## 5. Error Handling, Testing & Verification Matrix

### 5.1 Error Handling
- Non-2xx HTTP upstream responses read and log response chunk metadata, close the body safely, and return `statusErr{code, msg}` so retry, cooling, and `request-scoped-errors` rules apply uniformly.
- Stream errors, truncated/invalid SSE JSON frames, and terminal `response.failed`/`error` events publish usage failures and propagate errors downstream.
- WebSocket disconnect/close errors trigger `codexWebsocketSession` invalidation and `UpstreamDisconnectChan` notifications; missing WebSocket capability on replay returns `NewUpstreamWebsocketReplayRequiredError()`.

### 5.2 Backend Verification (`CLIProxyAPI/v8`)
- `internal/config/openai_chat_responses_v8_test.go`: v8 `api-keys.openai-chat-responses` round-trip, `keys` ↔ `api-key-entries`, `websockets` inheritance, duplicate/empty name & invalid URL rejection, weight bounds.
- `internal/watcher/...` & `internal/api/handlers/management/...`: auth synthesis (multi-key & keyless), `config_diff`, `/v8/management/config/api-keys/openai-chat-responses` CRUD + ETag, `auth_index`, `/api-call` token injection.
- `sdk/cliproxy/...`: model/alias/thinking/prefix registration and `OpenAIChatResponsesAutoExecutor` routing.
- `internal/runtime/executor/openai_chat_responses_*_test.go` & `helps/openai_chat_responses_test.go`:
  - Flexible HTTP & WS URL resolution.
  - All 5 client formats (`openai`, `openai-response`, `claude`, `gemini`, `interactions`) in stream, non-stream (JSON `Response` & SSE fallback), and `CountTokens`.
  - Regression test verifying `PayloadFinalizer` runs **once as the final semantic barrier** (user payload rules override built-in fields).
  - `httptest` WebSocket tests covering `DownstreamWebsocket` + `websockets: true` session reuse, HTTP fallback when disabled, and `RequiredUpstreamWebsocket` rejection.
- **Mandatory Gates:**
  - Zero `tidwall` / stdlib `encoding/json` / `encoding/base64` / `regexp` imports in new or modified Go files.
  - `gofmt -w .`
  - `go test ./...`
  - `go build -o test-output ./cmd/server && rm test-output`

### 5.3 Frontend Verification (`Cli-Proxy-API-Management-Center`)
- `tests/openaiChatResponsesProvider.test.ts`:
  - v8 `api-keys.openai-chat-responses` normalization and lossless mutation (`create`, `update`, `toggleDisabled`, `delete`, keyless member preservation, `websockets` toggle).
  - Resource adapter, descriptor capabilities, `supportPromptCacheKey`, and `modalities`.
  - Flexible endpoint resolution (`buildOpenAIChatResponsesEndpoint`), `/v1/models` discovery URL + fallback, and connectivity probe body `{ model, input: 'Hi', stream: false, max_output_tokens: 5 }`.
  - Dashboard key counts, routing member mapping, and all 7 locale keys.
- **Mandatory Gate:**
  - `bun run verify` (`bun run test && bun run lint && bun run build`)
