# CommandCode Native Provider Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Port the native CommandCode upstream provider (`POST /alpha/generate` NDJSON, 4 client protocols, v8 multi-key groups, 4th managed model catalog, and Management Center UI) onto CLIProxyAPI v8 and Cli-Proxy-API-Management-Center.

**Architecture:** CommandCode registers as a native v8 API-key family (`api-keys.commandcode` ↔ flat `CommandCodeKey` entries) with one synthesized `Auth` per key, a 4th catalog updater (`models.commandcode-catalog`) backed by embedded + remote `/provider/v1/models`, four `*ojson.Doc`-based protocol translators (`openai`, `claude`, `openai-response`, `interactions`), and a `CommandCodeExecutor` enforcing user payload rules as the final semantic barrier. The React Management Center wires `commandcode` into native provider groups, routing key families, `/provider/v1/models` discovery, and the Advanced Config catalog sources editor.

**Tech Stack:** Go 1.26+ (`github.com/MoeForge/moego/{json,ojson}`, Gin, `gopkg.in/yaml.v3`), React 19 + TypeScript + Zustand + Bun (`bun test`, Vite).

**Spec:** `docs/superpowers/specs/2026-12-07-commandcode-provider-design.md` ( behavioral reference: `/Users/MAC/Workspace/CLIProxyAPI` and frontend commit `86fe59fe` in `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`).

## Global Constraints

- Never import `github.com/tidwall/gjson`, `github.com/tidwall/sjson`, stdlib `encoding/json`, stdlib `encoding/base64`, or stdlib `regexp` in Go files; always use `github.com/MoeForge/moego/json`, `github.com/MoeForge/moego/ojson`, `github.com/MoeForge/moego/base64`, and `github.com/MoeForge/moego/regexp`.
- Perform all JSON writes on `*ojson.Doc` (`ojson.NewDoc` / `ojson.NewDocString`), passing `*ojson.Doc` across mutation stages and serializing once at the final exit (`doc.Bytes()` / `doc.String()`).
- User payload configuration (`helps.ApplyPayloadConfigWithRequestDoc`) MUST execute last on the business payload in `CommandCodeExecutor` — after translation, thinking pass-through, and built-in `doc.Set("params.stream", true)`.
- `internal/runtime/executor/` may contain only executor files (`commandcode_executor*.go`) and their `_test.go` files; place all CommandCode NDJSON/usage/error helpers in `internal/runtime/executor/helps/commandcode.go`.
- Never set network timeouts after upstream connection establishment (HTTP client timeout `0` in `CommandCodeExecutor`; catalog fetch uses the shared `internal/registry/catalog_sources.go` reader).
- Do not add or modify any `/v0/management` endpoints.
- Do not use wall-clock `time.Sleep` in unit tests; keep comments and docs in English; run `gofmt -w .` after Go edits.

## Review Focus

1. **v8 group omitting `base-url` loses `auth_index` in `GET /v8/management/config`:** Unlike `codex`/`xai` (which skip groups with empty `base-url`), CommandCode defaults `base-url` to `https://api.commandcode.ai`; `injectV8AuthIndexes` must assign `auth_index` to every non-empty key even when the group omits `base-url` (pinned in Task 6).
2. **Large (>64 KiB) NDJSON tool-call lines or `data:`-prefixed `finish` lines:** Default `bufio.Scanner` fails at 64 KiB and optional `data:` framing can mask `"finish"` detection, either aborting large tool calls or injecting a duplicate synthetic `finish` (pinned in Task 5).
3. **User `requests.payload` rule overridden by built-in `params.stream` / `params.temperature`:** If `params.stream = true` is written after `ApplyPayloadConfigWithRequestDoc` (as the v7 reference did), operator payload rules are silently clobbered (pinned in Task 5).
4. **Claude mixed `[tool_result, text]` user turns & nameless `tool-call` events:** Reordering or splitting mixed user blocks breaks Anthropic turn structure, and missing `toolCallId` / `toolName` on streamed `tool-call` frames causes empty `tool_use` blocks in Claude Code (pinned in Task 4).
5. **HTTP 200 `{ "object": "list", "data": [] }` or whitespace-duplicated IDs from catalog source:** Accepting an empty list wipes live CommandCode models, and untrimmed duplicate IDs register duplicate models (pinned in Task 2).

---

## File Map

