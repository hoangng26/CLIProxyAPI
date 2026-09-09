# OpenAI Chat Responses Provider Design

**Date:** 2026-09-09  
**Status:** Design approved in chat; implementation not started  
**Repositories:**

- `/Users/MAC/Workspace/CLIProxyAPI`
- `/Users/MAC/Workspace/Cli-Proxy-API-Management-Center`

## 1. Summary

Add a new first-class, named provider identified as `openai-chat-responses`.
The provider accepts configured API-key credentials and a static model list,
then sends every request to an OpenAI Responses-compatible upstream endpoint:

```text
<base-url>/v1/responses
```

The existing public proxy routes remain the client-facing entry points:

- `POST /v1/chat/completions`
- `POST /v1/responses`
- `POST /v1/messages`

Each route can select this provider. The provider translates the incoming
protocol to the upstream OpenAI Responses protocol and translates the result
back to the protocol expected by the client. Both non-streaming and streaming
requests are required for all three routes.

The implementation is deliberately a dedicated provider rather than a new
mode on the existing LiteLLM provider. It will reuse shared translation,
usage, proxy, header, retry, and auth-manager helpers without coupling the
existing LiteLLM behavior to this provider.

## 2. Goals

1. Add `openai-chat-responses` as a built-in configurable provider family.
2. Support named provider blocks with multiple API keys and static models.
3. Route all three existing public protocols through upstream
   `/v1/responses`.
4. Support non-streaming and streaming request/response translation.
5. Preserve existing model alias, API-key selection, proxy, headers, priority,
   cooling, retry, thinking/reasoning, usage, and logging conventions.
6. Expose the provider through the CLIProxyAPI Management API.
7. Add Management Center UI support for creating, editing, listing, testing,
   disabling, and deleting the provider.
8. Add focused regression and integration coverage plus the required server
   production build validation.

## 3. Non-goals

This change does not add:

- A new public HTTP route. The required routes already exist.
- A remote `/v1/models` discovery flow. Models are explicitly configured.
- A new server-side Responses session store.
- New behavior for `previous_response_id`, background responses, or other
  stateful Responses-only features not already supported by the translator
  pipeline.
- Built-in web search, file search, computer use, or other provider-managed
  tools beyond the existing cross-protocol translation surface.
- A change to the existing OpenAI-compatible or LiteLLM provider semantics.
- A new visual layout in the Management Center. The existing named multi-key
  provider form is reused.

## 4. Configuration contract

Add a top-level configuration section parallel to `litellm`:

```yaml
openai-chat-responses:
  - name: openai
    base-url: https://api.openai.com
    api-key-entries:
      - api-key: sk-example
        weight: 1
        proxy-url: http://proxy.example:8080
    prefix: team-a/
    priority: 10
    headers:
      OpenAI-Organization: org-example
    models:
      - name: gpt-5
        alias: gpt-5
        display-name: GPT-5
        max-context-length: 400000
        input-modalities:
          - text
          - image
        output-modalities:
          - text
        thinking:
          levels:
            - low
            - medium
            - high
    disable-cooling: false
    request-retry: 1
```

The provider block should mirror the operational fields of the existing
LiteLLM named provider:

- `name`
- `priority`
- `disabled`
- `prefix`
- `base-url`
- `api-key-entries` with `api-key`, `weight`, and `proxy-url`
- `models` with upstream `name`, client-facing `alias`, display metadata,
  context limits, modality metadata, and thinking metadata
- `headers`
- `disable-cooling`
- `request-retry`
- `request-scoped-errors`

`base-url` is an upstream root. Sanitization trims whitespace and trailing
slashes; the executor appends `/v1/responses`. A configured URL should not
include `/v1`.

The provider key is stable and namespaced by provider name:

```text
openai-chat-responses-<lowercase-name>
```

The configuration layer must reject empty names, duplicate names, invalid
base URLs, and malformed entries according to the same validation boundary
used by other named providers.

## 5. Runtime architecture

### 5.1 Configuration synthesis

For each enabled provider block and each non-empty API-key entry, the config
synthesizer creates one auth record. The record contains:

