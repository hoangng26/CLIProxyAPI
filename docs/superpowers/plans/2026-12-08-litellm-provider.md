# LiteLLM Native Provider Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add `litellm` as a first-class v8 named multi-key upstream provider on `CLIProxyAPI` (`main` `81d7c1353`) and `Cli-Proxy-API-Management-Center` (`main` `d4c948e9`, `v1.29.5`) with native protocol passthrough for OpenAI Chat Completions, OpenAI Responses, and Anthropic Messages.

**Architecture:** Backend adds `api-keys.litellm` via `v8KeyFamilies`, normalizes `base-url` to root (stripping `/` and `/v1`), synthesizes keyed and keyless `litellm-<name>` auths, and binds `LiteLLMExecutor` for native passthrough using `*ojson.Doc` single-exit mutation and `PayloadFinalizer` as the final semantic barrier. Frontend extends `NamedOpenAIProviderFamily` / `ProviderBrand` with `'litellm'` to reuse the v8 named-group workbench, `/v1/models` discovery, per-key connectivity tests, and routing member mapping.

**Tech Stack:** Go 1.26+ (`MoeForge/moego/{json,ojson,base64,regexp}`, `logrus`, `yaml.v3`), TypeScript / React / Vite / Zustand / Bun (`bun test`, `bun run build`).

**Spec:** `docs/superpowers/specs/2026-12-08-litellm-provider-design.md`

## Global Constraints
- Target `main` in both repos (create feature branches from `main` before editing product code).
- Zero `tidwall/gjson`, `tidwall/sjson`, stdlib `encoding/json`, `encoding/base64`, or `regexp` in new or modified Go code; use `github.com/MoeForge/moego/{json,ojson,base64,regexp}` only.
- All JSON writes must mutate a single `*ojson.Doc` across stages and serialize once at the exit (`doc.Bytes()`).
- `PayloadFinalizer` (`helps.ApplyPayloadConfigWithRequestDoc`) must run exactly once as the final semantic barrier before upstream transport.
- Executor helpers live under `internal/runtime/executor/helps/`; zero post-connect network timeouts.
- Zero edits to deprecated `/v0/management` routes (`internal/api/handlers/management/config_lists.go`).
- Comments in English only; run `gofmt -w .`, `go test ./...`, and `go build -o test-output ./cmd/server && rm test-output` after Go changes.

## Review Focus
- `base-url` with `/v1` suffix, uppercase scheme/path, or trailing slash (e.g. `https://LiteLLM.local:4000/V1/`) — must normalize to `https://LiteLLM.local:4000` without breaking path-prefixed reverse proxies (e.g. `https://proxy.example.com/litellm/v1` → `https://proxy.example.com/litellm`).
- Keyless group (`keys: []` or whitespace-only `api-key`) — must synthesize one keyless `Auth` when `base-url` is valid, omit `Authorization` header on upstream calls, and still pass `/api-call` and UI connectivity checks.
- Unsupported incoming client format (e.g. `gemini` or `interactions`) — `RequestToFormat` must return `""` and `Execute` / `ExecuteStream` / `CountTokens` must fail cleanly without panicking or mutating payloads.
- User `payload` override/filter rules targeting `model` or thinking fields — `ApplyPayloadConfigWithRequestDoc` must win over built-in model alias rewriting and `ApplyRequestThinkingDoc`.
- `force-mapping: true` on non-stream and stream responses — must rewrite response `model` back to the client-requested alias without corrupting SSE framing or usage parsing.

---

## File Structure

