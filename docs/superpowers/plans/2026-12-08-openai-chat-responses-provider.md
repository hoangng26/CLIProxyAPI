# OpenAI Chat Responses Provider Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add `openai-chat-responses` as a first-class named multi-key provider across the v8 CLIProxyAPI backend (HTTP + Responses WebSockets, 5 client protocols) and the Management Center frontend (`v1.29.5`).

**Architecture:** The backend registers `api-keys.openai-chat-responses` in v8 config (`OpenAIChatResponses` groups expanding `keys` ↔ `api-key-entries`), synthesizes per-key/keyless `Auth` records under `openai-chat-responses-<name>` with `responses_name` attributes, and binds `OpenAIChatResponsesAutoExecutor` (HTTP + `codexWebsocketSession`-backed WebSockets) supporting `openai`, `openai-response`, `claude`, `gemini`, and `interactions`. The frontend adds `openaiChatResponses` as a named multi-key provider brand with `ApiKeyEntriesEditor`, `websockets` toggle, `/v1/models` drawer discovery, and `test-model` connectivity probes.

**Tech Stack:** Go 1.26+, Gin, `gopkg.in/yaml.v3`, `github.com/MoeForge/moego/{json,ojson}`, `github.com/gorilla/websocket`; React 19, TypeScript 6, Zustand 5, Bun test / ESLint / Vite.

