# CommandCode Native Provider Design (v8 Architecture + Management Center)

**Date:** 2026-12-07  
**Status:** Draft — awaiting user spec review  
**Repos:**
- Backend: `/Users/MAC/orca/workspaces/CLIProxyAPI/new-main` (`github.com/router-for-me/CLIProxyAPI/v8`)
- Frontend: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`
- Reference (behavior only): `/Users/MAC/Workspace/CLIProxyAPI` (v7.2.157) & frontend branch `feat/commandcode-new-provider` (`86fe59fe`)

## 1. Purpose & Success Criteria

Port the native CommandCode upstream provider (`https://api.commandcode.ai`, `POST /alpha/generate` over NDJSON) onto the v8 CLIProxyAPI codebase and the v8 Management Center UI with full behavioral parity while strictly adhering to v8 architecture and `AGENTS.md` conventions.

### Goals
1. **v8 multi-key provider groups:** Configure CommandCode credentials under `api-keys.commandcode` as named groups with shared settings and a `keys` list, backed by one runtime `Auth` per key for weighted/round-robin selection, cooldowns, and hot reload.
2. **Full 4-format client parity:** Support streaming and non-streaming requests from OpenAI Chat Completions (`openai`), Anthropic Messages (`claude`), OpenAI Responses (`openai-response`), and Google Interactions (`interactions`).
3. **4th managed model catalog:** Integrate CommandCode (`models.commandcode-catalog`) into the shared catalog subsystem (`internal/registry/catalog_sources.go`) with an embedded fallback catalog, periodic/on-demand remote refresh from `https://api.commandcode.ai/provider/v1/models`, and custom URL/local-file source overrides.
4. **Management Center parity:** Support full CRUD for CommandCode native provider groups (including `/provider/v1/models` in-drawer model discovery) and editing `models.commandcode-catalog` in Advanced Config.
5. **Strict `AGENTS.md` compliance:** Zero `tidwall/{gjson,sjson}` or stdlib `encoding/json`, `encoding/base64`, `regexp`; single-exit `*ojson.Doc` mutation; user payload rules applied as the final semantic barrier; helper separation under `internal/runtime/executor/helps/`; zero post-connect network timeouts; zero `/v0/management` edits.

### Non-Goals
- Automatic migration of legacy v7 `commandcode-api-key` blocks containing `api-key-entries` (hard cut: rejected on load with a clear validation/unmarshal error).
- OAuth login flow, image generation, WebSockets, or `CountTokens` (returns `501 Not Implemented`).
- TUI `keys_tab` interactive editor extensions.
- CLIProxyAPIHome control-plane dispatch for CommandCode (standalone CPA only; Home mode startup and catalog suppression must remain unbroken).
- Any additions or modifications to deprecated `/v0/management` endpoints.

---

## 2. Configuration, Credential Synthesis & Management API

### 2.1 v8 YAML / JSON Schema
```yaml
models:
  commandcode-catalog: "" # optional http(s) URL or absolute file path; empty uses default remote + embedded fallback

api-keys:
  commandcode:
    - name: primary
      base-url: "https://api.commandcode.ai" # optional; defaults to https://api.commandcode.ai
      priority: 0
      prefix: ""
      disable-cooling: false
      request-retry: -1
      request-scoped-errors: []
      headers: {}
      proxy-url: ""
      excluded-models: []
      models:
        - name: "deepseek/deepseek-v4-pro"
          alias: "ds-v4-pro"
          display-name: "DeepSeek V4 Pro"
      keys:
        - api-key: "user_xxx"
          weight: 1
          proxy-url: ""
        - api-key: "user_yyy"
          weight: 2
```