### Backend (`CLIProxyAPI`, branched from `main`)
- `internal/constant/constant.go`: add `LiteLLM = "litellm"`.
- `internal/util/provider.go`, `internal/util/provider_test.go`: add `LiteLLMProviderKey(name string) string` and display-name/prefix resolution.
- `internal/config/config_types.go`, `internal/config/config.go`, `sdk/config/config.go`: add `LiteLLMProvider` and `Config.LiteLLM`.
- `internal/config/config_v8.go`, `config_yaml.go`, `parse.go`, `weight.go`, `clone.go`: register `{"litellm", "litellm"}` in `v8KeyFamilies` and named-group switches.
- `internal/config/config_normalization.go`, `config_load.go`, `internal/config/litellm_v8_test.go`, `config.example.yaml`: `ValidateLiteLLMProviders()`, `SanitizeLiteLLM()`, and example YAML.
- `internal/watcher/synthesizer/litellm.go`, `config.go`, `internal/watcher/synthesizer/litellm_test.go`: keyed & keyless `Auth` synthesis with `ProxyConnectionPool`.
- `internal/watcher/diff/config_diff.go`, `openai_compat.go`, `internal/watcher/diff/litellm_diff_test.go`: config diffing for `LiteLLM`.
- `internal/watcher/clients.go`, `internal/api/server_reload.go`: `BuildAPIKeyClients` count + reload log.
- `internal/api/handlers/management/config_auth_index.go`, `api_tools.go`, `internal/api/handlers/management/config_litellm_v8_test.go`: v8 `auth_index` and `/api-call` resolution.
- `internal/runtime/executor/helps/litellm.go`, `internal/runtime/executor/helps/litellm_test.go`: URL normalization, native path mapping, `force-mapping` response model helper.
- `internal/runtime/executor/litellm_executor.go`, `litellm_executor_request.go`, `litellm_executor_execute.go`, `litellm_executor_stream.go`, `internal/runtime/executor/litellm_executor_test.go`: `LiteLLMExecutor` for 3 native protocols + `CountTokens`.
- `sdk/cliproxy/service_executors.go`, `service_models.go`, `providers.go`, `types.go`, `sdk/cliproxy/service_litellm_test.go`: `liteLLMRegistrationCache` + model registration.
- `sdk/cliproxy/auth/conductor_models.go`, `api_key_model_capabilities.go`, `conductor_request_scoped_errors.go`, `sdk/cliproxy/auth/litellm_routing_test.go`: upstream model resolution, `force-mapping`, and `request-scoped-errors`.

### Frontend (`/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`, branched from `main`)
- `src/types/config.ts`, `src/types/provider.ts`, `src/types/routing.ts`: add `'litellm'` provider/config/routing types.
- `src/services/api/providers.ts`, `transformers.ts`, `routing.ts`, `src/stores/useConfigStore.ts`: wire `api-keys.litellm` and routing member mapping.
- `src/components/providers/utils.ts`: LiteLLM root URL normalization (`/v1` stripping) + `/v1/models` and `/v1/chat/completions` endpoint builders.
- `src/features/providers/types.ts`, `descriptors.ts`, `adapters.ts`, `brandLogos.ts`, `resourceView.ts`, `useProviderWorkbench.ts`: workbench integration + `src/assets/icons/litellm.jpg`.
- `src/features/providers/components/ProviderPicker.tsx`, `ResourceCard.tsx`, `src/features/providers/sheets/ResourceDetailView.tsx`, `forms/BaseProviderForm.tsx`, `forms/useModelDiscovery.ts`, `forms/useConnectivityTest.ts`.
- `src/features/routing/components/MemberCard.tsx`, `src/features/dashboard/utils.ts`, `src/features/dashboard/hooks/useDashboardOverview.ts`, `src/i18n/locales/{en,vi,zh-CN,zh-TW,ko,ru,tr}.json`.
- `tests/litellmProvider.test.ts`: v8 `api-keys.litellm` normalization/serialization, URL normalization, discovery/test endpoints, routing.

---

### Task 1: Backend Branch Setup, Constants, Provider Key & Config Types

**Files:**
- Modify: `internal/constant/constant.go`
- Modify: `internal/util/provider.go`
- Modify: `internal/config/config_types.go`, `internal/config/config.go`, `sdk/config/config.go`
- Test: `internal/util/provider_test.go`

**Interfaces:**
- Produces:
  - `constant.LiteLLM = "litellm"`
  - `util.LiteLLMProviderKey(name string) string`
  - `type LiteLLMProvider struct` in `internal/config` (and re-exported in `sdk/config`)
  - `Config.LiteLLM []LiteLLMProvider` (`yaml:"litellm" json:"litellm"`)