**Spec:** [2026-12-08-openai-chat-responses-provider-design.md](file:///Users/MAC/orca/workspaces/CLIProxyAPI/feature-openai-chat-response-provider/docs/superpowers/specs/2026-12-08-openai-chat-responses-provider-design.md)

## Global Constraints

- Zero `github.com/tidwall/gjson`, `github.com/tidwall/sjson`, or Go stdlib `encoding/json`, `encoding/base64`, `regexp` in new or modified Go files; always use `github.com/MoeForge/moego/{json,ojson,base64,regexp}`.
- Perform all JSON mutations on `*ojson.Doc` (`ojson.NewDoc` / `ojson.NewDocString`), serializing once at the exit (`doc.Bytes()`).
- Apply user `payload` rules (`helps.NewPayloadFinalizer` / `helps.FinalizePayloadDoc`) **once** as the final semantic barrier before sending; no business fields may change afterwards.
- Keep `internal/runtime/executor/` free of non-executor helper files; place stateless helpers in `internal/runtime/executor/helps/`.
- Zero post-connect network timeouts on upstream HTTP requests (`timeout = 0`).
- Zero modifications to deprecated `/v0/management` endpoints (`config_lists.go`).
- Run `gofmt -w .`, `go test ./...`, and `go build -o test-output ./cmd/server && rm test-output` in backend; run `bun run verify` in frontend.

## Review Focus

- **Auth attribute isolation from `openai-compatibility`:** Synthesized `openai-chat-responses` auths must use `responses_name` (never `compat_name`) so `openAICompatInfoFromAuth` never captures them onto `OpenAICompatExecutor` (pinned in Tasks 2 & 4).
- **Non-stream bare `Response` JSON vs SSE fallback across all 5 client formats:** Upstream `/responses` returning bare `{"object":"response",...}` or streaming SSE when `stream: false` was sent must both wrap/fold cleanly before `sdktranslator.TranslateNonStream` (pinned in Task 5).
- **Payload finalizer barrier ordering:** User `requests.payload` override/default/filter rules must override built-in `model`, `stream`, `thinking`, and `prompt_cache_key` values on HTTP and WebSocket paths (pinned in Tasks 5 & 6).
- **Lossless v8 management & keyless preservation:** Updating `api-keys.openai-chat-responses` or toggling `disabled` via v8 API or Management Center must preserve keyless entries, per-key `websockets`/`connection-pool` overrides, redacted `api-key` values, and never persist `auth_index` (pinned in Tasks 3 & 7).
- **WebSocket replay gating & fallback:** Downstream WebSocket requests with `websockets: false` fall back to HTTP, or return `NewUpstreamWebsocketReplayRequiredError()` when `RequiredUpstreamWebsocket(ctx)` is set, and close upstream sessions cleanly on teardown (pinned in Task 6).

---

## File Structure

### Backend (`/Users/MAC/orca/workspaces/CLIProxyAPI/feature-openai-chat-response-provider`)
- Modify: `internal/constant/constant.go` — add `OpenAIChatResponses = "openai-chat-responses"`.
- Modify: `internal/util/provider.go` — add `OpenAIChatResponsesProviderKey(name string) string`.
- Modify: `internal/config/config_types.go`, `internal/config/config.go`, `sdk/config/config.go` — add `OpenAIChatResponses`, `OpenAIChatResponsesAPIKey`, `Config.OpenAIChatResponses`.
- Modify: `internal/config/config_v8.go`, `config_yaml.go`, `parse.go`, `weight.go`, `clone.go`, `config_normalization.go`, `config.example.yaml` — register v8 key family `openai-chat-responses`, validate names/base-urls/weights, deep-clone, normalize.
- Create: `internal/config/openai_chat_responses_v8_test.go` — v8 config round-trip and validation tests.
- Modify: `internal/watcher/diff/config_diff.go`, `internal/watcher/synthesizer/config.go`, `internal/watcher/clients.go`, `internal/api/server_reload.go` — diff, auth synthesis, reload counts.
- Create: `internal/watcher/synthesizer/openai_chat_responses_test.go`, `internal/watcher/diff/openai_chat_responses_diff_test.go`.
- Modify: `internal/api/handlers/management/config_auth_index.go`, `api_tools.go`, `api_key_usage.go` — v8 `auth_index`, `/api-call` proxy/token injection, usage attribution.
- Create: `internal/api/handlers/management/config_openai_chat_responses_v8_test.go`.
- Modify: `sdk/cliproxy/service_auth.go`, `service_executors.go`, `service_models.go`, `providers.go`, `types.go`, `sdk/cliproxy/auth/{api_key_model_capabilities.go,conductor_models.go,conductor_request_scoped_errors.go}`, `sdk/cliproxy/usage/accounting.go`, `internal/registry/model_registry.go` — executor registration, model/capability routing, error rules, token accounting.
- Create: `sdk/cliproxy/service_openai_chat_responses_test.go`, `sdk/cliproxy/auth/openai_chat_responses_routing_test.go`.
- Create: `internal/runtime/executor/helps/openai_chat_responses.go`, `internal/runtime/executor/helps/openai_chat_responses_test.go` — URL/WS normalization and non-stream Response wrapper helpers.
- Create: `internal/runtime/executor/openai_chat_responses_executor.go`, `openai_chat_responses_executor_request.go`, `openai_chat_responses_executor_execute.go`, `openai_chat_responses_executor_stream.go`, `openai_chat_responses_websockets_executor.go` (plus minimal shared helper extraction in `codex_websockets_connection.go` / `codex_websockets_session.go` if needed).
- Create: `internal/runtime/executor/openai_chat_responses_executor_test.go`, `openai_chat_responses_websockets_test.go`, `internal/api/openai_chat_responses_integration_test.go`.

### Frontend (`/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`)
- Modify: `src/types/provider.ts`, `src/types/config.ts`, `src/stores/useConfigStore.ts` — add `OpenAIChatResponsesProviderConfig`, `openaiChatResponses`, `'openai-chat-responses'`.
- Modify: `src/services/api/transformers.ts`, `src/services/api/providers.ts` — normalize/serialize `api-keys.openai-chat-responses` and add v8 CRUD methods.
- Modify: `src/components/providers/utils.ts`, `src/features/providers/{types,descriptors,adapters,brandLogos,resourceView,useProviderWorkbench}.ts`, `src/features/providers/components/{ProviderPicker,ResourceCard}.tsx`, `src/features/providers/sheets/ResourceDetailView.tsx`, `src/features/providers/sheets/forms/{BaseProviderForm,useModelDiscovery,useConnectivityTest}.ts` — workbench, multi-key form, `websockets` toggle, `/v1/models` discovery, `test-model` probe.
- Modify: `src/features/dashboard/hooks/useDashboardOverview.ts`, `src/features/dashboard/utils.ts`, `src/features/routing/components/MemberCard.tsx`, `src/i18n/locales/{en,ko,ru,tr,vi,zh-CN,zh-TW}.json` — dashboard/routing counts, labels, translations.
- Create: `tests/openaiChatResponsesProvider.test.ts` — normalization, CRUD, adapter, endpoint/discovery/probe, dashboard/routing/i18n tests.

---

### Task 1: Config Types, v8 Key Family Registration & Normalization

**Files:**
- Modify: `internal/constant/constant.go:30-33`
- Modify: `internal/util/provider.go:15-28`
- Modify: `internal/config/config_types.go:1380-1496`
- Modify: `internal/config/config.go:205-225`, `sdk/config/config.go`
- Modify: `internal/config/config_v8.go:70-76,427-440,503-525`
- Modify: `internal/config/config_yaml.go:989-1050`, `internal/config/parse.go`, `internal/config/weight.go:40-165`, `internal/config/clone.go`
- Modify: `internal/config/config_normalization.go:355-377` (and `sanitizeStartupConfig` caller)
- Modify: `config.example.yaml`
- Test: `internal/config/openai_chat_responses_v8_test.go`

**Interfaces:**
- Produces:
  - `constant.OpenAIChatResponses = "openai-chat-responses"`
  - `util.OpenAIChatResponsesProviderKey(name string) string`
  - `config.OpenAIChatResponses`, `config.OpenAIChatResponsesAPIKey`, `config.Config.OpenAIChatResponses []OpenAIChatResponses`
  - `(cfg *config.Config) SanitizeOpenAIChatResponses()`

- [ ] **Step 1: Write the failing test**

Create `internal/config/openai_chat_responses_v8_test.go`:
- `TestV8OpenAIChatResponsesRoundTripAndNormalization`: parses v8 YAML with `api-keys.openai-chat-responses` (two named groups, `websockets: true`, per-key `websockets: false` & `null` inheritance, `keys` with `weight` and `proxy-url`, `models`, `headers`, `connection-pool`), verifies `Config.OpenAIChatResponses` fields, `APIKeyEntries`, `Websockets` inheritance values, and re-projects to v8 YAML keeping `keys` (not `api-key-entries`) and stripping `auth_index`.
- `TestV8OpenAIChatResponsesValidation`: rejects empty `name`, duplicate `name` (case-insensitive), invalid/non-HTTP(S) `base-url`, and out-of-range `weight` (`0` or `1000001`), while preserving keyless `keys: []` groups and `/v1` `base-url` values.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test -v -run TestV8OpenAIChatResponses ./internal/config`
Expected: FAIL (missing `OpenAIChatResponses` types/fields).

- [ ] **Step 3: Implement constant, provider key, config types, v8 mapping, normalization & example**

- Add `OpenAIChatResponses = "openai-chat-responses"` in `internal/constant/constant.go`.
- Add `OpenAIChatResponsesProviderKey(name string) string` in `internal/util/provider.go` (`"openai-chat-responses-" + lowerTrimmed`, fallback `"openai-chat-responses"`).
- Define `OpenAIChatResponses` (mirroring `OpenAICompatibility` + `Websockets bool`) and `OpenAIChatResponsesAPIKey` (mirroring `OpenAICompatibilityAPIKey` + `Websockets *bool`) in `internal/config/config_types.go`, add `OpenAIChatResponses []OpenAIChatResponses` to `Config` in `internal/config/config.go`, and re-export in `sdk/config/config.go` if aliased.
- Register `{"openai-chat-responses", "openai-chat-responses"}` in `v8KeyFamilies` (`internal/config/config_v8.go`) and mirror `"openai-compatibility"` handling in `expandV8Groups`, `groupLegacyKeys`, `config_yaml.go`, `parse.go`, `weight.go`, and `clone.go`.
- Implement `(cfg *Config) SanitizeOpenAIChatResponses()` in `internal/config/config_normalization.go` (invoked from `sanitizeStartupConfig`): trim strings, trim trailing `/` on `BaseURL`, normalize `Prefix`/`Headers`/`Models`/`ConnectionPool`, reject empty/duplicate `Name` or non-HTTP(S) `BaseURL`, preserve keyless groups.
- Document `api-keys.openai-chat-responses` in `config.example.yaml`.

- [ ] **Step 4: Run test to verify it passes**

Run: `go test -v -run TestV8OpenAIChatResponses ./internal/config`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/constant/constant.go internal/util/provider.go internal/config/ sdk/config/config.go config.example.yaml
git commit -m "feat(config): add openai-chat-responses v8 key family and normalization"
```

---

### Task 2: Watcher Diff, Auth Synthesizer & Reload Counts

**Files:**
- Modify: `internal/watcher/diff/config_diff.go`
- Modify: `internal/watcher/synthesizer/config.go`
- Modify: `internal/watcher/clients.go`, `internal/api/server_reload.go`
- Test: `internal/watcher/synthesizer/openai_chat_responses_test.go`, `internal/watcher/diff/openai_chat_responses_diff_test.go`

**Interfaces:**
- Consumes: `config.OpenAIChatResponses`, `util.OpenAIChatResponsesProviderKey`
- Produces:
  - Synthesized `*coreauth.Auth` records with `Provider: util.OpenAIChatResponsesProviderKey(group.Name)`, `Attributes["responses_name"] = group.Name` (never `compat_name`), `Attributes["provider_key"]`, `Attributes["base_url"]`, `Attributes["websockets"]` (`"true"`/`"false"`), `Attributes["config_index"]`, `Attributes["models_hash"]`, `Attributes["api_key"]`, `Attributes["priority"]`, `Attributes["weight"]`, `Attributes["header:*"]`.
  - `diff` detection for `OpenAIChatResponses` slice changes.

- [ ] **Step 1: Write the failing tests**

Create `internal/watcher/synthesizer/openai_chat_responses_test.go` and `internal/watcher/diff/openai_chat_responses_diff_test.go`:
- Assert multi-key and keyless groups synthesize `Auth` records with `Provider == "openai-chat-responses-<name>"`, `Attributes["responses_name"] == group.Name`, **empty** `Attributes["compat_name"]`, per-key `websockets` override (`true`/`false`) falling back to `group.Websockets`, merged `ProxyConnectionPool`, `DisableCooling`/`RequestRetry`/`RequestScopedErrors` in `Metadata`, and `Disabled: true` groups skipped.
- Assert `config_diff` detects changes to `Websockets`, per-key `Websockets`, `BaseURL`, `Models`, and `APIKeyEntries`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test -v -run OpenAIChatResponses ./internal/watcher/...`
Expected: FAIL.

- [ ] **Step 3: Implement synthesizer, diff & reload logging**

- Extract or share common group-auth attribute population where helpful in `internal/watcher/synthesizer/config.go` while synthesizing `cfg.OpenAIChatResponses` using `"responses_name"` instead of `"compat_name"`, `idKind := fmt.Sprintf("openai-chat-responses:%s", providerName)`, and resolved `"websockets"` attribute (`*entry.Websockets` if non-nil, else `group.Websockets`).
- Update `internal/watcher/diff/config_diff.go`, `internal/watcher/clients.go`, and `internal/api/server_reload.go` for `OpenAIChatResponses` diffs and active key counts.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test -v -run OpenAIChatResponses ./internal/watcher/...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/watcher/ internal/api/server_reload.go
git commit -m "feat(watcher): synthesize and diff openai-chat-responses auths"
```

---

### Task 3: v8 Management Auth Index, `/api-call` Resolution & API Key Usage

**Files:**
- Modify: `internal/api/handlers/management/config_auth_index.go:454-510`
- Modify: `internal/api/handlers/management/api_tools.go:925-1000`
- Modify: `internal/api/handlers/management/api_key_usage.go:43-55`
- Test: `internal/api/handlers/management/config_openai_chat_responses_v8_test.go`

**Interfaces:**
- Consumes: `Attributes["responses_name"]`, `Attributes["provider_key"]`, `Config.OpenAIChatResponses`
- Produces: v8 `/v8/management/config/api-keys/openai-chat-responses` `auth_index` resolution, `/api-call` `$TOKEN$` + `proxy_url` resolution, and usage bucket key grouping.

- [ ] **Step 1: Write the failing test**

Create `internal/api/handlers/management/config_openai_chat_responses_v8_test.go`:
- `TestV8OpenAIChatResponsesAuthIndexAndCRUD`: GET `/v8/management/config/api-keys/openai-chat-responses` populates `auth_index` on keyed entries and keyless groups; PUT/PATCH with ETag preserves redacted `api-key`, preserves keyless members, and omits `auth_index` from saved YAML.
- `TestOpenAIChatResponsesAPIToolsAndUsage`: `/api-call` injects `Bearer $TOKEN$` and resolves per-key `proxy-url` for `openai-chat-responses` auths; `apiKeyUsageProviderKey` returns lowercase `responses_name`.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test -v -run "TestV8OpenAIChatResponses|TestOpenAIChatResponsesAPITools" ./internal/api/handlers/management`
Expected: FAIL.

- [ ] **Step 3: Implement management helpers (v8 only; leave `/v0/management` untouched)**

- Parameterize the `config_auth_index.go` group-auth-index loop so `"openai-compatibility"` and `"openai-chat-responses"` share one helper matching `config_index` and provider prefix (`"openai-chat-responses"` / `"openai-chat-responses-"`).
- Update `proxyURLFromAPIKeyConfig` and credential resolution in `internal/api/handlers/management/api_tools.go` for `responses_name` / `openai-chat-responses`.
- Update `apiKeyUsageProviderKey` in `internal/api/handlers/management/api_key_usage.go` to check `responses_name` alongside `compat_name`.

- [ ] **Step 4: Run test to verify it passes**

Run: `go test -v -run "TestV8OpenAIChatResponses|TestOpenAIChatResponsesAPITools" ./internal/api/handlers/management`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/api/handlers/management/config_auth_index.go internal/api/handlers/management/api_tools.go internal/api/handlers/management/api_key_usage.go internal/api/handlers/management/config_openai_chat_responses_v8_test.go
git commit -m "feat(management): wire v8 auth_index, api-call, and usage for openai-chat-responses"
```

---

### Task 4: SDK Executor Binding, Model Registration, Capabilities & Accounting

**Files:**
- Modify: `sdk/cliproxy/service_auth.go:786-815`
- Modify: `sdk/cliproxy/service_executors.go:50-150,310-390`
- Modify: `sdk/cliproxy/service_models.go:240-325`
- Modify: `sdk/cliproxy/providers.go`, `sdk/cliproxy/types.go`
- Modify: `sdk/cliproxy/auth/api_key_model_capabilities.go:35-45,415-465`
- Modify: `sdk/cliproxy/auth/conductor_models.go:60-75,695-720,860-885,1173-1230`
- Modify: `sdk/cliproxy/auth/conductor_request_scoped_errors.go:515-575`
- Modify: `sdk/cliproxy/usage/accounting.go:340-365`
- Modify: `internal/registry/model_registry.go:367-380`
- Test: `sdk/cliproxy/service_openai_chat_responses_test.go`, `sdk/cliproxy/auth/openai_chat_responses_routing_test.go`

**Interfaces:**
- Consumes: `executor.NewOpenAIChatResponsesAutoExecutor(provider string, cfg *config.Config)` (stubbed minimally or wired after Task 5/6 if split, or define constructor signature in `openai_chat_responses_executor.go` stub first — wait: to keep each task compiling independently, create the minimal `OpenAIChatResponsesAutoExecutor` constructor/interface in Task 5 **before** Task 4 OR order Task 5 before Task 4! Let's check: Task 4 imports `executor.NewOpenAIChatResponsesAutoExecutor`!).

> **Ordering fix:** To guarantee `go test` compiles after every single task commit, implement **Task 5 (Executor Helpers + HTTP Executor)** and **Task 6 (WebSockets + AutoExecutor)** *before* wiring `sdk/cliproxy/service_executors.go` in **Task 4**! Let's renumber cleanly:
> - Task 4 = Executor Helpers & HTTP `OpenAIChatResponsesExecutor`
> - Task 5 = `OpenAIChatResponsesWebsocketsExecutor` & `OpenAIChatResponsesAutoExecutor`
> - Task 6 = SDK Executor Binding, Model Registration, Capabilities, Accounting & Integration Test

Let's adjust Tasks 4, 5, 6 in the plan document accordingly so **every single commit compiles and passes `go test` on its own!**

---

### Task 4: Executor Helpers & HTTP `OpenAIChatResponsesExecutor`

**Files:**
- Create: `internal/runtime/executor/helps/openai_chat_responses.go`
- Create: `internal/runtime/executor/helps/openai_chat_responses_test.go`
- Create: `internal/runtime/executor/openai_chat_responses_executor.go`
- Create: `internal/runtime/executor/openai_chat_responses_executor_request.go`
- Create: `internal/runtime/executor/openai_chat_responses_executor_execute.go`
- Create: `internal/runtime/executor/openai_chat_responses_executor_stream.go`
- Create: `internal/runtime/executor/openai_chat_responses_executor_test.go`

**Interfaces:**
- Produces:
  - `helps.ResolveOpenAIChatResponsesEndpointURL(baseURL string) string`
  - `helps.ResolveOpenAIChatResponsesWebsocketURL(baseURL string) string`
  - `helps.WrapOpenAIResponsesObjectAsTerminalEvent(rawJSON []byte) ([]byte, bool)`
  - `NewOpenAIChatResponsesExecutor(provider string, cfg *config.Config) *OpenAIChatResponsesExecutor`
  - Methods: `Identifier()`, `UsesConfig(*config.Config)`, `PrepareRequest`, `HttpRequest`, `Execute`, `ExecuteStream`, `CountTokens`, `Refresh`

- [ ] **Step 1: Write the failing tests**

- In `internal/runtime/executor/helps/openai_chat_responses_test.go`:
  - `TestResolveOpenAIChatResponsesURLs`: verifies `https://api.openai.com` → `https://api.openai.com/v1/responses` & `wss://api.openai.com/v1/responses`; `https://api.openai.com/v1` → `https://api.openai.com/v1/responses`; `https://gw.test/custom/v1/` → `https://gw.test/custom/v1/responses`; `https://gw.test/v1/responses` → unchanged; `http://localhost:8080` → `http://localhost:8080/v1/responses` & `ws://localhost:8080/v1/responses`.
  - `TestWrapOpenAIResponsesObjectAsTerminalEvent`: wraps `{"id":"resp_1","object":"response","status":"completed","output":[...]}` into `response.completed` and `status:"incomplete"` into `response.incomplete`, leaving existing `{"type":"response.completed",...}` untouched.
- In `internal/runtime/executor/openai_chat_responses_executor_test.go`:
  - `TestOpenAIChatResponsesExecutor_AllFiveClientFormats_NonStreamAndStream`: `httptest` server verifies incoming `openai`, `openai-response`, `claude`, `gemini`, and `interactions` requests all hit `POST <base>/responses` with `Authorization: Bearer ...`, preserve `temperature`/`top_p` on OpenAI/Claude/Responses, translate both JSON `Response` objects and SSE fallback in `Execute`, stream all 5 formats in `ExecuteStream`, and work in `CountTokens`.
  - `TestOpenAIChatResponsesExecutor_PayloadFinalBarrier`: configures `requests.payload` override/default/filter rules and asserts user payload rules win over built-in `model`, `stream`, `reasoning`, and `prompt_cache_key` without being overwritten afterwards.
  - `TestOpenAIChatResponsesExecutor_HeadersAndErrors`: custom `headers` override defaults; non-2xx returns `statusErr`; keyless auth omits `Authorization` when unset.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test -v -run "TestResolveOpenAIChatResponses|TestWrapOpenAIResponses|TestOpenAIChatResponsesExecutor" ./internal/runtime/executor/...`
Expected: FAIL.

- [ ] **Step 3: Implement helpers and HTTP executor**

- Implement `internal/runtime/executor/helps/openai_chat_responses.go` using `MoeForge/moego/ojson` only.
- Implement `OpenAIChatResponsesExecutor` across `openai_chat_responses_executor.go`, `_request.go`, `_execute.go`, `_stream.go`:
  - Translate `openai` (`ConvertOpenAIRequestToResponses`), `claude` (`ConvertClaudeRequestToResponses` + `isCompat` support), `openai-response` (preserve Responses payload directly), `gemini` (`ConvertGeminiRequestToCodex`), `interactions` (`ConvertInteractionsRequestToCodex`), using `sdktranslator.FormatCodex` for response/token-count translation.
  - Mutate `*ojson.Doc` in place, apply `helps.ApplyRequestThinkingDoc(..., sdktranslator.FormatCodex.String(), e.Identifier(), updatesChanged)`, inject `prompt_cache_key` when `support_prompt_cache_key` is true, and finalize once via `helps.NewPayloadFinalizer` + `helps.FinalizePayloadDoc` before `doc.Bytes()`.
  - Use `helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)` (zero post-connect timeouts).

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test -v -run "TestResolveOpenAIChatResponses|TestWrapOpenAIResponses|TestOpenAIChatResponsesExecutor" ./internal/runtime/executor/...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/runtime/executor/helps/openai_chat_responses*.go internal/runtime/executor/openai_chat_responses_executor*.go
git commit -m "feat(executor): add HTTP OpenAIChatResponsesExecutor for 5 client protocols"
```

---

### Task 5: `OpenAIChatResponsesWebsocketsExecutor` & `OpenAIChatResponsesAutoExecutor`

**Files:**
- Modify: `internal/runtime/executor/codex_websockets_connection.go`, `codex_websockets_session.go` (only if extracting shared dial/session helper to avoid duplication)
- Modify: `internal/runtime/executor/openai_chat_responses_executor.go` (add `OpenAIChatResponsesAutoExecutor` + `NewOpenAIChatResponsesAutoExecutor`)
- Create: `internal/runtime/executor/openai_chat_responses_websockets_executor.go`
- Create: `internal/runtime/executor/openai_chat_responses_websockets_test.go`

**Interfaces:**
- Consumes: `OpenAIChatResponsesExecutor`, `codexWebsocketSessionStore`, `codexWebsocketSession`, `helps.ResolveOpenAIChatResponsesWebsocketURL`
- Produces:
  - `NewOpenAIChatResponsesAutoExecutor(provider string, cfg *config.Config) *OpenAIChatResponsesAutoExecutor`
  - `NewOpenAIChatResponsesWebsocketsExecutor(provider string, cfg *config.Config) *OpenAIChatResponsesWebsocketsExecutor`
  - Full WebSocket lifecycle methods (`CloseExecutionSession`, `SharesExecutionSessionsWith`, `CloseAuthExecutionSessions`, `UpstreamDisconnectChan`)

- [ ] **Step 1: Write the failing tests**

Create `internal/runtime/executor/openai_chat_responses_websockets_test.go`:
- `TestOpenAIChatResponsesAutoExecutor_WebsocketRoutingAndFallback`:
  - `DownstreamWebsocket(ctx)` + `Attributes["websockets"] == "true"` connects to `ws://.../v1/responses`, sends `OpenAI-Beta: responses_websockets=2026-02-06` and `Authorization: Bearer ...`, streams `response.create` turns over a persistent session, and reuses the upstream connection across turns.
  - `DownstreamWebsocket(ctx)` + `websockets: false` falls back to HTTP `POST`; `RequiredUpstreamWebsocket(ctx)` + `websockets: false` returns `NewUpstreamWebsocketReplayRequiredError()`.
  - `CloseExecutionSession` / `CloseAuthExecutionSessions` close open upstream WebSocket connections cleanly.
  - User `payload` rules apply as the final semantic barrier on WebSocket `response.create` frames.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test -v -run TestOpenAIChatResponsesAutoExecutor ./internal/runtime/executor`
Expected: FAIL.

- [ ] **Step 3: Implement `OpenAIChatResponsesWebsocketsExecutor` and `OpenAIChatResponsesAutoExecutor`**

- Reuse `codexWebsocketSessionStore` / `codexWebsocketSession` and `writeWebsocketPayloadMessage` (extracting shared proxy-aware websocket dial/read-loop helpers rather than duplicating `codex`/`xai` code; keep zero new post-connect timeouts).
- Implement `OpenAIChatResponsesAutoExecutor` routing `Execute` / `ExecuteStream` between `httpExec` and `wsExec` based on `cliproxyexecutor.DownstreamWebsocket(ctx)` and `authWebsocketsEnabled(auth)`.

- [ ] **Step 4: Run test to verify it passes**

Run: `go test -v -run TestOpenAIChatResponsesAutoExecutor ./internal/runtime/executor`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/runtime/executor/openai_chat_responses_*.go internal/runtime/executor/codex_websockets_*.go
git commit -m "feat(executor): add Responses WebSockets support for OpenAIChatResponsesAutoExecutor"
```

---

### Task 6: SDK Wiring, Model Registration, Accounting & End-to-End Integration Test

**Files:**
- Modify: `sdk/cliproxy/service_auth.go:786-815`, `sdk/cliproxy/service_executors.go:50-150,310-390`, `sdk/cliproxy/service_models.go:240-325`, `sdk/cliproxy/providers.go`, `sdk/cliproxy/types.go`
- Modify: `sdk/cliproxy/auth/api_key_model_capabilities.go:35-45,415-465`, `sdk/cliproxy/auth/conductor_models.go:60-75,695-720,860-885,1173-1230`, `sdk/cliproxy/auth/conductor_request_scoped_errors.go:515-575`
- Modify: `sdk/cliproxy/usage/accounting.go:340-365`, `internal/registry/model_registry.go:367-380`
- Test: `sdk/cliproxy/service_openai_chat_responses_test.go`, `sdk/cliproxy/auth/openai_chat_responses_routing_test.go`, `internal/api/openai_chat_responses_integration_test.go`

**Interfaces:**
- Consumes: `executor.NewOpenAIChatResponsesAutoExecutor`, `config.OpenAIChatResponses`, `util.OpenAIChatResponsesProviderKey`
- Produces: full SDK executor binding, static model/alias/prefix/capability registration, request-scoped error rule lookup, token accounting semantics, and full HTTP/WS handler routing.

- [ ] **Step 1: Write the failing tests**

- `sdk/cliproxy/service_openai_chat_responses_test.go`: verifies `Service` binds `OpenAIChatResponsesAutoExecutor` (not `OpenAICompatExecutor`) for `openai-chat-responses-*` auths, registers configured models/aliases/prefixes with model type `"openai-chat-responses"`, and rebinds cleanly on reload.
- `sdk/cliproxy/auth/openai_chat_responses_routing_test.go`: verifies `isConfiguredModelRoutingAuth`, model alias resolution, `ResolveModelInfo` / `IsCompat`, and `request-scoped-errors` lookup for `openai-chat-responses`.
- `internal/api/openai_chat_responses_integration_test.go`: starts an `api.Server` with `api-keys.openai-chat-responses` and an `httptest` upstream, exercising `POST /v1/chat/completions`, `POST /v1/responses`, `POST /v1/messages`, `POST /v1beta/models/...`, `POST /v1beta/interactions`, and `ws://.../v1/responses`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test -v -run OpenAIChatResponses ./sdk/... ./internal/api`
Expected: FAIL.

- [ ] **Step 3: Implement SDK wiring, registry capability, and accounting**

- Add `openAIChatResponsesInfoFromAuth` (checking `responses_name` and `openai-chat-responses` provider prefix, **before** `openAICompatInfoFromAuth`) and `openAIChatResponsesRegistrationCache` in `sdk/cliproxy/`.
- Register `OpenAIChatResponsesAutoExecutor` in `registerExecutorForAuth` and `service_models.go`.
- Wire `sdk/cliproxy/auth/` (`api_key_model_capabilities.go`, `conductor_models.go`, `conductor_request_scoped_errors.go`), `sdk/cliproxy/usage/accounting.go`, and `internal/registry/model_registry.go`.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test -v -run OpenAIChatResponses ./sdk/... ./internal/api`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add sdk/ internal/registry/model_registry.go internal/api/openai_chat_responses_integration_test.go
git commit -m "feat(sdk): bind OpenAIChatResponsesAutoExecutor, models, and routing"
```

---

### Task 7: Frontend Types, v8 API Client, Normalizers & Store (`/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`)

**Files:**
- Modify: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center/src/types/provider.ts:70-137`
- Modify: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center/src/types/config.ts:30-65`
- Modify: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center/src/stores/useConfigStore.ts:125-145`
- Modify: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center/src/services/api/transformers.ts:340-440`
- Modify: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center/src/services/api/providers.ts:240-335,850-938`
- Test: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center/tests/openaiChatResponsesProvider.test.ts`

**Interfaces:**
- Produces:
  - `OpenAIChatResponsesProviderConfig` (in `src/types/provider.ts`)
  - `'openai-chat-responses'` in `ProviderFamily` and `RawConfigSection`
  - `providersApi.getOpenAIChatResponsesProviders()`, `createOpenAIChatResponsesProvider(config)`, `updateOpenAIChatResponsesProvider(name, index, config)`, `updateOpenAIChatResponsesProviderDisabled(index, disabled, source)`, `deleteOpenAIChatResponsesProvider(index, source)`

- [ ] **Step 1: Write the failing test**

Create `tests/openaiChatResponsesProvider.test.ts` covering:
- `normalizeConfigResponse` maps `api-keys.openai-chat-responses` into `config.openaiChatResponses` preserving `websockets`, `connectionPool`, per-entry `websockets`, `requestRetry`, `requestScopedErrors`, and `models`.
- Parameterized `providersApi` CRUD preserves unknown raw fields, keyless members, per-key `websockets`, `runtimePolicy` intent (`inheritFields`), and strips `auth-index`.

- [ ] **Step 2: Run test to verify it fails**

Run: `bun --cwd /Users/MAC/Workspace/Cli-Proxy-API-Management-Center test tests/openaiChatResponsesProvider.test.ts`
Expected: FAIL.

- [ ] **Step 3: Implement types, normalizers, store & parameterized v8 provider CRUD**

- Add `OpenAIChatResponsesProviderConfig` (and optional `websockets?: boolean | null`, `connectionPool?: ConnectionPool` on `ApiKeyEntry`), `Config.openaiChatResponses`, `'openai-chat-responses'` in `RawConfigSection`, and `useConfigStore.ts` case.
- Parameterize `normalizeProviderGroups`, `serializeNamedGroup`, and named-group CRUD helpers in `transformers.ts` and `providers.ts` so `'openai-compatibility'` and `'openai-chat-responses'` share one tested implementation without duplicating `updateOpenAIProvider` logic.

- [ ] **Step 4: Run test to verify it passes**

Run: `bun --cwd /Users/MAC/Workspace/Cli-Proxy-API-Management-Center test tests/openaiChatResponsesProvider.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git -C /Users/MAC/Workspace/Cli-Proxy-API-Management-Center add src/types/ src/stores/useConfigStore.ts src/services/api/ tests/openaiChatResponsesProvider.test.ts
git -C /Users/MAC/Workspace/Cli-Proxy-API-Management-Center commit -m "feat(api): add openai-chat-responses v8 types, normalizers, and CRUD"
```

---

### Task 8: Frontend Workbench, Forms, Model Discovery, Connectivity Test, Dashboard & Locales

**Files:**
- Modify: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center/src/components/providers/utils.ts:55-80`
- Modify: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center/src/features/providers/{types.ts,descriptors.ts,adapters.ts,brandLogos.ts,resourceView.ts,useProviderWorkbench.ts}`
- Modify: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center/src/features/providers/components/{ProviderPicker.tsx,ResourceCard.tsx}`
- Modify: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center/src/features/providers/sheets/ResourceDetailView.tsx`
- Modify: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center/src/features/providers/sheets/forms/{BaseProviderForm.tsx,useModelDiscovery.ts,useConnectivityTest.ts}`
- Modify: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center/src/features/dashboard/{hooks/useDashboardOverview.ts,utils.ts}`
- Modify: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center/src/features/routing/components/MemberCard.tsx`
- Modify: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center/src/i18n/locales/{en,ko,ru,tr,vi,zh-CN,zh-TW}.json`
- Test: `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center/tests/openaiChatResponsesProvider.test.ts`

**Interfaces:**
- Consumes: `OpenAIChatResponsesProviderConfig`, `providersApi.*OpenAIChatResponses*`
- Produces: `openaiChatResponses` `ProviderBrand`, `buildOpenAIChatResponsesEndpoint(baseUrl)`, drawer `/v1/models` discovery, per-key `POST .../responses` connectivity probe, dashboard/routing labels, and 7-locale translations.

- [ ] **Step 1: Expand failing tests in `tests/openaiChatResponsesProvider.test.ts`**

Add tests for:
- `openaiChatResponsesToResource` adapter (`brand: 'openaiChatResponses'`, `selector`, `modelCount`, `apiKeyEntryCount`).
- `PROVIDER_DESCRIPTORS.openaiChatResponses` (`supportsApiKeyEntries: true`, `supportsTestModel: true`, `supportsWebsockets: true`), `getProviderBehaviorCapabilities` (`supportPromptCacheKey: true`), and `getProviderModelCapabilities` (`modalities: true`).
- `buildOpenAIChatResponsesEndpoint` handles root (`https://api.openai.com` → `https://api.openai.com/v1/responses`), `/v1` (`https://api.openai.com/v1` → `https://api.openai.com/v1/responses`), and `/v1/responses` (`.../v1/responses` unchanged).
- `MODEL_DISCOVERY_BRANDS` includes `'openaiChatResponses'` and resolves `/v1/models` discovery + unauthenticated fallback.
- Connectivity test helper builds `{ model, input: 'Hi', stream: false, max_output_tokens: 5 }` for `'openaiChatResponses'`.
- All 7 locale JSON files contain the `openaiChatResponses` provider title, description, and base-URL hint keys.

- [ ] **Step 2: Run test to verify it fails**

Run: `bun --cwd /Users/MAC/Workspace/Cli-Proxy-API-Management-Center test tests/openaiChatResponsesProvider.test.ts`
Expected: FAIL.

- [ ] **Step 3: Implement frontend UI, discovery, connectivity test, dashboard, routing & locales**

- Add `buildOpenAIChatResponsesEndpoint` in `src/components/providers/utils.ts` (matching flexible backend rules).
- Register `'openaiChatResponses'` across `types.ts`, `descriptors.ts`, `adapters.ts`, `brandLogos.ts` (reusing `openaiLightLogo` / `openaiDarkLogo`), `ProviderPicker.tsx`, `ResourceCard.tsx`, `resourceView.ts`, `ResourceDetailView.tsx`, and `useProviderWorkbench.ts`.
- Generalize `BaseProviderForm.tsx`, `useModelDiscovery.ts` (`fetchV1ModelsViaApiCall` + unauth retry fallback), and `useConnectivityTest.ts` (`runOpenAIKey`/`runOpenAIAllKeys` supporting `'openaiChatResponses'` with `{ model, input: 'Hi', stream: false, max_output_tokens: 5 }`).
- Wire dashboard entry counts/labels, routing `MemberCard.tsx`, and all 7 `src/i18n/locales/*.json` files.

- [ ] **Step 4: Run tests to verify they pass**

Run: `bun --cwd /Users/MAC/Workspace/Cli-Proxy-API-Management-Center test tests/openaiChatResponsesProvider.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git -C /Users/MAC/Workspace/Cli-Proxy-API-Management-Center add src/ tests/openaiChatResponsesProvider.test.ts
git -C /Users/MAC/Workspace/Cli-Proxy-API-Management-Center commit -m "feat(providers): add OpenAI Chat Responses workbench UI, discovery, and connectivity probe"
```

---

### Task 9: Final Cross-Repo Verification Gates

- [ ] **Step 1: Verify backend import rules, formatting, tests, and production build**

Run in `/Users/MAC/orca/workspaces/CLIProxyAPI/feature-openai-chat-response-provider`:
```bash
gofmt -w .
git grep -n '"github.com/tidwall/\|"encoding/json"\|"encoding/base64"\|"regexp"' $(git diff --name-only main..HEAD -- '*.go') || true
go test ./...
go build -o test-output ./cmd/server && rm test-output
```
Expected: zero forbidden imports in changed Go files, all `go test ./...` packages pass, `go build` succeeds.

- [ ] **Step 2: Verify frontend tests, lint, and build**

Run in `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`:
```bash
bun run verify
```
Expected: `bun run test`, `bun run lint`, and `bun run build` all pass with zero errors.