### 2.2 Internal Config & v8 Mapping
- **Constant:** Add `CommandCode = "commandcode"` in `internal/constant/constant.go`.
- **Types:** In `internal/config/config_types.go`, define `type CommandCodeKey = CodexKey` and `type CommandCodeModel = CodexModel`. In `internal/config/config.go` (and `sdk/config/config.go` re-exports if applicable), add:
  ```go
  CommandCodeKey []CommandCodeKey `yaml:"commandcode-api-key" json:"commandcode-api-key"`
  ```
- **v8 Key Family Registration:** Add `{"commandcode-api-key", "commandcode"}` to `v8KeyFamilies` in `internal/config/config_v8.go`, and add `"commandcode-api-key"` to the key-family switches in `internal/config/config_yaml.go`, `internal/config/parse.go`, `internal/config/weight.go`, and `internal/config/clone.go`.
  - `expandV8Groups` / `groupLegacyKeys` automatically map `api-keys.commandcode` groups ↔ flat `CommandCodeKey` entries, preserving group names, shared settings, per-key `null` inheritance, per-key `weight`/`proxy-url`, and secret redaction/archiving.
  - Legacy v7 `commandcode-api-key` entries with `api-key-entries` are not migrated and fail unmarshaling/validation deterministically.
- **Normalization (`internal/config/config_normalization.go`):**
  - Trim fields, drop entries with empty `api-key` (unless endpoint-only rules explicitly do not apply; CommandCode requires a non-empty `api-key`), default `base-url` to `https://api.commandcode.ai` when omitted during synthesis/execution, normalize headers, model aliases, and excluded models identically to `xai-api-key` / `meta-api-key`.
- **Documentation:** Add a commented `commandcode:` group example under `# api-keys:` and document `models.commandcode-catalog` in `config.example.yaml`.

### 2.3 Watcher, Synthesizer & SDK Wiring
- **Synthesizer (`internal/watcher/synthesizer/config.go`):** Synthesize one `*cliproxyauth.Auth` per active `CommandCodeKey` with `Provider: "commandcode"`, `Attributes` (`api_key`, `base_url`, custom `header:*` entries), `ProxyURL`, `Priority`, `Weight`, `Prefix`, `DisableCooling`, `RequestRetry`, and `RequestScopedErrors`.
- **Reload & Diff (`internal/watcher/clients.go`, `internal/watcher/diff/config_diff.go`, `internal/api/server_reload.go`):** Include CommandCode key counts in reload logs, compute config diffs for `CommandCodeKey` slices, and register models per synthesized auth.
- **SDK (`sdk/cliproxy/service_executors.go`, `sdk/cliproxy/service_models.go`, `sdk/cliproxy/providers.go`, `sdk/cliproxy/types.go`, `sdk/cliproxy/auth/`):** Register `NewCommandCodeExecutor(cfg)` and wire `commandcode` model registration and request-scoped error lookups alongside `xai` and `meta`.

### 2.4 Management API (v8 Only)
- `/v8/management/config/api-keys/commandcode` and `/v8/management/config/models/commandcode-catalog` work automatically through the v8 config tree (`internal/config/config_v8_api.go`).
- Update shared provider helpers used by v8 endpoints:
  - `internal/api/handlers/management/config_auth_index.go`: include `"commandcode"` when indexing config-backed API-key auths so `auth_index` lookups resolve CommandCode keys.
  - `internal/api/handlers/management/api_tools.go`: allow `/api-call` credential resolution for `commandcode` auths (injecting `Bearer $TOKEN$` against `api.commandcode.ai` or configured `base-url`).
  - `internal/api/handlers/management/config_apikey_disable.go`: support toggling disabled state on `commandcode` keys if invoked via v8 management helpers.
- Do **not** touch `/v0/management` routes (`config_lists.go` v0 handlers remain untouched).

---

## 3. Model Catalog Subsystem (`commandcode-catalog`)

CommandCode becomes the 4th managed catalog in `internal/registry/`, mirroring `devin-catalog`.