- [ ] **Step 1: Create clean feature branches from `main` in both repos**

Run:
```bash
git checkout -b feat/litellm-provider main
git -C /Users/MAC/Workspace/Cli-Proxy-API-Management-Center checkout -b feat/litellm-provider main
```
Expected: Both repos are on clean `feat/litellm-provider` branches based on `main`.

- [ ] **Step 2: Write the failing test in `internal/util/provider_test.go`**

Add `TestLiteLLMProviderKey` asserting `LiteLLMProviderKey("") == "litellm"`, `LiteLLMProviderKey("litellm") == "litellm"`, `LiteLLMProviderKey("Primary") == "litellm-primary"`, and `LiteLLMProviderKey("litellm-prod") == "litellm-prod"`.

- [ ] **Step 3: Run test to verify it fails**

Run: `go test -v -run TestLiteLLMProviderKey ./internal/util`
Expected: FAIL with `undefined: LiteLLMProviderKey`.

- [ ] **Step 4: Implement constant, `LiteLLMProviderKey`, and config types**

- Add `LiteLLM = "litellm"` to `internal/constant/constant.go`.
- Add `LiteLLMProviderKey(name string) string` (prefix `"litellm-"`) in `internal/util/provider.go` and update `ResolveProviderDisplayName` / `ParseProviderName` if present.
- Add `LiteLLMProvider` in `internal/config/config_types.go` reusing `OpenAICompatibilityAPIKey`, `OpenAICompatibilityModel`, `ProxyConnectionPoolConfig`, and `RequestScopedErrorRule`, plus `ExcludedModels []string`, `DisableCooling *bool`, `RequestRetry *int`.
- Add `LiteLLM []LiteLLMProvider` (`yaml:"litellm" json:"litellm"`) to `internal/config/config.go` and re-export `LiteLLMProvider` in `sdk/config/config.go`.

- [ ] **Step 5: Run tests and verify compile**

Run: `gofmt -w . && go test -v -run TestLiteLLMProviderKey ./internal/util`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/constant/constant.go internal/util/provider.go internal/util/provider_test.go internal/config/config_types.go internal/config/config.go sdk/config/config.go
git commit -m "feat(config): add LiteLLM provider constant, key helper, and config types"
```

---

### Task 2: v8 Key Family, Normalization, Validation & Example Config

**Files:**
- Modify: `internal/config/config_v8.go`, `config_yaml.go`, `parse.go`, `weight.go`, `clone.go`
- Modify: `internal/config/config_normalization.go`, `config_load.go`, `config.example.yaml`
- Test: `internal/config/litellm_v8_test.go`

**Interfaces:**
- Consumes: `config.LiteLLMProvider`, `Config.LiteLLM` (Task 1)
- Produces:
  - `func (cfg *Config) ValidateLiteLLMProviders() error`
  - `func (cfg *Config) SanitizeLiteLLM()`
  - v8 YAML/JSON mapping `api-keys.litellm` ↔ `Config.LiteLLM`

- [ ] **Step 1: Write failing tests in `internal/config/litellm_v8_test.go`**

Test:
1. `TestLiteLLMV8RoundTrip`: `api-keys.litellm` YAML with `keys` (`weight`, `proxy-url`, `connection-pool`), `models`, `excluded-models`, and `headers` unmarshals into `Config.LiteLLM` and marshals back with `keys` (stripping `auth-index`).
2. `TestValidateAndSanitizeLiteLLM`:
   - `https://LiteLLM.local:4000/V1/` normalizes to `https://LiteLLM.local:4000`.
   - `https://proxy.example.com/litellm/v1` normalizes to `https://proxy.example.com/litellm`.
   - Keyless group (`keys: []`) is preserved when `base-url` is valid.
   - Empty `name`, duplicate case-insensitive `name`, or non-HTTP(S) / hostless `base-url` returns an error from `ValidateLiteLLMProviders()`.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test -v -run "TestLiteLLMV8|TestValidateAndSanitizeLiteLLM" ./internal/config`
Expected: FAIL (`ValidateLiteLLMProviders` / `SanitizeLiteLLM` undefined or v8 mapping missing).

- [ ] **Step 3: Implement v8 mapping, validation, and sanitization**

- Register `{"litellm", "litellm"}` in `v8KeyFamilies` (`internal/config/config_v8.go`) and handle `"litellm"` identically to `"openai-compatibility"` in `expandV8Groups`, `groupLegacyKeys`, `config_yaml.go`, `parse.go`, `weight.go`, and `clone.go`.
- Implement `ValidateLiteLLMProviders()` and `SanitizeLiteLLM()` in `internal/config/config_normalization.go` and invoke both in `internal/config/config_load.go`.
- Add commented `litellm:` example under `# api-keys:` in `config.example.yaml`.