- The stable provider key.
- The configured base URL.
- The API key in the credential attribute used by the executor.
- The provider name and configuration index for later model/config lookup.
- Serialized configured headers.
- Weight and priority routing metadata.
- Cooling, retry, and request-scoped-error metadata.
- The configured model hash used to detect model changes during reloads.

Credential material must not be exposed in logs or Management Center list
responses beyond the existing masked/auth-index behavior.

### 5.2 Model registration

Static model entries are registered against the synthesized auth/provider
records. The visible model ID is the configured alias (or upstream name when
the alias is empty), while the executor resolves that visible name back to the
upstream model name before sending the request.

Model registration must preserve existing prefix and force-prefix behavior,
model capability metadata, and per-auth model filtering.

### 5.3 Executor binding

Add a dedicated `OpenAIChatResponsesExecutor` under
`internal/runtime/executor/`. It owns the fixed upstream transport behavior
and provider identifier but delegates shared concerns to existing helpers.

The service binds the executor when a synthesized auth record has the
`openai-chat-responses-*` provider key. Config reloads must register updated
models and credentials and unregister removed or disabled provider entries
without disturbing executors owned by other providers or plugins.

## 6. Protocol and data flow

The client-facing route determines the source and response protocol. It does
not determine the upstream URL:

| Client route | Source protocol | Upstream request | Response protocol |
| --- | --- | --- | --- |
| `/v1/chat/completions` | OpenAI Chat Completions | OpenAI Responses at `/v1/responses` | OpenAI Chat Completions |
| `/v1/responses` | OpenAI Responses | OpenAI Responses at `/v1/responses` | OpenAI Responses |
| `/v1/messages` | Claude Messages | OpenAI Responses at `/v1/responses` | Claude Messages |

For each request, the executor:

1. Parses the configured/provider-selected model and resolves its upstream
   model name.
2. Converts the source request into an OpenAI Responses request.
3. Applies existing thinking/reasoning normalization and payload rules.
4. Applies configured provider headers and bearer authentication.
5. Sends `POST <base-url>/v1/responses`.
6. For non-streaming responses, converts the completed Responses JSON to the
   requested response protocol.
7. For streaming responses, parses upstream Responses SSE events and emits
   stateful translated events for the requested response protocol.
8. Publishes usage through the existing usage reporter and forwards allowed
   upstream response headers.

The Responses-to-Responses path should preserve the native Responses shape
where possible. Chat Completions and Claude Messages use the existing
cross-protocol translators. If a direct translator registration is missing
for a required matrix edge, add the smallest registration and focused tests;
do not redesign the translator subsystem.

The implementation must preserve text, supported multimodal content,
function/tool calls, reasoning content, structured output, and usage fields
already covered by the existing translators. Unsupported provider-managed or
stateful Responses-only fields must not be silently advertised as newly
supported.

## 7. Error handling and operational behavior

- Missing credentials or unresolved provider configuration return an
  authorization/configuration error without logging secrets.
- Upstream non-2xx responses become provider execution errors retaining the
  upstream status and sanitized body handling used by existing executors.
- The existing auth manager remains responsible for retry, cooldown, and
  credential rotation. The new executor must not implement a second retry
  loop.
- Network failures before an upstream response is established follow the
  configured request-retry behavior.
- After a streaming response is established, the executor must not introduce
  a new read timeout. Context cancellation and the existing stream lifecycle
  control termination.
- SSE parse, translation, and scanner failures terminate through the existing
  structured stream-error channel rather than panicking or returning a false
  success.
- Response headers pass through the existing header policy. Authorization and
  other secret-bearing headers remain excluded from request logs.
- OpenAI Responses usage fields, including cached and reasoning token details
  when present, are passed through the existing usage accounting helpers.

## 8. CLIProxyAPI Management API

Add a Management API surface parallel to LiteLLM:

- `GET /openai-chat-responses`
- `PUT /openai-chat-responses`
- `PATCH /openai-chat-responses`
- `DELETE /openai-chat-responses`

The API should use the same request normalization, validation, stable auth
index handling, API-key masking, persistence, and config-reload behavior as
the existing named-provider Management API. Returned configuration must
preserve provider fields while never returning unmasked credential material
where the existing API would mask it.