- **Config Struct (`internal/registry/catalog_config.go`):**
  - Add `CommandCodeCatalog string` (`yaml:"commandcode-catalog" json:"commandcode-catalog,omitempty"`) to `CatalogSources`.
  - Include `"commandcode-catalog": m.CommandCodeCatalog` in `CatalogSources.Validate()` (must be empty, an `http(s)` URL with non-empty hostname, or an absolute local filesystem path).
- **Embedded Fallback (`internal/registry/models/commandcode_models.json` & `internal/registry/commandcode_models.go`):**
  - Embed `models/commandcode_models.json` containing the 13 baseline CommandCode models (`deepseek/deepseek-v4-pro`, `deepseek/deepseek-v4-flash`, `xiaomi/mimo-v2.5`, `xiaomi/mimo-v2.5-pro`, `moonshotai/Kimi-K2.6`, `moonshotai/Kimi-K2.5`, `zai-org/GLM-5.1`, `zai-org/GLM-5`, `MiniMaxAI/MiniMax-M2.7`, `MiniMaxAI/MiniMax-M2.5`, `Qwen/Qwen3.6-Max-Preview`, `Qwen/Qwen3.6-Plus`, `stepfun/Step-3.5-Flash`) in CommandCode's native wire schema:
    ```json
    {
      "object": "list",
      "data": [
        { "id": "deepseek/deepseek-v4-pro", "object": "model", "name": "DeepSeek V4 Pro", "owned_by": "commandcode" }
      ]
    }
    ```
  - Parse and validate payloads using `github.com/MoeForge/moego/json`:
    - Require non-empty `data`; require each entry to have non-blank `id`; deduplicate by trimmed `id` preserving first occurrence.
    - Populate `ModelInfo{ID, Name: id, Object: "model", OwnedBy: "commandcode", Type: "commandcode", DisplayName, Created, ContextLength, InputTokenLimit: ContextLength}`.
  - Load embedded catalog in `init()` so `GetCommandCodeModels()` always returns a defensive clone of the latest valid slice.
- **Shared Catalog Updater (`internal/registry/commandcode_models_updater.go` & `internal/registry/catalog_sources.go`):**
  - Default remote URL list: `commandCodeModelsURLs = []string{"https://api.commandcode.ai/provider/v1/models"}`.
  - Instantiate `commandCodeCatalogUpdater` using `dynamicCatalogFetcherWithSource(embeddedCommandCodeModelsJSON, &commandCodeModelsURLs, validateCommandCodeCatalogBytes)`.
  - `publish` calls `loadCommandCodeModelsFromBytes(data, "catalog")` and returns `[]string{"commandcode"}` when the model set changed so registered CommandCode auths refresh their exposed models.
  - Wire into `configureCatalogs`, `effectiveCatalogSources` (`--local-model` → `"embedded"`; `home == true` → `"disabled"`, matching `devin`), `RefreshCatalogs` (`wg.Add(4)`, adding `CommandCodeCatalog string` with tag `json:"commandcode_catalog"` to `CatalogRefreshResult` and `"commandcode-catalog"` to `CatalogRefreshResult.Catalogs`), and server startup (`cmd/server/main.go`).
- **Per-Auth Model Resolution (`internal/registry/model_definitions.go`, `sdk/cliproxy/service_models.go`):**
  - If a CommandCode group/key specifies explicit `models`, register those models (applying `alias`, `display-name`, `max-context-length`, `thinking`, etc.); otherwise register `registry.GetCommandCodeModels()`. Apply `excluded-models` and `prefix` in both cases.

---

## 4. Runtime Executor (`CommandCodeExecutor`)