### Backend (`/Users/MAC/orca/workspaces/CLIProxyAPI/new-main`)
- Modify: `internal/constant/constant.go` — add `CommandCode = "commandcode"`.
- Modify: `internal/config/config_types.go`, `internal/config/config.go`, `sdk/config/config.go` — define `CommandCodeKey` / `CommandCodeModel` aliases and `Config.CommandCodeKey`.
- Modify: `internal/config/config_v8.go`, `internal/config/config_yaml.go`, `internal/config/config_normalization.go`, `internal/config/parse.go`, `internal/config/weight.go`, `config.example.yaml` — wire `{"commandcode-api-key", "commandcode"}` v8 group/flat mapping, sanitization, weight validation, and example docs.
- Create: `internal/config/commandcode_v8_test.go` — v8 round-trip, default `base-url`, weight validation, and v7 `api-key-entries` rejection tests.
- Create: `internal/registry/models/commandcode_models.json`, `internal/registry/commandcode_models.go`, `internal/registry/commandcode_models_updater.go`, `internal/registry/commandcode_models_test.go` — embedded catalog, `moego/json` parser/validator, `GetCommandCodeModels()`.
- Modify: `internal/registry/catalog_config.go`, `internal/registry/catalog_sources.go`, `internal/registry/model_definitions.go`, `internal/api/handlers/management/model_definitions.go`, `docs/management-api-v8.md` — add `models.commandcode-catalog` 4th catalog source and `?channel=commandcode` static definitions.
- Create: `internal/translator/commandcode/openai/chat-completions/{init.go,commandcode_openai_request.go,commandcode_openai_response.go,commandcode_openai_request_test.go,commandcode_openai_response_test.go}` — envelope builder, shared tool converter, and OpenAI Chat translator.
- Create: `internal/translator/commandcode/claude/{init.go,commandcode_claude_request.go,commandcode_claude_response.go,commandcode_claude_request_test.go,commandcode_claude_response_test.go}` — native Claude Messages ↔ CommandCode translator.
- Create: `internal/translator/commandcode/openai/responses/{init.go,commandcode_openai-responses_request.go,commandcode_openai-responses_response.go,commandcode_openai-responses_test.go}` — composed OpenAI Responses ↔ CommandCode translator.
- Create: `internal/translator/commandcode/interactions/{init.go,interactions_commandcode_request.go,interactions_commandcode_response.go,interactions_commandcode_test.go}` — composed Interactions ↔ CommandCode translator.
- Modify: `internal/translator/init.go` — blank-import all 4 CommandCode translator packages.
- Create: `internal/runtime/executor/helps/commandcode.go`, `internal/runtime/executor/helps/commandcode_test.go` — NDJSON usage parser, terminal detector, incomplete-stream status error.
- Create: `internal/runtime/executor/commandcode_executor.go`, `internal/runtime/executor/commandcode_executor_execute.go`, `internal/runtime/executor/commandcode_executor_stream.go`, `internal/runtime/executor/commandcode_executor_test.go` — `CommandCodeExecutor`.
- Modify: `internal/watcher/synthesizer/config.go`, `internal/watcher/synthesizer/config_test.go`, `internal/watcher/clients.go`, `internal/watcher/diff/config_diff.go`, `internal/watcher/diff/config_diff_test.go`, `internal/api/server_reload.go` — credential synthesis, counts, and config diffing.
- Modify: `internal/api/handlers/management/config_auth_index.go`, `internal/api/handlers/management/api_tools.go`, `internal/api/handlers/management/config_apikey_disable.go`, plus `internal/api/handlers/management/config_commandcode_v8_test.go` — v8 management `auth_index`, `/api-call` proxy lookup, disable helper.
- Modify: `sdk/cliproxy/providers.go`, `sdk/cliproxy/types.go`, `sdk/cliproxy/service_executors.go`, `sdk/cliproxy/service_models.go`, `sdk/cliproxy/auth/types.go`, `sdk/cliproxy/auth/conductor_models.go`, `sdk/cliproxy/auth/conductor_request_scoped_errors.go` — SDK registration, model alias resolution, and request-scoped errors.

### Frontend (`/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`)
- Create: `src/assets/icons/commandcode.svg` — CommandCode provider SVG mark.
- Modify: `src/types/config.ts`, `src/stores/useConfigStore.ts`, `src/services/api/providers.ts`, `src/services/api/transformers.ts`, `src/services/api/models.ts` — `commandcode` native provider family, group normalization, `/provider/v1/models` discovery API.
- Modify: `src/features/providers/types.ts`, `src/features/providers/nativeSections.ts`, `src/features/providers/descriptors.ts`, `src/features/providers/brandLogos.ts`, `src/features/providers/adapters.ts`, `src/features/providers/useProviderWorkbench.ts`, `src/features/providers/sheets/forms/BaseProviderForm.tsx`, `src/features/providers/sheets/forms/useModelDiscovery.ts` — workbench UI & form integration.
- Modify: `src/types/routing.ts`, `src/services/api/routing.ts`, `src/features/routing/components/MemberCard.tsx`, `src/features/dashboard/hooks/useDashboardOverview.ts`, `src/features/dashboard/utils.ts` — routing board family & dashboard totals.
- Modify: `src/types/visualConfig.ts`, `src/features/config/visualConfigAdditions.ts`, `src/features/config/components/sections/SectionAdvanced.tsx`, `src/features/config/constants.ts`, `src/features/config/searchIndex.ts`, `src/i18n/locales/{en,ko,ru,tr,vi,zh-CN,zh-TW}.json` — 4th model catalog source editor & translations.
- Create/Modify: `tests/commandcodeProvider.test.ts`, `tests/visualConfigAdditions.test.ts` — frontend unit tests.

---

### Task 1: Config Schema, v8 Key Family Mapping & Normalization

**Files:**
- Modify: `internal/constant/constant.go:28-30`
- Modify: `internal/config/config_types.go:1264-1276`
- Modify: `internal/config/config.go:167-176`
- Modify: `sdk/config/config.go:38-45`
- Modify: `internal/config/config_v8.go:70-75`
- Modify: `internal/config/config_yaml.go:989`
- Modify: `internal/config/config_normalization.go:399-435`
- Modify: `internal/config/parse.go:170-185`
- Modify: `internal/config/weight.go:27-31,135-145`
- Modify: `config.example.yaml`
- Create: `internal/config/commandcode_v8_test.go`

**Interfaces:**
- Produces:
  - `constant.CommandCode = "commandcode"`
  - `type CommandCodeKey = CodexKey` and `type CommandCodeModel = CodexModel` (in `internal/config` and `sdk/config`)
  - `Config.CommandCodeKey []CommandCodeKey` (`yaml:"commandcode-api-key" json:"commandcode-api-key"`)
  - `func (cfg *Config) SanitizeCommandCodeKeys()` (trims `APIKey`/`BaseURL`, drops blank `APIKey`, defaults `BaseURL` to `"https://api.commandcode.ai"`, normalizes `Prefix`, `Headers`, `ExcludedModels`, clears `AlphaSearch = false`)

- [ ] **Step 1: Write failing config & v8 layout tests in `internal/config/commandcode_v8_test.go`**