- [ ] **Step 4: Run tests and verify**

Run: `gofmt -w . && go test -v ./internal/config`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/config/ config.example.yaml
git commit -m "feat(config): register api-keys.litellm v8 family and URL normalization"
```

---

### Task 3: Watcher Synthesis, Diffing, Reload Logging & v8 Management Helpers

**Files:**
- Create: `internal/watcher/synthesizer/litellm.go`
- Modify: `internal/watcher/synthesizer/config.go`
- Modify: `internal/watcher/diff/config_diff.go`, `internal/watcher/diff/openai_compat.go`
- Modify: `internal/watcher/clients.go`, `internal/api/server_reload.go`
- Modify: `internal/api/handlers/management/config_auth_index.go`, `internal/api/handlers/management/api_tools.go`
- Test: `internal/watcher/synthesizer/litellm_test.go`, `internal/watcher/diff/litellm_diff_test.go`, `internal/api/handlers/management/config_litellm_v8_test.go`

**Interfaces:**
- Consumes: `Config.LiteLLM`, `util.LiteLLMProviderKey`
- Produces:
  - `(s *ConfigSynthesizer) synthesizeLiteLLM(ctx *SynthesisContext) []*coreauth.Auth`
  - `BuildAPIKeyClients(cfg *config.Config)` updated to include LiteLLM key count
  - v8 `auth_index` and `/api-call` credential resolution for `litellm`

- [ ] **Step 1: Write failing tests**

- `internal/watcher/synthesizer/litellm_test.go`: keyed synthesis (`Provider: "litellm-primary"`, `api_key`, `base_url`, merged `ProxyConnectionPool`, `Metadata`), keyless synthesis (`keys: []` produces 1 active keyless `Auth`), and `Disabled: true` produces 0 auths.
- `internal/watcher/diff/litellm_diff_test.go`: detects added/removed/updated `LiteLLMProvider` entries.
- `internal/api/handlers/management/config_litellm_v8_test.go`: `/v8/management/config/api-keys/litellm` GET/PUT, `auth_index` resolution, and `/api-call` Bearer token injection (and keyless `/api-call` without Authorization header).

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test -v -run TestLiteLLM ./internal/watcher/... ./internal/api/handlers/management`
Expected: FAIL.

- [ ] **Step 3: Implement synthesis, diffing, reload count, and v8 management helpers**

- Implement `synthesizeLiteLLM` in `internal/watcher/synthesizer/litellm.go` and call it from `synthesizer/config.go`.
- Reuse named-group diffing in `internal/watcher/diff/` for `cfg.LiteLLM`.
- Update `BuildAPIKeyClients` (`internal/watcher/clients.go`) and `internal/api/server_reload.go` (and callers of `BuildAPIKeyClients` in `sdk/cliproxy/providers.go`) to include LiteLLM key counts.
- Update `config_auth_index.go` and `api_tools.go` for `"litellm"` (do **not** touch `/v0/management`).

- [ ] **Step 4: Run tests and verify**