### 4.1 File Layout
Per `AGENTS.md` (`internal/runtime/executor/` may contain executors and their unit tests only):
- `internal/runtime/executor/commandcode_executor.go`: `CommandCodeExecutor` struct, constructor, `Identifier() = "commandcode"`, `PrepareRequest`, `HttpRequest`, `CountTokens` (`501`), `Refresh` (`helps.RefreshAuthViaHome` guard + no-op passthrough), credential & header extraction on `CommandCodeExecutor`.
- `internal/runtime/executor/commandcode_executor_execute.go`: `Execute` (non-stream) and shared request preparation / upstream HTTP dispatch methods on `CommandCodeExecutor`.
- `internal/runtime/executor/commandcode_executor_stream.go`: `ExecuteStream` (NDJSON streaming + synthetic finish recovery).
- `internal/runtime/executor/commandcode_executor_test.go`: executor unit & `httptest` regression tests.
- `internal/runtime/executor/helps/commandcode.go` (+ `commandcode_test.go`): stateless NDJSON helpers — `ParseCommandCodeUsage`, `ParseCommandCodeUsageLine`, `IsCommandCodeTerminalEvent`, and `NewCommandCodeIncompleteStreamError` — built exclusively with `github.com/MoeForge/moego/ojson`.

### 4.2 Request Pipeline & Payload Rule Ordering
For both `Execute` and `ExecuteStream`:
1. Parse base model name via `thinking.ParseSuffix(req.Model).ModelName` and create `reporter := helps.NewExecutorUsageReporter(ctx, e, baseModel, auth)`.
2. Translate both original and working payloads from `opts.SourceFormat` to `sdktranslator.FromString("commandcode")` with `stream = true` (CommandCode `/alpha/generate` always streams NDJSON upstream), using `helps.TranslateRequestPairWithAPIKeyModelCompatibilityAndUpdateIntent` (or `helps.TranslateRequestWithCodexMultiAgentV2` pair).
3. Parse the translated working payload into `doc := ojson.NewDoc(translated)`.
4. Run `helps.ApplyRequestThinkingDoc(doc, req, opts, from.String(), to.String(), e.Identifier(), updatesChanged)`. Because no native `ProviderApplier` is registered for `"commandcode"`, `thinking` performs model lookup and passes through cleanly (`applier == nil` → `nil` error) while still allowing plugin appliers if present.
5. Apply built-in CommandCode enforcement on `doc`: `doc.SetBool("params.stream", true)`.
6. **Final semantic barrier:** Apply user payload rules once via `helps.ApplyPayloadConfigWithRequestDoc(e.cfg, baseModel, to.String(), from.String(), "", doc, originalTranslated, requestedModel, requestPath, opts.Headers)`. No business field mutation occurs after this call.
7. Serialize once with `body := doc.Bytes()`.

### 4.3 Upstream Transport, Headers & Error Handling
- Resolve `baseURL` (default `https://api.commandcode.ai`) and `apiKey` (`Attributes["api_key"]`, fallback `Attributes["access_token"]`). Return `statusErr{code: 401}` immediately if `apiKey == ""`.
- Target URL: `strings.TrimSuffix(baseURL, "/") + "/alpha/generate"`.
- Headers order:
  1. `Content-Type: application/json`
  2. `Authorization: Bearer <apiKey>`
  3. Fixed CommandCode CLI headers:
     - `x-session-id: <uuid.NewString()>`
     - `x-command-code-version: 0.25.7`
     - `x-cli-environment: cli`
  4. `util.ApplyCustomHeadersFromAttrs(httpReq, auth.Attributes)` last so operator-configured `headers` can override any default header.
- Record request metadata via `helps.RecordAPIRequest`, execute via `reporter.TrackHTTPClient(helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0))` (timeout `0` — no post-connection timeout).
- On non-2xx HTTP status: read body, record chunk + debug summary, close body (logging close errors), and return `statusErr{code: httpResp.StatusCode, msg: string(b)}`.