## 9. Management Center UI

The Management Center at
`/Users/MAC/Workspace/Cli-Proxy-API-Management-Center` adds a new provider
brand named `openaiChatResponses`, displayed to users as **OpenAI Chat
Responses**.

Reuse the existing LiteLLM/named multi-key provider workbench and form. The UI
must add:

- Provider brand/type unions and config-section normalization.
- Typed API methods for list, replace, patch, delete, and disabled toggling.
- Resource adapters for table rows, details, selection, and editing.
- Create, edit, detail, delete, and disabled-state flows.
- API-key entries, weights, per-key proxies, aliases, headers, prefix,
  priority, cooling, retry, and static model fields.
- A base URL hint explaining that the user supplies the upstream root and the
  backend appends `/v1/responses`.
- Provider name, description, validation, status, and table/detail
  translations in the supported locale files.
- Any required OpenAI/provider logo mapping and provider ordering.

The UI must not alter existing LiteLLM or OpenAI compatibility serialization.

## 10. Testing and validation

### CLIProxyAPI tests

Add focused tests for:

- Config sanitization and validation, including duplicate names and invalid
  URLs.
- Auth synthesis for multiple keys, weights, proxies, headers, prefixes,
  priority, and stable IDs.
- Static model registration and alias-to-upstream resolution.
- Executor URL construction and bearer/header injection.
- Request translation for Chat Completions, Responses, and Claude Messages.
- Non-stream response translation for all three protocols.
- Stream response translation for all three protocols, including terminal
  events and tool/reasoning deltas where supported.
- Upstream errors, malformed streams, cancellation, and usage reporting.
- A route/handler integration test backed by an `httptest` upstream that
  verifies all three public endpoints call `/v1/responses`.

Run, at minimum, the relevant focused tests and:

```bash
gofmt -w <changed Go files>
go test ./...
go build -o test-output ./cmd/server && rm test-output
```

If the full repository test suite exposes unrelated failures, report them
separately and retain focused evidence for this feature.

### Management Center tests

Add focused tests for:

- Raw config normalization and serialization.
- Provider resource conversion and stable source indexes.
- API methods and endpoint payloads.
- Provider list/table rendering.
- Create/edit/delete/disable workbench flows.
- Localized provider labels and validation text where the repository has
  corresponding test coverage.

Run the repository's existing frontend lint, type-check, and focused test
commands appropriate to the Management Center package.

## 11. Acceptance criteria

The feature is complete when:

1. A valid `openai-chat-responses` config creates a visible provider and
   static model entries after startup and after config reload.
2. Each configured API key can be selected according to the existing routing,
   weight, priority, retry, and cooling behavior.
3. Requests to all three public routes can select the provider.
4. Every upstream request is a correctly authenticated POST to
   `<base-url>/v1/responses` with the mapped upstream model.
5. Non-streaming and streaming responses work for Chat Completions,
   Responses, and Claude Messages clients within the existing translator
   capability boundary.
6. Upstream errors, stream failures, cancellation, and usage accounting
   follow existing provider behavior without leaking credentials.
7. The CLIProxyAPI Management API can list and mutate the provider safely.
8. The Management Center can create, edit, inspect, disable, and delete the
   provider using the existing named-provider UI patterns.
9. Existing OpenAI-compatible and LiteLLM tests and behavior remain intact.
10. Focused tests, applicable repository tests, formatting, and the required
    CLIProxyAPI production build pass.

## 12. Implementation boundaries

Likely CLIProxyAPI areas include configuration types/normalization, config
synthesis, model registration, service executor binding, the dedicated
executor and its tests, Management API handlers, watcher diffs/hashes,
documentation/config examples, and only the smallest missing translator
registrations.

Likely Management Center areas include provider types, API clients,
normalizers/serializers, provider adapters/workbench unions, form descriptors,
translations, brand assets, and focused tests.

The implementation must preserve the currently dirty worktree state in
`/Users/MAC/Workspace/CLIProxyAPI` and the clean baseline state in the
Management Center. No reset, checkout, broad staging, or unrelated cleanup is
part of this design.