Run: `gofmt -w . && go test ./internal/watcher/... ./internal/api/handlers/management`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/watcher/ internal/api/server_reload.go internal/api/handlers/management/ sdk/cliproxy/providers.go
git commit -m "feat(watcher,management): synthesize LiteLLM auths and wire v8 auth_index/api-call"
```

---

### Task 4: Executor Helpers & `LiteLLMExecutor` (3 Native Protocols + Payload Barrier)

**Files:**
- Create: `internal/runtime/executor/helps/litellm.go`
- Create: `internal/runtime/executor/litellm_executor.go`, `litellm_executor_request.go`, `litellm_executor_execute.go`, `litellm_executor_stream.go`
- Test: `internal/runtime/executor/helps/litellm_test.go`, `internal/runtime/executor/litellm_executor_test.go`

**Interfaces:**
- Consumes: `Config.LiteLLM`, `util.LiteLLMProviderKey`, `helps.ApplyRequestThinkingDoc`, `helps.ApplyPayloadConfigWithRequestDoc`, `helps.ParseOpenAIUsage`, `helps.ParseClaudeUsage`
- Produces:
  - `helps.NormalizeLiteLLMBaseURL(raw string) string`
  - `helps.LiteLLMTargetPath(format sdktranslator.Format) (string, bool)`
  - `helps.RewriteResponseModelDoc(data []byte, alias string) []byte`
  - `executor.NewLiteLLMExecutor(provider string, cfg *config.Config) *LiteLLMExecutor`

- [ ] **Step 1: Write failing tests in `helps/litellm_test.go` and `litellm_executor_test.go`**

Test:
1. `helps/litellm_test.go`: `NormalizeLiteLLMBaseURL` strips `/` and `/v1` (preserving subpath like `/litellm/v1` → `/litellm`); `LiteLLMTargetPath` maps `FormatOpenAI`, `FormatOpenAIResponse`, `FormatClaude` and rejects `FormatGemini`/`FormatInteractions`; `RewriteResponseModelDoc` updates `"model"` via `*ojson.Doc`.
2. `litellm_executor_test.go`:
   - `RequestToFormat` returns `FormatOpenAI`, `FormatOpenAIResponse`, `FormatClaude` natively and `""` for `FormatGemini`.
   - Non-stream `Execute` & stream `ExecuteStream` for all 3 protocols hit `/v1/chat/completions`, `/v1/responses`, `/v1/messages` on an `httptest.Server`, send `Authorization: Bearer ...` (and omit it for keyless auth), parse usage, and apply `force-mapping` when enabled.
   - `PayloadFinalizer` barrier: user `payload.override` rules on `model` or thinking fields run **after** alias resolution and `ApplyRequestThinkingDoc` and are never overwritten.
   - `CountTokens` returns OpenAI token count for `FormatOpenAI` and `501` `statusErr` for unsupported formats.
   - Non-2xx upstream response returns `statusErr` with status code and body.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test -v -run TestLiteLLM ./internal/runtime/executor/...`
Expected: FAIL.

- [ ] **Step 3: Implement `helps/litellm.go` and `LiteLLMExecutor` files**

- Implement `helps/litellm.go` using `github.com/MoeForge/moego/ojson` only.
- Implement `LiteLLMExecutor` across `litellm_executor.go`, `litellm_executor_request.go`, `litellm_executor_execute.go`, and `litellm_executor_stream.go` using `*ojson.Doc` single-exit mutation, `ApplyRequestThinkingDoc`, and `ApplyPayloadConfigWithRequestDoc` as the final semantic barrier, with zero post-connect timeouts.

- [ ] **Step 4: Run tests and verify**

Run: `gofmt -w . && go test -v -run TestLiteLLM ./internal/runtime/executor/...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/runtime/executor/helps/litellm* internal/runtime/executor/litellm_executor*
git commit -m "feat(executor): add native passthrough LiteLLMExecutor with ojson payload barrier"
```

---

### Task 5: SDK Executor Registration, Model Routing & Full Backend Verification

**Files:**
- Modify: `sdk/cliproxy/service_executors.go`, `service_models.go`, `providers.go`, `types.go`
- Modify: `sdk/cliproxy/auth/conductor_models.go`, `api_key_model_capabilities.go`, `conductor_request_scoped_errors.go`
- Test: `sdk/cliproxy/service_litellm_test.go`, `sdk/cliproxy/auth/litellm_routing_test.go`