### 4.4 Streaming & Non-Streaming Response Handling
- **Streaming (`ExecuteStream`):**
  - Scan `httpResp.Body` line-by-line with `bufio.Scanner` (1 MiB max token buffer).
  - Skip blank lines; record each raw line via `helps.AppendAPIResponseChunk`.
  - Detect terminal NDJSON events (`type == "finish"` or `type == "error"`, stripping optional `data:` prefix) via `helps.IsCommandCodeTerminalEvent(line)`.
  - Extract usage from `totalUsage` or `usage` via `helps.ParseCommandCodeUsageLine(line)` and publish non-zero token counts to `reporter`.
  - Pass each line to `sdktranslator.TranslateStream(ctx, to, responseFormat, req.Model, opts.OriginalRequest, body, bytes.Clone(line), &param)` and forward resulting chunks, aborting cleanly on `ctx.Done()`.
  - On `scanner.Err()`: record error, publish failure, send `StreamChunk{Err: errScan}`, and exit.
  - On clean EOF with `!sawTerminalEvent`: record `helps.NewCommandCodeIncompleteStreamError()` (`408`) and feed synthetic `{"type":"finish","finishReason":"stop"}` through `sdktranslator.TranslateStream` so downstream clients always receive a valid terminal frame.
- **Non-Streaming (`Execute`):**
  - Read entire NDJSON response body, publish aggregated usage (`helps.ParseCommandCodeUsage(data)`), ensure published, fold via `sdktranslator.TranslateNonStream`, and return `cliproxyexecutor.Response{Payload: out, Headers: httpResp.Header.Clone()}`.

---

## 5. Protocol Translators (`internal/translator/commandcode/`)

All translators use `github.com/MoeForge/moego/json` and `github.com/MoeForge/moego/ojson` (`*ojson.Doc` mutated in place and serialized once at exit) and conform to v8 `sdktranslator.RequestTransform` (`func(model string, rawJSON []byte, stream bool) ([]byte, error)`). Blank-import all four packages in `internal/translator/init.go`.

### 5.1 CommandCode `/alpha/generate` Request Envelope
Shared builder in `internal/translator/commandcode/openai/chat-completions`:
- `BuildCommandCodeEnvelopeDoc(modelName string, stream bool) *ojson.Doc` initializes:
  - `threadId`: fresh UUIDv4
  - `memory`: `""`
  - `config`: `{workingDir: "", date: UTC YYYY-MM-DD, environment: runtime.GOOS, structure: [], isGitRepo: false, currentBranch: "", mainBranch: "", gitStatus: "", recentCommits: []}`
  - `params`: `{model: modelName, stream: stream}`
- `ConvertToolsDoc` normalizes both OpenAI (`{type:"function", function:{name, description, parameters}}`) and Anthropic (`{name, description, input_schema}`) tool definitions into CommandCode's `params.tools` map/list format.

### 5.2 Four Client Format Translators
1. **OpenAI Chat Completions (`internal/translator/commandcode/openai/chat-completions`, `openai` ↔ `commandcode`):**
   - *Request:* Map `max_tokens` / `max_completion_tokens` / `max_output_tokens` (default `32000`), `temperature` (default `0.3`), `top_p`, `messages` (extracting system prompts into `params.system`, mapping user/assistant/tool messages, multimodal text/image parts, and assistant `tool_calls` with backfilled IDs/names), and `tools`.
   - *Response (Stream & NonStream):* Translate CommandCode NDJSON events (`text-delta`, `reasoning-delta` → `reasoning_content`, `tool-input-start`, `tool-input-delta`, `tool-call`, `finish-step`, `finish`, `error`) into OpenAI `chat.completion.chunk` payloads (or folded `chat.completion` object) with normalized `finish_reason` (`tool_calls`, `length`, `content_filter`, `stop`) and `usage`.