Write tests covering:
- `TestCommandCodeV8GroupsExpandAndSanitize`: loads a v8 YAML with `config-version: 8` and `api-keys.commandcode` containing two keys (one group omitting `base-url`, second key overriding `proxy-url` and `weight: 2`); asserts `len(cfg.CommandCodeKey) == 2`, `BaseURL == "https://api.commandcode.ai"`, `Group == "primary"`, key weights `0` (unset) and `2`, and blank `api-key` entries dropped.
- `TestCommandCodeV8RoundTripProjection`: calls `ProjectV8ConfigLayout` on flat `commandcode-api-key` YAML and asserts projection under `api-keys.commandcode` with `keys:`.
- `TestCommandCodeWeightValidation`: asserts `weight: -1` under `api-keys.commandcode[0].keys[0]` fails `LoadConfig` / weight validation with `"commandcode-api-key[0].weight"`.
- `TestCommandCodeRejectsLegacyV7ApiKeyEntries`: loads v7 YAML `commandcode-api-key: [{name: primary, api-key-entries: [{api-key: user_1}]}]` via `ValidateV8Config` (rejected as legacy root in v8) and `UnmarshalYAML` + `SanitizeCommandCodeKeys` (no silent migration of `api-key-entries`: `len(cfg.CommandCodeKey) == 0` when top-level `api-key` is absent, and `ValidateV8Config` returns an error).

- [ ] **Step 2: Run config tests to verify failure**

Run: `go test -v -run TestCommandCode ./internal/config`
Expected: FAIL (compile error: `cfg.CommandCodeKey` / `SanitizeCommandCodeKeys` undefined).

- [ ] **Step 3: Implement `CommandCode` constant, config types, v8 family mapping, sanitization, weight check, and `config.example.yaml` docs**

- Add `CommandCode = "commandcode"` to `internal/constant/constant.go`.
- Add `CommandCodeKey` & `CommandCodeModel` aliases in `internal/config/config_types.go` and `sdk/config/config.go`; add `CommandCodeKey []CommandCodeKey` (`yaml:"commandcode-api-key" json:"commandcode-api-key"`) to `Config` in `internal/config/config.go`.
- Add `{"commandcode-api-key", "commandcode"}` to `v8KeyFamilies` in `internal/config/config_v8.go` and add `"commandcode-api-key"` to the map-field `switch parent` in `internal/config/config_yaml.go:989`.
- Implement `SanitizeCommandCodeKeys()` in `internal/config/config_normalization.go` and invoke it in `sanitizeStartupConfig()` in `internal/config/parse.go`.
- Add `"commandcode-api-key": {}` and `cfg.CommandCodeKey` loop in `internal/config/weight.go`.
- Document `#   commandcode:` under `# api-keys:` and `#   commandcode-catalog: ""` under `models:` in `config.example.yaml`.

- [ ] **Step 4: Run config package tests**

Run: `gofmt -w internal/constant internal/config sdk/config && go test ./internal/config/...`
Expected: PASS.

- [ ] **Step 5: Commit Task 1**

```bash
git add internal/constant/constant.go internal/config/ sdk/config/config.go config.example.yaml
git commit -m "feat(config): add CommandCode v8 API key family and normalization"
```

---

### Task 2: CommandCode Model Catalog (`commandcode-catalog`)

**Files:**
- Create: `internal/registry/models/commandcode_models.json`
- Create: `internal/registry/commandcode_models.go`
- Create: `internal/registry/commandcode_models_updater.go`
- Create: `internal/registry/commandcode_models_test.go`
- Modify: `internal/registry/catalog_config.go:10-28`
- Modify: `internal/registry/catalog_sources.go:134-142,415-445,595-679`
- Modify: `internal/registry/model_definitions.go:475-486`
- Modify: `internal/api/handlers/management/model_definitions.go:38-61`
- Modify: `docs/management-api-v8.md`

**Interfaces:**
- Produces:
  - `CatalogSources.CommandCodeCatalog string` (`yaml:"commandcode-catalog" json:"commandcode-catalog,omitempty"`)
  - `CatalogRefreshResult.CommandCodeCatalog string` (`json:"commandcode_catalog"`) + `"commandcode-catalog"` entry in `CatalogRefreshResult.Catalogs`
  - `func GetCommandCodeModels() []*ModelInfo`
  - `func ValidateCommandCodeModelsJSON(data []byte) ([]*ModelInfo, error)`
  - `func StartCommandCodeModelsUpdater(ctx context.Context)`

- [ ] **Step 1: Write failing catalog unit tests in `internal/registry/commandcode_models_test.go`**