**Interfaces:**
- Consumes: `executor.NewLiteLLMExecutor`, `Config.LiteLLM`, `util.LiteLLMProviderKey`
- Produces:
  - `liteLLMRegistrationCache` binding `litellm-<name>` auths to `LiteLLMExecutor`
  - Per-auth model registration (`Type: "litellm"`, `excluded-models`, `prefix`, `force-mapping`, `request-scoped-errors`)

- [ ] **Step 1: Write failing tests in `sdk/cliproxy/service_litellm_test.go` and `sdk/cliproxy/auth/litellm_routing_test.go`**

Test:
1. `ensureExecutorsForAuth` registers `LiteLLMExecutor` with `Identifier() == "litellm-primary"` for keyed and keyless LiteLLM auths, respecting Home-mode/plugin isolation.
2. `registerModelsForAuth` registers configured models with `Type: "litellm"`, `prefix`, and `excluded-models` filtering.
3. Upstream model alias resolution, `force-mapping`, and `request-scoped-errors` lookup work for `litellm-*` auths.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test -v -run TestLiteLLM ./sdk/cliproxy/...`
Expected: FAIL.

- [ ] **Step 3: Implement SDK registration and auth routing**

- Add `liteLLMRegistrationCache` in `sdk/cliproxy/service_executors.go`.
- Register LiteLLM static models in `sdk/cliproxy/service_models.go` and `LiteLLMCount` in `sdk/cliproxy/types.go` / `providers.go`.
- Wire `litellm` in `sdk/cliproxy/auth/conductor_models.go`, `api_key_model_capabilities.go`, and `conductor_request_scoped_errors.go`.

- [ ] **Step 4: Run full backend test suite and build check**

Run:
```bash
gofmt -w .
go test ./...
go build -o test-output ./cmd/server && rm test-output
```
Expected: All tests PASS and binary builds cleanly.

- [ ] **Step 5: Commit**

```bash
git add sdk/ internal/
git commit -m "feat(sdk): wire LiteLLM executor registration, model catalog, and routing"
```

---

### Task 6: Frontend Types, v8 API Transformers, Config Store & Routing

**Files (in `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`):**
- Modify: `src/types/config.ts`, `src/types/provider.ts`, `src/types/routing.ts`
- Modify: `src/services/api/providers.ts`, `src/services/api/transformers.ts`, `src/services/api/routing.ts`
- Modify: `src/stores/useConfigStore.ts`, `src/features/routing/components/MemberCard.tsx`
- Test: `tests/litellmProvider.test.ts`

**Interfaces:**
- Produces:
  - `'litellm'` in `NamedOpenAIProviderFamily`, `ProviderFamily`, `Config`, `useConfigStore`
  - `api-keys.litellm` normalization/serialization in `transformers.ts`

- [ ] **Step 1: Write failing tests in `tests/litellmProvider.test.ts`**

Test `normalizeProviderGroups` and `serializeProviderGroup` for `'litellm'` (v8 `keys` ↔ `apiKeyEntries`, `connectionPool`, `excludedModels`, keyless `keys: []`, `disableCooling`, `requestRetry`, `requestScopedErrors`), plus `useConfigStore` `'litellm'` key family handling and routing `MemberCard` family mapping.

- [ ] **Step 2: Run test to verify it fails**

Run: `bun test tests/litellmProvider.test.ts` (in `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`)
Expected: FAIL.

- [ ] **Step 3: Implement types, transformers, store, and routing**

- Add `'litellm'` to `NamedOpenAIProviderFamily` (`src/services/api/providers.ts`), `src/types/config.ts`, `src/types/provider.ts`, `src/types/routing.ts`, `src/services/api/routing.ts`, `src/stores/useConfigStore.ts`, and `src/features/routing/components/MemberCard.tsx`.
- Wire `at('api-keys.litellm')` in `src/services/api/transformers.ts`.

- [ ] **Step 4: Run test to verify it passes**

Run: `bun test tests/litellmProvider.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git -C /Users/MAC/Workspace/Cli-Proxy-API-Management-Center add src/types/ src/services/api/ src/stores/ src/features/routing/ tests/litellmProvider.test.ts
git -C /Users/MAC/Workspace/Cli-Proxy-API-Management-Center commit -m "feat(api): add v8 api-keys.litellm types, transformers, and routing"
```

---

### Task 7: Frontend Workbench UI, URL Normalization, Discovery, Connectivity & Full Build

**Files (in `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`):**
- Create: `src/assets/icons/litellm.jpg` (copied from `feature/litellm-provider` branch)
- Modify: `src/components/providers/utils.ts`
- Modify: `src/features/providers/types.ts`, `descriptors.ts`, `adapters.ts`, `brandLogos.ts`, `resourceView.ts`, `useProviderWorkbench.ts`
- Modify: `src/features/providers/components/ProviderPicker.tsx`, `ResourceCard.tsx`
- Modify: `src/features/providers/sheets/ResourceDetailView.tsx`, `forms/BaseProviderForm.tsx`, `forms/useModelDiscovery.ts`, `forms/useConnectivityTest.ts`
- Modify: `src/features/dashboard/utils.ts`, `src/features/dashboard/hooks/useDashboardOverview.ts`
- Modify: `src/i18n/locales/{en,vi,zh-CN,zh-TW,ko,ru,tr}.json`
- Test: `tests/litellmProvider.test.ts`

**Interfaces:**
- Consumes: `'litellm'` API/types (Task 6)
- Produces:
  - `normalizeLiteLLMRootUrl(raw: string): string`
  - `buildLiteLLMModelsEndpoint(baseUrl: string): string`
  - `buildLiteLLMChatCompletionsEndpoint(baseUrl: string): string`
  - Complete `'litellm'` `ProviderBrand` in workbench, discovery, and connectivity test

- [ ] **Step 1: Extend `tests/litellmProvider.test.ts` with failing URL, discovery, and connectivity tests**

Test:
- `normalizeLiteLLMRootUrl('https://litellm.example.com/v1/') === 'https://litellm.example.com'`
- `buildLiteLLMModelsEndpoint('https://litellm.example.com/v1') === 'https://litellm.example.com/v1/models'`
- `buildLiteLLMChatCompletionsEndpoint('https://litellm.example.com/v1') === 'https://litellm.example.com/v1/chat/completions'`
- `isValidLiteLLMRootUrl` rejects non-HTTP(S) URLs and accepts root or `/v1` HTTP(S) URLs.

- [ ] **Step 2: Run test to verify it fails**

Run: `bun test tests/litellmProvider.test.ts`
Expected: FAIL.

- [ ] **Step 3: Implement URL helpers, workbench UI, logo, and i18n**

- Add `src/assets/icons/litellm.jpg` from `git show feature/litellm-provider:src/assets/icons/litellm.jpg` and register in `brandLogos.ts`.
- Implement `normalizeLiteLLMRootUrl`, `buildLiteLLMModelsEndpoint`, `buildLiteLLMChatCompletionsEndpoint`, and `isValidLiteLLMRootUrl` in `src/components/providers/utils.ts`.
- Wire `'litellm'` across `descriptors.ts`, `adapters.ts`, `useProviderWorkbench.ts`, `resourceView.ts`, `ProviderPicker.tsx`, `ResourceCard.tsx`, `ResourceDetailView.tsx`, `BaseProviderForm.tsx`, `useModelDiscovery.ts`, `useConnectivityTest.ts`, dashboard labels, and all locale files.

- [ ] **Step 4: Run full frontend tests and production build**

Run:
```bash
bun --cwd /Users/MAC/Workspace/Cli-Proxy-API-Management-Center test
bun --cwd /Users/MAC/Workspace/Cli-Proxy-API-Management-Center run build
```
Expected: All tests PASS and Vite production build succeeds with zero TypeScript errors.

- [ ] **Step 5: Commit**

```bash
git -C /Users/MAC/Workspace/Cli-Proxy-API-Management-Center add src/ tests/litellmProvider.test.ts
git -C /Users/MAC/Workspace/Cli-Proxy-API-Management-Center commit -m "feat(providers): add LiteLLM workbench UI, discovery, and connectivity test"
```