2. **Anthropic Claude Messages (`internal/translator/commandcode/claude`, `claude` ↔ `commandcode`):**
   - *Request:* Dedicated translator preserving exact mixed block ordering inside `user` and `assistant` turns (`text`, `image`, `thinking`, `tool_use`, `tool_result`), top-level `system` string/array, `max_tokens` (default `32000`), `temperature` (default `0.3`), `top_p`, and `tools` via shared tool converter; backfill missing tool call IDs/names from conversation history.
   - *Response (Stream & NonStream):* Emit standard Anthropic SSE lifecycle (`message_start`, `content_block_start` / `content_block_delta` / `content_block_stop` across `thinking`, `text`, and `tool_use` blocks, `message_delta` with `stop_reason` `tool_use` / `max_tokens` / `end_turn` and token usage, `message_stop`) and fold full NDJSON into a single Anthropic `message` JSON payload for non-stream calls.
3. **OpenAI Responses (`internal/translator/commandcode/openai/responses`, `openai-response` ↔ `commandcode`):**
   - *Request:* Compose `oairesp.ConvertOpenAIResponsesRequestToOpenAIChatCompletions` → `ccchat.ConvertOpenAIRequestToCommandCode`, propagating errors.
   - *Response:* Compose `ccchat.ConvertCommandCodeResponseToOpenAI` → `oairesp.ConvertOpenAIChatCompletionsResponseToOpenAIResponses` with isolated per-hop `param` state; emit synthetic `[DONE]` into the second hop once when `finish` / non-null `finish_reason` is observed so `response.completed` is always produced. Non-stream composes the two `NonStream` functions.
4. **Google Interactions (`internal/translator/commandcode/interactions`, `interactions` ↔ `commandcode`):**
   - *Request:* Compose `oiachat.ConvertInteractionsRequestToOpenAI` → `ccchat.ConvertOpenAIRequestToCommandCode`, propagating errors.
   - *Response:* Compose `ccchat` → `oiachat.ConvertOpenAIResponseToInteractions` with isolated per-hop `param` state and single synthetic `[DONE]` trigger on `finish`; non-stream composes the two `NonStream` functions.

---

## 6. Frontend Design (`Cli-Proxy-API-Management-Center`)

### 6.1 Native Provider Group (`commandcode`)
- **Types & Store:**
  - Add `'commandcode'` to `ProviderFamily` in `src/services/api/providers.ts` (automatically part of `NativeProviderFamily`), `ProviderBrand` in `src/features/providers/types.ts`, `Config.commandcodeApiKeys?: ProviderKeyConfig[]` and `providerGroups` in `src/types/config.ts`, and `src/stores/useConfigStore.ts`.
  - Add CRUD wrappers (`getCommandCodeConfigs`, `createCommandCodeConfig`, `updateCommandCodeConfig`, `deleteCommandCodeConfig`) in `src/services/api/providers.ts` and normalize `api-keys.commandcode` in `src/services/api/transformers.ts`.
- **Workbench & Forms:**
  - Add `'commandcode'` to `nativeFamilies` (`src/features/providers/nativeSections.ts`), `PROVIDER_DESCRIPTORS` + `PROVIDER_BRAND_ORDER` (`src/features/providers/descriptors.ts`), `commandcodeToResource` (`src/features/providers/adapters.ts`), and `src/features/providers/useProviderWorkbench.ts`.
  - Descriptor capabilities: `supportsBaseUrl: true`, `baseUrlRequired: false` (default prefill `https://api.commandcode.ai` in `BaseProviderForm.tsx`), `supportsApiKey: true`, `supportsDisabled: true`, `supportsProxyUrl: true`, `supportsPrefix: true`, `supportsModels: true`, `supportsHeaders: true`, `supportsExcludedModels: true`, `supportsPriority: true`, `supportsTestModel: false`, `supportsWebsockets: false`, `supportsCloak: false`.
  - **Model Discovery:** Add `'commandcode'` to `MODEL_DISCOVERY_BRANDS` in `src/features/providers/sheets/forms/useModelDiscovery.ts` and implement `modelsApi.fetchCommandCodeModelsViaApiCall` in `src/services/api/models.ts` calling `GET {baseUrl}/provider/v1/models` via `/api-call` and normalizing with `normalizeModelList(..., { dedupe: true })`.
  - **Assets & Dashboard:** Add `src/assets/icons/commandcode.svg`, wire `PROVIDER_LOGOS.commandcode` in `src/features/providers/brandLogos.ts` (and any exhaustive `Record<ProviderBrand, ...>` maps), and include `commandcodeApiKeys` in dashboard provider/key counters (`src/features/dashboard/hooks/useDashboardOverview.ts`, `src/features/dashboard/utils.ts`).