Include:
- `TestEmbeddedCommandCodeModelsLoaded`: `GetCommandCodeModels()` returns the 13 baseline models (`deepseek/deepseek-v4-pro` .. `stepfun/Step-3.5-Flash`), all with `OwnedBy == "commandcode"` and `Type == "commandcode"`, and mutating the returned slice does not mutate subsequent calls.
- `TestValidateCommandCodeModelsJSON_DedupeAndRejectEmpty` *(Review Focus #5)*:
  - Rejects `{}`, `{"object":"list","data":[]}`, and entries with blank `id` with non-nil error, leaving `GetCommandCodeModels()` intact.
  - Deduplicates `[{"id":" deepseek/deepseek-v4-pro ","name":"DS Pro","context_length":131072},{"id":"deepseek/deepseek-v4-pro","name":"Duplicate"}]` into 1 entry with `ID == "deepseek/deepseek-v4-pro"`, `DisplayName == "DS Pro"`, `ContextLength == 131072`, `InputTokenLimit == 131072`.
- `TestCatalogSourcesValidateCommandCodeCatalog`: `CatalogSources{CommandCodeCatalog: "relative/path.json"}.Validate()` fails mentioning `"models.commandcode-catalog"`; `https://example.com/models.json` and `/abs/models.json` pass.
- `TestRefreshModelCatalogsIncludesCommandCode`: serves a mock `httptest.Server` returning `{"object":"list","data":[{"id":"cc/test-1","name":"CC Test 1"}]}`, sets `CatalogSources{CommandCodeCatalog: srv.URL}`, calls `RefreshModelCatalogsWithPolicy`, and asserts `res.CommandCodeCatalog == srv.URL`, `res.Catalogs["commandcode-catalog"].Refreshed == true`, `"commandcode"` in `res.ChangedProviders`, and `GetStaticModelDefinitionsByChannel("commandcode")` contains `"cc/test-1"` (restore embedded catalog in `t.Cleanup`).

- [ ] **Step 2: Run registry tests to verify failure**

Run: `go test -v -run "TestEmbeddedCommandCode|TestValidateCommandCode|TestCatalogSourcesValidateCommandCode|TestRefreshModelCatalogsIncludesCommandCode" ./internal/registry`
Expected: FAIL (`GetCommandCodeModels` / `CommandCodeCatalog` undefined).

- [ ] **Step 3: Implement embedded JSON, `commandcode_models.go`, `commandcode_models_updater.go`, and `catalog_sources.go` / management wiring**

- Create `internal/registry/models/commandcode_models.json` with the 13 baseline models from Spec §3 in `{"object":"list","data":[...]}` format.
- Implement `internal/registry/commandcode_models.go` using `//go:embed models/commandcode_models.json` and `github.com/MoeForge/moego/json` (`ValidateCommandCodeModelsJSON`, `loadCommandCodeModelsFromBytes`, `GetCommandCodeModels`).
- Implement `internal/registry/commandcode_models_updater.go` with `var commandCodeModelsURLs = []string{"https://api.commandcode.ai/provider/v1/models"}` and `StartCommandCodeModelsUpdater(ctx context.Context)`.
- Update `CatalogSources` (`catalog_config.go`), `commandCodeCatalogUpdater` + `RefreshModelCatalogsWithPolicyAndProxy` (`wg.Add(4)`) + `configureCatalogs` + `effectiveCatalogSources` (`home == true` sets `commandcode = "disabled"`; `local == true && source == ""` sets `embeddedCatalogSource`) in `catalog_sources.go`.
- Add `case "commandcode": return GetCommandCodeModels()` to `GetStaticModelDefinitionsByChannel` in `internal/registry/model_definitions.go`.
- Add `"commandcode_catalog": result.CommandCodeCatalog` to both JSON responses in `internal/api/handlers/management/model_definitions.go`, and list `commandcode` in `docs/management-api-v8.md`.

- [ ] **Step 4: Run registry and management handler tests**

Run: `gofmt -w internal/registry internal/api/handlers/management && go test ./internal/registry/... ./internal/api/handlers/management/...`
Expected: PASS.

- [ ] **Step 5: Commit Task 2**

```bash
git add internal/registry/ internal/api/handlers/management/model_definitions.go docs/management-api-v8.md
git commit -m "feat(registry): add CommandCode model catalog source and updater"
```

---

### Task 3: OpenAI Chat Completions ↔ CommandCode Translator & Shared Envelope

**Files:**
- Create: `internal/translator/commandcode/openai/chat-completions/init.go`
- Create: `internal/translator/commandcode/openai/chat-completions/commandcode_openai_request.go`
- Create: `internal/translator/commandcode/openai/chat-completions/commandcode_openai_response.go`
- Create: `internal/translator/commandcode/openai/chat-completions/commandcode_openai_request_test.go`
- Create: `internal/translator/commandcode/openai/chat-completions/commandcode_openai_response_test.go`

**Interfaces:**
- Consumes: `constant.OpenAI`, `constant.CommandCode`
- Produces (package `chat_completions`):
  - `func BuildCommandCodeEnvelopeDoc(modelName string, stream bool) *ojson.Doc`
  - `func ConvertToolsRaw(tools ojson.Result) ([]byte, bool)`
  - `func ConvertOpenAIRequestToCommandCode(modelName string, rawJSON []byte, stream bool) ([]byte, error)`
  - `func ConvertCommandCodeResponseToOpenAI(ctx context.Context, modelName string, originalRequestRawJSON, requestRawJSON, rawJSON []byte, param *any) [][]byte`
  - `func ConvertCommandCodeResponseToOpenAINonStream(ctx context.Context, modelName string, originalRequestRawJSON, requestRawJSON, rawJSON []byte, param *any) []byte`

- [ ] **Step 1: Write failing request & response tests in `commandcode_openai_request_test.go` and `commandcode_openai_response_test.go`**

Port the behavioral assertions from `/Users/MAC/Workspace/CLIProxyAPI/internal/translator/commandcode/openai/chat-completions/*_test.go` using `moego/ojson`:
- Envelope fields (`threadId` UUID, `config.environment == runtime.GOOS`, `params.model`, `params.stream`, default `max_tokens: 32000`, default `temperature: 0.3`, `max_completion_tokens` / `max_output_tokens` fallback, `top_p`).
- System message extraction into `params.system`, multimodal user text/image parts, assistant `tool_calls` (with backfilled IDs/names) + `tool` role results, and `ConvertToolsRaw` handling both OpenAI `function` tools and Anthropic `input_schema` tools.
- Invalid JSON input returning a non-nil `error` from `ConvertOpenAIRequestToCommandCode`.
- Streaming NDJSON sequence (`text-delta`, `reasoning-delta` → `delta.reasoning_content`, `tool-input-start` + `tool-input-delta` + `tool-call` with missing ID/name backfill, `finish` with `finishReason` mapping + `totalUsage`, and `error` frame) and non-stream folding via `ConvertCommandCodeResponseToOpenAINonStream`.

- [ ] **Step 2: Run package tests to verify failure**

Run: `go test -v ./internal/translator/commandcode/openai/chat-completions`
Expected: FAIL (package/files do not exist yet).

- [ ] **Step 3: Implement `init.go`, `commandcode_openai_request.go`, and `commandcode_openai_response.go` on `moego/ojson`**

Follow behavioral logic from `/Users/MAC/Workspace/CLIProxyAPI/internal/translator/commandcode/openai/chat-completions/`, rewritten strictly on `*ojson.Doc` (`ojson.NewDoc`, `doc.Set`, `doc.SetRaw`, single `doc.Bytes()` at exit) and `ojson.GetBytesNoCopy` / `moego/json` with zero `tidwall` or stdlib `encoding/json` imports. Register `(OpenAI, CommandCode, ...)` in `init.go`.

- [ ] **Step 4: Run package tests**

Run: `gofmt -w internal/translator/commandcode/openai/chat-completions && go test -v ./internal/translator/commandcode/openai/chat-completions`
Expected: PASS.

- [ ] **Step 5: Commit Task 3**

```bash
git add internal/translator/commandcode/openai/chat-completions
git commit -m "feat(translator): add OpenAI chat completions CommandCode translator"
```

---

### Task 4: Claude Messages, OpenAI Responses & Interactions CommandCode Translators

**Files:**
- Create: `internal/translator/commandcode/claude/{init.go,commandcode_claude_request.go,commandcode_claude_response.go,commandcode_claude_request_test.go,commandcode_claude_response_test.go}`
- Create: `internal/translator/commandcode/openai/responses/{init.go,commandcode_openai-responses_request.go,commandcode_openai-responses_response.go,commandcode_openai-responses_test.go}`
- Create: `internal/translator/commandcode/interactions/{init.go,interactions_commandcode_request.go,interactions_commandcode_response.go,interactions_commandcode_test.go}`
- Modify: `internal/translator/init.go`

**Interfaces:**
- Consumes:
  - Task 3: `ccchat.BuildCommandCodeEnvelopeDoc`, `ccchat.ConvertToolsRaw`, `ccchat.ConvertOpenAIRequestToCommandCode`, `ccchat.ConvertCommandCodeResponseToOpenAI`, `ccchat.ConvertCommandCodeResponseToOpenAINonStream`
  - Existing target converters:
    - `oairesp.ConvertOpenAIResponsesRequestToOpenAIChatCompletions(modelName string, inputRawJSON []byte, stream bool) ([]byte, error)`
    - `oairesp.ConvertOpenAIChatCompletionsResponseToOpenAIResponses` & `...NonStream`
    - `oiachat.ConvertInteractionsRequestToOpenAI(modelName string, inputRawJSON []byte, stream bool) ([]byte, error)`
    - `oiachat.ConvertOpenAIResponseToInteractions` & `...NonStream`
- Produces:
  - Registered translators in `sdktranslator.Default()` for `(Claude, CommandCode)`, `(OpenaiResponse, CommandCode)`, and `(Interactions, CommandCode)`, plus blank imports in `internal/translator/init.go` for all 4 CommandCode packages.

- [ ] **Step 1: Write failing tests for Claude, OpenAI Responses, Interactions, and registry `init`**

- `commandcode_claude_request_test.go` & `commandcode_claude_response_test.go`:
  - Top-level `system` (string and block array), `thinking` + `text` + `tool_use` assistant turns, **mixed `[tool_result, text]` user turn preserving exact block order** *(Review Focus #4)*, and tool schema conversion.
  - Streaming Anthropic SSE frames (`message_start` → `thinking` block → `text` block → `tool_use` block with **backfilled missing `toolCallId` and `toolName`** *(Review Focus #4)* → `message_delta` with `stop_reason: "tool_use"` / `"end_turn"` / `"max_tokens"` + usage → `message_stop`) and non-stream folding into a single `{"type":"message",...}` JSON payload.
- `commandcode_openai-responses_test.go`: request composition, streaming NDJSON emitting `response.completed` via single synthetic `[DONE]` after `finish` (never duplicated on trailing lines), and non-stream `response` object.
- `interactions_commandcode_test.go`: request composition, streaming NDJSON emitting terminal interaction event via single synthetic `[DONE]` after `finish`, and non-stream interaction object.

- [ ] **Step 2: Run translator tests to verify failure**

Run: `go test -v ./internal/translator/commandcode/...`
Expected: FAIL (new packages missing).

- [ ] **Step 3: Implement Claude native translator, Responses & Interactions composed translators, and `internal/translator/init.go` imports**

Port the behavioral mapping from `/Users/MAC/Workspace/CLIProxyAPI/internal/translator/commandcode/{claude,openai/responses,interactions}/`, rewritten exclusively with `moego/ojson` and `moego/json`, propagating `(..., error)` on `RequestTransform` functions. Add blank imports for all 4 `internal/translator/commandcode/...` packages in `internal/translator/init.go`.

- [ ] **Step 4: Run full translator test suite**

Run: `gofmt -w internal/translator && go test ./internal/translator/...`
Expected: PASS.

- [ ] **Step 5: Commit Task 4**

```bash
git add internal/translator/commandcode internal/translator/init.go
git commit -m "feat(translator): add Claude, Responses, and Interactions CommandCode translators"
```

---

### Task 5: CommandCode Runtime Executor & NDJSON Helpers

**Files:**
- Create: `internal/runtime/executor/helps/commandcode.go`
- Create: `internal/runtime/executor/helps/commandcode_test.go`
- Create: `internal/runtime/executor/commandcode_executor.go`
- Create: `internal/runtime/executor/commandcode_executor_execute.go`
- Create: `internal/runtime/executor/commandcode_executor_stream.go`
- Create: `internal/runtime/executor/commandcode_executor_test.go`

**Interfaces:**
- Consumes: `config.Config`, `helps.*`, `thinking.ParseSuffix`, `sdktranslator`, `cliproxyauth.Auth`, `cliproxyexecutor.*`, `usage.Detail`
- Produces:
  - `helps.ParseCommandCodeUsage(data []byte) usage.Detail`
  - `helps.ParseCommandCodeUsageLine(line []byte) usage.Detail`
  - `helps.IsCommandCodeTerminalEvent(line []byte) bool`
  - `helps.NewCommandCodeIncompleteStreamError() error` (`StatusCode() == http.StatusRequestTimeout`)
  - `executor.NewCommandCodeExecutor(cfg *config.Config) *CommandCodeExecutor` implementing `cliproxyauth.ProviderExecutor` (`Identifier() == "commandcode"`)

- [ ] **Step 1: Write failing helper & executor tests in `helps/commandcode_test.go` and `commandcode_executor_test.go`**

Include:
- `helps/commandcode_test.go`: `ParseCommandCodeUsageLine` (`totalUsage` preferred over `usage`, camelCase & snake_case token fields, computed `TotalTokens`), `IsCommandCodeTerminalEvent` (`finish`, `error`, `data: {"type":"finish"}`, non-terminal `text-delta`), and `NewCommandCodeIncompleteStreamError().(interface{ StatusCode() int }).StatusCode() == 408`.
- `commandcode_executor_test.go` (using `httptest.NewServer` and blank-importing `_ "github.com/router-for-me/CLIProxyAPI/v8/internal/translator"`):
  - `TestCommandCodeExecutorHeadersAndOverride`: verifies `POST /alpha/generate`, `Authorization: Bearer user_123`, `x-session-id` non-empty UUID, `x-command-code-version: 0.25.7`, `x-cli-environment: cli`, and `auth.Attributes["header:x-cli-environment"] = "custom"` overriding the default.
  - `TestCommandCodeExecutorPayloadRulesAreFinalBarrier` *(Review Focus #3)*: configures `cfg.Payload` override rules setting `params.temperature = 0.9` and `params.stream = false`; verifies upstream receives `params.temperature == 0.9` and `params.stream == false` (proving `doc.Set("params.stream", true)` ran *before* `ApplyPayloadConfigWithRequestDoc`).
  - `TestCommandCodeExecutorStreamLargeLineAndDataPrefix` *(Review Focus #2)*: upstream sends a 100 KiB `tool-call` NDJSON line followed by `data: {"type":"finish","finishReason":"tool-calls","totalUsage":{"promptTokens":10,"completionTokens":20}}`; verifies all chunks arrive without `bufio.ErrTooLong` and only one terminal finish chunk is emitted.
  - `TestCommandCodeExecutorStreamSyntheticFinishOnTruncatedEOF`: upstream closes after `{"type":"text-delta","textDelta":"hi"}` with no `finish`; verifies downstream still receives a synthesized terminal `finish_reason: "stop"` chunk.
  - `TestCommandCodeExecutorNonStreamFoldAndErrors`: verifies `Execute` folds NDJSON into a `chat.completion` JSON response, missing `api_key` returns status `401`, non-2xx upstream returns matching `StatusCode()`, and `CountTokens` returns `501`.

- [ ] **Step 2: Run helper & executor tests to verify failure**

Run: `go test -v -run TestCommandCode ./internal/runtime/executor/helps ./internal/runtime/executor`
Expected: FAIL (undefined symbols).

- [ ] **Step 3: Implement `helps/commandcode.go` and `commandcode_executor{,_execute,_stream}.go`**

- In `internal/runtime/executor/helps/commandcode.go`, implement the 4 helpers using `ojson.GetBytesNoCopy` (no `tidwall`).
- In `commandcode_executor_execute.go`, build `prepareBody`:
  1. Translate original + working payloads to `"commandcode"` (`stream = true`) via `helps.TranslateRequestPairWithAPIKeyModelCompatibilityAndUpdateIntent`.
  2. Wrap working payload in `doc := ojson.NewDoc(translated)`.
  3. Call `helps.ApplyRequestThinkingDoc(doc, req, opts, from.String(), to.String(), e.Identifier(), updatesChanged)`.
  4. Set `doc.Set("params.stream", true)`.
  5. Call `helps.ApplyPayloadConfigWithRequestDoc(e.cfg, baseModel, to.String(), from.String(), "", doc, originalTranslated, requestedModel, requestPath, opts.Headers)`.
  6. Serialize once via `doc.Bytes()`.
- Use `helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)` (timeout `0`), `bufio.Scanner` with 1 MiB buffer (`scanner.Buffer(nil, 1_048_576)`), and strip optional `data:` prefix before passing lines to `TranslateStream` when present.

- [ ] **Step 4: Run executor & helper tests and verify directory hygiene**

Run: `gofmt -w internal/runtime/executor && go test -v -run TestCommandCode ./internal/runtime/executor/helps ./internal/runtime/executor`
Expected: PASS, and `ls internal/runtime/executor/commandcode*` contains only `commandcode_executor*.go` and `commandcode_executor_test.go`.

- [ ] **Step 5: Commit Task 5**

```bash
git add internal/runtime/executor/helps/commandcode.go internal/runtime/executor/helps/commandcode_test.go internal/runtime/executor/commandcode_executor*.go
git commit -m "feat(executor): add native CommandCode NDJSON executor"
```

---

### Task 6: Watcher, SDK Conductor/Service & v8 Management Wiring

**Files:**
- Modify: `internal/watcher/synthesizer/config.go:105-115,279-290`
- Modify: `internal/watcher/synthesizer/config_test.go`
- Modify: `internal/watcher/clients.go:591-615`
- Modify: `internal/watcher/diff/config_diff.go:514-555`
- Modify: `internal/watcher/diff/config_diff_test.go`
- Modify: `internal/api/server_reload.go:238-260`
- Modify: `internal/api/handlers/management/config_auth_index.go:438,572-601`
- Modify: `internal/api/handlers/management/api_tools.go:962-970`
- Modify: `internal/api/handlers/management/config_apikey_disable.go:120-145`
- Create: `internal/api/handlers/management/config_commandcode_v8_test.go`
- Modify: `sdk/cliproxy/types.go:69-77`
- Modify: `sdk/cliproxy/providers.go:40-49`
- Modify: `sdk/cliproxy/service_executors.go:309-315,429-433`
- Modify: `sdk/cliproxy/service_models.go:215-230,704-715,1233-1240`
- Modify: `sdk/cliproxy/auth/types.go:750-758`
- Modify: `sdk/cliproxy/auth/conductor_models.go:692-696,852-856,972-980,1085-1115`
- Modify: `sdk/cliproxy/auth/conductor_request_scoped_errors.go:534-543`

**Interfaces:**
- Consumes: Tasks 1, 2, 5 (`Config.CommandCodeKey`, `registry.GetCommandCodeModels`, `executor.NewCommandCodeExecutor`)
- Produces: End-to-end credential synthesis, model registration (explicit `models` or fallback `GetCommandCodeModels()`), model alias routing, `request-scoped-errors`, and `/v8/management/config` `auth_index` injection.

- [ ] **Step 1: Write failing synthesizer, diff, and v8 management `auth_index` tests**

- In `internal/watcher/synthesizer/config_test.go`: `TestSynthesizeCommandCodeKeys` verifying two keys in `cfg.CommandCodeKey` produce two `*coreauth.Auth` records with `Provider == "commandcode"`, `Attributes["api_key"]`, `Attributes["base_url"] == "https://api.commandcode.ai"`, `Weight`, `ProxyURL`, and `Attributes["config_index"]` `"0"` and `"1"`.
- In `internal/watcher/diff/config_diff_test.go`: `TestDiffCommandCodeKeys` verifying count, `base-url`, `proxy-url`, `prefix`, and `headers` diffs without leaking raw API keys.
- In `internal/api/handlers/management/config_commandcode_v8_test.go` *(Review Focus #1)*:
  - PUT/GET `/v8/management/config/api-keys/commandcode` with a group **omitting `base-url`** and two keys (`[{"name":"primary","keys":[{"api-key":"user_a"},{"api-key":"user_b","weight":2}]}]`), synthesize auths into the manager, then `GET /v8/management/config` and assert both keys in `api-keys.commandcode[0].keys` carry non-empty, distinct `auth_index` values.

- [ ] **Step 2: Run targeted tests to verify failure**

Run: `go test -v -run "TestSynthesizeCommandCode|TestDiffCommandCode|TestCommandCodeV8" ./internal/watcher/synthesizer ./internal/watcher/diff ./internal/api/handlers/management`
Expected: FAIL.

- [ ] **Step 3: Wire synthesizer, watcher, SDK service/conductor, and v8 management helpers**

- `internal/watcher/synthesizer/config.go`: add `synthesizeCommandCodeKeys` calling `s.synthesizeCodexStyleKeys(ctx, ctx.Config.CommandCodeKey, "commandcode")`.
- `internal/watcher/clients.go`, `internal/watcher/diff/config_diff.go`, `internal/api/server_reload.go`: mirror `MetaKey` count logging and field diffing for `CommandCodeKey`.
- `internal/api/handlers/management/config_auth_index.go`: add `"commandcode"` to the provider slice at line 438, and add a `if providerName == "commandcode"` block mirroring `meta` (incrementing `validIdx` for every key node whose trimmed `api-key` is non-empty, regardless of whether group `base-url` is omitted).
- `internal/api/handlers/management/api_tools.go`: add `case "commandcode":` to `resolveAuthProxyURL` using `cfg.CommandCodeKey`.
- `internal/api/handlers/management/config_apikey_disable.go`: add `cfg.CommandCodeKey` loop matching `cfg.XAIKey` / `cfg.MetaKey`. Do **not** edit `/v0/management` routes.
- `sdk/cliproxy/`: add `CommandCodeKeyCount` (`types.go`, `providers.go`), `"commandcode"` + `executor.NewCommandCodeExecutor(cfg)` (`service_executors.go`), `case "commandcode":` using `registry.GetCommandCodeModels()` / `buildCommandCodeConfigModels` (`service_models.go`), `apiPrefix = "commandcode-api-key"` (`auth/types.go`), `case "commandcode":` alias & upstream model resolvers (`auth/conductor_models.go`), and `case "commandcode":` `RequestScopedErrors` lookup (`auth/conductor_request_scoped_errors.go`).

- [ ] **Step 4: Run full backend verification gates**

Run:
```bash
gofmt -w .
git diff --name-only b2e9927fc..HEAD -- '*.go' | xargs grep -nE '"(encoding/json|encoding/base64|regexp|github\.com/tidwall/(gjson|sjson))"' && exit 1 || echo "Imports clean"
git diff --name-only b2e9927fc..HEAD | grep -E 'config_lists\.go' && exit 1 || echo "v0 untouched"
go test ./...
go build -o test-output ./cmd/server && rm test-output
```
Expected: `"Imports clean"`, `"v0 untouched"`, all Go tests PASS, binary compiles cleanly.

- [ ] **Step 5: Commit Task 6**

```bash
git add internal/watcher/ internal/api/ sdk/cliproxy/
git commit -m "feat(commandcode): wire credential synthesis, SDK routing, and v8 management"
```

---

### Task 7: Management Center Frontend — Native Provider Group, Routing, Discovery & 4th Catalog

**Files (all relative to `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`):**
- Create: `src/assets/icons/commandcode.svg`
- Modify: `src/types/config.ts`, `src/stores/useConfigStore.ts`
- Modify: `src/services/api/providers.ts`, `src/services/api/transformers.ts`, `src/services/api/models.ts`
- Modify: `src/features/providers/types.ts`, `src/features/providers/nativeSections.ts`, `src/features/providers/descriptors.ts`, `src/features/providers/brandLogos.ts`, `src/features/providers/adapters.ts`, `src/features/providers/useProviderWorkbench.ts`, `src/features/providers/sheets/forms/BaseProviderForm.tsx`, `src/features/providers/sheets/forms/useModelDiscovery.ts`
- Modify: `src/types/routing.ts`, `src/services/api/routing.ts`, `src/features/routing/components/MemberCard.tsx`
- Modify: `src/features/dashboard/hooks/useDashboardOverview.ts`, `src/features/dashboard/utils.ts`
- Modify: `src/types/visualConfig.ts`, `src/features/config/visualConfigAdditions.ts`, `src/features/config/components/sections/SectionAdvanced.tsx`, `src/features/config/constants.ts`, `src/features/config/searchIndex.ts`
- Modify: `src/i18n/locales/{en,ko,ru,tr,vi,zh-CN,zh-TW}.json`
- Create: `tests/commandcodeProvider.test.ts`
- Modify: `tests/visualConfigAdditions.test.ts`

**Interfaces:**
- Consumes backend v8 contracts:
  - `GET/PUT/PATCH/DELETE /v8/management/config/api-keys/commandcode`
  - `GET /v8/management/models/definitions?channel=commandcode`
  - `POST /v8/management/api-call` → `GET {baseUrl}/provider/v1/models`
  - `models.commandcode-catalog` in `/v8/management/config.yaml`

- [ ] **Step 1: Write failing frontend tests in `tests/commandcodeProvider.test.ts` and `tests/visualConfigAdditions.test.ts`**

- `tests/commandcodeProvider.test.ts`:
  - Normalizes v8 `{"api-keys":{"commandcode":[{"name":"primary","base-url":"https://api.commandcode.ai","keys":[{"api-key":"user_1","weight":2}]}]}}` into `config.commandcodeApiKeys` and `config.providerGroups.commandcode`.
  - Verifies `isNativeFamily('commandcode') === true`, `PROVIDER_DESCRIPTORS.commandcode.supportsTestModel === false`, `PROVIDER_DESCRIPTORS.commandcode.baseUrlRequired === false`, and `commandcodeToResource` builds a `ProviderResource` with `brand: 'commandcode'`.
  - Verifies `modelsApi.fetchCommandCodeModelsViaApiCall('https://api.commandcode.ai', 'user_1')` dispatches `GET https://api.commandcode.ai/provider/v1/models` with `Authorization: Bearer user_1` through `apiCallApi.request` and normalizes `data: [{id, name}]`.
  - Verifies `'commandcode'` is in `ROUTING_KEY_FAMILIES`.
- `tests/visualConfigAdditions.test.ts`:
  - Verifies `models.commandcode-catalog` reads into `values.commandcodeModelCatalog`, validates `https://...` and `/abs/path.json` while rejecting `relative/path.json` (`invalid_catalog_source`), and writes back to `models.commandcode-catalog`.

- [ ] **Step 2: Run Bun tests to verify failure**

Run (in `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`):
`bun test tests/commandcodeProvider.test.ts tests/visualConfigAdditions.test.ts`
Expected: FAIL.

- [ ] **Step 3: Implement CommandCode native provider group, model discovery, routing family, and 4th model catalog UI**

- Add `src/assets/icons/commandcode.svg` (`24x24` `currentColor` command-prompt mark `>_`) and register `commandcode: { src: commandcodeLogo, transparent: true }` in `brandLogos.ts`.
- Add `'commandcode'` to `ProviderFamily` (`src/services/api/providers.ts` + `getCommandCodeConfigs` / `createCommandCodeConfig` / `updateCommandCodeConfig` / `deleteCommandCodeConfig`), `normalizeConfigResponse` (`src/services/api/transformers.ts`: `config.commandcodeApiKeys = normalizeProviderGroups(at('api-keys.commandcode'), 'commandcode')`, plus `providerGroups.commandcode`), `Config` (`src/types/config.ts`), and `useConfigStore.ts`.
- Add `fetchCommandCodeModelsViaApiCall` in `src/services/api/models.ts` building `{trimmedBase}/provider/v1/models` (defaulting empty base to `https://api.commandcode.ai`), and wire `'commandcode'` into `MODEL_DISCOVERY_BRANDS` & `useModelDiscovery.ts`.
- Add `'commandcode'` to `ProviderBrand` (`src/features/providers/types.ts`), `nativeFamilies` (`nativeSections.ts`), `PROVIDER_DESCRIPTORS` + `PROVIDER_BRAND_ORDER` (`descriptors.ts`), `adapters.ts`, `useProviderWorkbench.ts`, and prefill `COMMANDCODE_API_BASE_URL = 'https://api.commandcode.ai'` on create in `BaseProviderForm.tsx` (do **not** enable `testModel` or `singleConnectivity` for `commandcode`).
- Add `'commandcode'` to `ROUTING_KEY_FAMILIES` (`src/types/routing.ts`), `KEY_FAMILY_CHANNELS` (`src/services/api/routing.ts`), `MemberCard.tsx`, and dashboard key totals (`useDashboardOverview.ts`, `src/features/dashboard/utils.ts`).
- Add `commandcodeModelCatalog` (`models.commandcode-catalog`) to `src/types/visualConfig.ts`, `src/features/config/visualConfigAdditions.ts`, `SectionAdvanced.tsx`, `src/features/config/constants.ts`, `src/features/config/searchIndex.ts`, and add provider + catalog labels across all 7 locale JSON files (`en`, `ko`, `ru`, `tr`, `vi`, `zh-CN`, `zh-TW`) — also check `tests/configOAuthBehaviorUi.test.ts` if it asserts exact field counts on `SectionAdvanced`.

- [ ] **Step 4: Run full frontend verification gate**

Run (in `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`):
`bun run verify`
Expected: `bun test`, `bun run lint`, and `bun run build` all PASS with 0 errors.

- [ ] **Step 5: Commit Task 7 (in `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`)**

```bash
cd /Users/MAC/Workspace/Cli-Proxy-API-Management-Center
git add src/ tests/
git commit -m "feat(commandcode): add CommandCode native provider group and model catalog source"
```