### 6.2 Fourth Model Catalog Source (`models.commandcode-catalog`)
- Add `{ key: 'commandcodeModelCatalog', path: ['models', 'commandcode-catalog'], kind: 'string' }` to `ADDITION_FIELDS` and `'commandcodeModelCatalog'` to `catalogFields` in `src/features/config/visualConfigAdditions.ts`, plus `VisualConfigValues` / `VisualConfigValidationErrors` in `src/types/visualConfig.ts`.
- Add a 4th `TextSetting` (`fieldId="commandcodeModelCatalog"`) to the Model Catalogs `SettingList` in `src/features/config/components/sections/SectionAdvanced.tsx`, and register search metadata in `src/features/config/searchIndex.ts` and `src/features/config/constants.ts`.
- Add localized labels for the CommandCode provider and `config_management.visual.additions.modelCatalogs.commandcode` across all 7 locale files (`en.json`, `ko.json`, `ru.json`, `tr.json`, `vi.json`, `zh-CN.json`, `zh-TW.json`).

---

## 7. Testing & Verification Matrix

### Backend (`CLIProxyAPI/new-main`)
- **Config & v8 Layout:** Round-trip `api-keys.commandcode` ↔ `CommandCodeKey` (shared group fields, per-key `weight` and `proxy-url`, `null` inheritance, comment preservation), weight bounds validation, `models.commandcode-catalog` URL/path validation, and explicit rejection of v7 `commandcode-api-key` blocks with `api-key-entries`.
- **Watcher & Management v8:** Synthesizer per-key `Auth` attributes, `config_diff` detection, `/v8/management/config/api-keys/commandcode` GET/PUT/PATCH/DELETE with ETag, and `auth_index` / `/api-call` resolution.
- **Registry & Catalog:** Embedded `commandcode_models.json` load, remote JSON parsing/deduplication/error rejection, and `RefreshCatalogs` reporting `commandcode-catalog`.
- **Translators:** Unit tests for all 4 packages (`openai/chat-completions`, `claude`, `openai/responses`, `interactions`) covering envelope defaults, tool schema conversion, Claude mixed-block order, tool-call ID/name backfill, streaming deltas, reasoning blocks, non-stream folding, composed single `[DONE]`, and `init` registration.
- **Executor:** `httptest` coverage for `/alpha/generate` URL & headers, custom header override, **regression test proving user payload rules override built-in fields (`params.stream` / `params.temperature`) as the final semantic barrier**, streaming chunks + usage reporting, synthetic `finish` injection on truncated NDJSON, non-stream fold, non-2xx `statusErr`, and missing-key `401`.
- **Mandatory Gates:**
  - Zero `tidwall` / stdlib `encoding/json` / `encoding/base64` / `regexp` imports in new/modified files.
  - `gofmt -w .`
  - `go test ./...`
  - `go build -o test-output ./cmd/server && rm test-output`

### Frontend (`Cli-Proxy-API-Management-Center`)
- `tests/commandcodeProvider.test.ts`: v8 `api-keys.commandcode` group normalization, native group & member serialization, workbench resource adaptation, default `https://api.commandcode.ai` form prefill, and `/provider/v1/models` discovery URL resolution.
- `tests/visualConfigAdditions.test.ts`: `models.commandcode-catalog` read/write round-trip and URL/path validation.
- **Mandatory Gate:** `bun run verify` (`bun test && bun run lint && bun run build`).
