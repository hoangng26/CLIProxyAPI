package management

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/watcher/synthesizer"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestV8OpenAIChatResponsesAuthIndexAndCRUD(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	rawYAML := `config-version: 8
server:
  port: 8317
api-keys:
  openai-chat-responses:
    - name: PrimaryResponses
      base-url: https://responses.primary.invalid/v1
      websockets: true
      keys:
        - api-key: sk-ocr-1
          weight: 2
          proxy-url: http://proxy-ocr-1.invalid:8080
        - api-key: sk-ocr-2
          websockets: false
    - name: DisabledResponses
      disabled: true
      base-url: https://responses.disabled.invalid/v1
      keys:
        - api-key: sk-ocr-disabled
    - name: KeylessResponses
      base-url: https://responses.keyless.invalid/v1
      websockets: true
      keys: []
`
	if err := os.WriteFile(path, []byte(rawYAML), 0600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}

	synth := synthesizer.NewConfigSynthesizer()
	auths, err := synth.Synthesize(&synthesizer.SynthesisContext{
		Config:      cfg,
		Now:         time.Now(),
		IDGenerator: synthesizer.NewStableIDGenerator(),
	})
	if err != nil {
		t.Fatalf("synthesize auths: %v", err)
	}
	if len(auths) != 3 {
		t.Fatalf("len(auths) = %d, want 3 (2 keyed + 1 keyless, disabled skipped)", len(auths))
	}

	manager := coreauth.NewManager(nil, nil, nil)
	expectedIndexes := make(map[string]string)
	for _, a := range auths {
		if _, errReg := manager.Register(context.Background(), a); errReg != nil {
			t.Fatalf("register auth: %v", errReg)
		}
		idx := a.EnsureIndex()
		if idx == "" {
			t.Fatalf("auth %s has empty EnsureIndex", a.ID)
		}
		name := a.Attributes["responses_name"]
		if apiKey := a.Attributes["api_key"]; apiKey != "" {
			expectedIndexes[name+":"+apiKey] = idx
		} else {
			expectedIndexes[name+":keyless"] = idx
		}
	}

	h := &Handler{cfg: cfg, configFilePath: path, authManager: manager}
	router := gin.New()
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		router.Handle(method, "/v8/management/config", h.ConfigV8)
		router.Handle(method, "/v8/management/config.yaml", h.ConfigV8)
		router.Handle(method, "/v8/management/config/*path", h.ConfigV8)
	}

	// 1. GET /v8/management/config/api-keys/openai-chat-responses
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v8/management/config/api-keys/openai-chat-responses", nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v8/management/config/api-keys/openai-chat-responses: status=%d body=%s", rec.Code, rec.Body.String())
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected non-empty ETag on GET")
	}

	var groups []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &groups); err != nil {
		t.Fatalf("decode groups: %v", err)
	}
	if len(groups) != 3 {
		t.Fatalf("len(groups) = %d, want 3", len(groups))
	}

	primaryKeys, ok := groups[0]["keys"].([]any)
	if !ok || len(primaryKeys) != 2 {
		t.Fatalf("expected 2 keys in PrimaryResponses, got %#v", groups[0]["keys"])
	}
	for i, rawKey := range primaryKeys {
		keyMap := rawKey.(map[string]any)
		apiKey, _ := keyMap["api-key"].(string)
		gotIdx, _ := keyMap["auth_index"].(string)
		wantIdx := expectedIndexes["PrimaryResponses:"+apiKey]
		if wantIdx == "" || gotIdx != wantIdx {
			t.Fatalf("key[%d] (%s) auth_index = %q, want %q", i, apiKey, gotIdx, wantIdx)
		}
	}

	disabledKeys := groups[1]["keys"].([]any)
	if gotDisabled := disabledKeys[0].(map[string]any)["auth_index"]; gotDisabled != nil {
		t.Fatalf("disabled key auth_index = %v, want nil", gotDisabled)
	}

	if gotKeyless := groups[2]["auth_index"]; gotKeyless != expectedIndexes["KeylessResponses:keyless"] {
		t.Fatalf("keyless group auth_index = %q, want %q", gotKeyless, expectedIndexes["KeylessResponses:keyless"])
	}

	// 2. GET /v8/management/config.yaml must not contain auth_index
	yamlRec := httptest.NewRecorder()
	router.ServeHTTP(yamlRec, httptest.NewRequest(http.MethodGet, "/v8/management/config.yaml", nil))
	if yamlRec.Code != http.StatusOK {
		t.Fatalf("GET config.yaml: status=%d body=%s", yamlRec.Code, yamlRec.Body.String())
	}
	if strings.Contains(yamlRec.Body.String(), "auth_index") {
		t.Fatalf("config.yaml output must not contain auth_index:\n%s", yamlRec.Body.String())
	}

	// 3. Stale ETag on PUT returns 412
	payloadBytes, _ := json.Marshal(groups)
	staleRec := httptest.NewRecorder()
	staleReq := httptest.NewRequest(http.MethodPut, "/v8/management/config/api-keys/openai-chat-responses", strings.NewReader(string(payloadBytes)))
	staleReq.Header.Set("Content-Type", "application/json")
	staleReq.Header.Set("If-Match", `"stale-etag"`)
	router.ServeHTTP(staleRec, staleReq)
	if staleRec.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale PUT status = %d, want 412; body=%s", staleRec.Code, staleRec.Body.String())
	}

	// 4. PUT with valid ETag preserves api-key, preserves keyless group, and omits auth_index in YAML
	groups[0]["priority"] = 7
	putBytes, _ := json.Marshal(groups)
	putRec := httptest.NewRecorder()
	putReq := httptest.NewRequest(http.MethodPut, "/v8/management/config/api-keys/openai-chat-responses", strings.NewReader(string(putBytes)))
	putReq.Header.Set("Content-Type", "application/json")
	putReq.Header.Set("If-Match", etag)
	router.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT with ETag status = %d, body = %s", putRec.Code, putRec.Body.String())
	}
	etagAfterPut := putRec.Header().Get("ETag")
	if etagAfterPut == "" || etagAfterPut == etag {
		t.Fatalf("expected updated ETag after PUT, got %q (prev %q)", etagAfterPut, etag)
	}

	savedAfterPut, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(savedAfterPut), "auth_index") {
		t.Fatalf("saved YAML after PUT must not contain auth_index:\n%s", string(savedAfterPut))
	}
	if err := config.ValidateV8Config(savedAfterPut); err != nil {
		t.Fatalf("ValidateV8Config after PUT failed: %v", err)
	}
	loadedAfterPut, err := config.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig after PUT failed: %v", err)
	}
	if len(loadedAfterPut.OpenAIChatResponses) != 3 {
		t.Fatalf("len(OpenAIChatResponses) after PUT = %d, want 3", len(loadedAfterPut.OpenAIChatResponses))
	}
	if loadedAfterPut.OpenAIChatResponses[0].Priority != 7 {
		t.Fatalf("Priority after PUT = %d, want 7", loadedAfterPut.OpenAIChatResponses[0].Priority)
	}
	if loadedAfterPut.OpenAIChatResponses[0].APIKeyEntries[0].APIKey != "sk-ocr-1" ||
		loadedAfterPut.OpenAIChatResponses[0].APIKeyEntries[1].APIKey != "sk-ocr-2" {
		t.Fatalf("api-key values not preserved after PUT: %+v", loadedAfterPut.OpenAIChatResponses[0].APIKeyEntries)
	}
	if len(loadedAfterPut.OpenAIChatResponses[2].APIKeyEntries) != 0 || loadedAfterPut.OpenAIChatResponses[2].Name != "KeylessResponses" {
		t.Fatalf("keyless group not preserved after PUT: %+v", loadedAfterPut.OpenAIChatResponses[2])
	}
	if !loadedAfterPut.OpenAIChatResponses[0].Websockets ||
		loadedAfterPut.OpenAIChatResponses[0].APIKeyEntries[0].Websockets != nil ||
		loadedAfterPut.OpenAIChatResponses[0].APIKeyEntries[1].Websockets == nil ||
		*loadedAfterPut.OpenAIChatResponses[0].APIKeyEntries[1].Websockets ||
		!loadedAfterPut.OpenAIChatResponses[2].Websockets {
		t.Fatalf("websockets flags not preserved after PUT: %+v", loadedAfterPut.OpenAIChatResponses)
	}

	// 5. PATCH at root with valid ETag preserves api-key, keyless group, and omits auth_index in YAML
	patchPayload := map[string]any{
		"api-keys": map[string]any{
			"openai-chat-responses": groups,
		},
	}
	patchBytes, _ := json.Marshal(patchPayload)
	patchRec := httptest.NewRecorder()
	patchReq := httptest.NewRequest(http.MethodPatch, "/v8/management/config", strings.NewReader(string(patchBytes)))
	patchReq.Header.Set("Content-Type", "application/json")
	patchReq.Header.Set("If-Match", etagAfterPut)
	router.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH with ETag status = %d, body = %s", patchRec.Code, patchRec.Body.String())
	}
	savedAfterPatch, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(savedAfterPatch), "auth_index") {
		t.Fatalf("saved YAML after PATCH must not contain auth_index:\n%s", string(savedAfterPatch))
	}
	loadedAfterPatch, err := config.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig after PATCH failed: %v", err)
	}
	if len(loadedAfterPatch.OpenAIChatResponses) != 3 || len(loadedAfterPatch.OpenAIChatResponses[2].APIKeyEntries) != 0 {
		t.Fatalf("keyless group not preserved after PATCH: %+v", loadedAfterPatch.OpenAIChatResponses)
	}
	if loadedAfterPatch.OpenAIChatResponses[0].APIKeyEntries[0].APIKey != "sk-ocr-1" {
		t.Fatalf("api-key not preserved after PATCH: %+v", loadedAfterPatch.OpenAIChatResponses[0].APIKeyEntries)
	}
	if !loadedAfterPatch.OpenAIChatResponses[0].Websockets ||
		loadedAfterPatch.OpenAIChatResponses[0].APIKeyEntries[0].Websockets != nil ||
		loadedAfterPatch.OpenAIChatResponses[0].APIKeyEntries[1].Websockets == nil ||
		*loadedAfterPatch.OpenAIChatResponses[0].APIKeyEntries[1].Websockets ||
		!loadedAfterPatch.OpenAIChatResponses[2].Websockets {
		t.Fatalf("websockets flags not preserved after PATCH: %+v", loadedAfterPatch.OpenAIChatResponses)
	}

	// 6. DELETE /v8/management/config/api-keys/openai-chat-responses with valid ETag removes the family
	etagAfterPatch := patchRec.Header().Get("ETag")
	if etagAfterPatch == "" {
		t.Fatal("expected non-empty ETag after PATCH")
	}
	delRec := httptest.NewRecorder()
	delReq := httptest.NewRequest(http.MethodDelete, "/v8/management/config/api-keys/openai-chat-responses", nil)
	delReq.Header.Set("If-Match", etagAfterPatch)
	router.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE with ETag status = %d, body = %s", delRec.Code, delRec.Body.String())
	}
	savedAfterDelete, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := config.ValidateV8Config(savedAfterDelete); err != nil {
		t.Fatalf("ValidateV8Config after DELETE failed: %v", err)
	}
	loadedAfterDelete, err := config.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig after DELETE failed: %v", err)
	}
	if len(loadedAfterDelete.OpenAIChatResponses) != 0 {
		t.Fatalf("expected OpenAIChatResponses to be empty after DELETE, got %+v", loadedAfterDelete.OpenAIChatResponses)
	}
}

func TestOpenAIChatResponsesAPIToolsAndUsage(t *testing.T) {
	t.Run("api_call_token_and_proxy_url", func(t *testing.T) {
		gin.SetMode(gin.TestMode)

		var seenAuthHeader string
		var proxiedRequests int
		proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			proxiedRequests++
			seenAuthHeader = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		defer proxyServer.Close()

		cfg := &config.Config{
			OpenAIChatResponses: []config.OpenAIChatResponses{
				{
					Name:     "DisabledOCR",
					Disabled: true,
					BaseURL:  "https://disabled.responses.invalid/v1",
					APIKeyEntries: []config.OpenAIChatResponsesAPIKey{
						{
							APIKey:   "sk-ocr-key",
							ProxyURL: "http://disabled-proxy.invalid:8080",
						},
					},
				},
				{
					Name:    "MyResponses",
					BaseURL: "https://responses.example.invalid/v1",
					APIKeyEntries: []config.OpenAIChatResponsesAPIKey{
						{
							APIKey:   "sk-ocr-key",
							ProxyURL: proxyServer.URL,
						},
						{
							APIKey:   "sk-ocr-key-2",
							ProxyURL: "http://second-proxy.example.com:8080",
						},
					},
				},
			},
		}

		// Register synthesized auth with ProxyURL cleared so apiCallTransport must resolve via proxyURLFromAPIKeyConfig.
		auth := &coreauth.Auth{
			ID:       "openai-chat-responses:myresponses:1",
			Provider: util.OpenAIChatResponsesProviderKey("MyResponses"),
			Label:    "MyResponses",
			Attributes: map[string]string{
				"api_key":        "sk-ocr-key",
				"base_url":       "https://responses.example.invalid/v1",
				"responses_name": "MyResponses",
				"provider_key":   util.OpenAIChatResponsesProviderKey("MyResponses"),
			},
		}
		manager := coreauth.NewManager(nil, nil, nil)
		if _, err := manager.Register(context.Background(), auth); err != nil {
			t.Fatalf("register auth: %v", err)
		}
		authIndex := auth.EnsureIndex()

		// Direct proxyURLFromAPIKeyConfig checks (with responses_name and with provider_key only).
		if got := proxyURLFromAPIKeyConfig(cfg, auth); got != proxyServer.URL {
			t.Fatalf("proxyURLFromAPIKeyConfig(with responses_name) = %q, want %q", got, proxyServer.URL)
		}
		authProviderOnly := &coreauth.Auth{
			Provider: util.OpenAIChatResponsesProviderKey("MyResponses"),
			Attributes: map[string]string{
				"api_key": "sk-ocr-key-2",
			},
		}
		if got := proxyURLFromAPIKeyConfig(cfg, authProviderOnly); got != "http://second-proxy.example.com:8080" {
			t.Fatalf("proxyURLFromAPIKeyConfig(provider prefix only) = %q, want http://second-proxy.example.com:8080", got)
		}

		// End-to-end /v8/management/requests/api-call with Bearer $TOKEN$ and per-key proxy-url.
		h := &Handler{cfg: cfg, authManager: manager}
		router := gin.New()
		router.POST("/v8/management/requests/api-call", h.APICall)

		bodyBytes, _ := json.Marshal(map[string]any{
			"auth_index": authIndex,
			"method":     "GET",
			"url":        "http://upstream.invalid/v1/models",
			"header": map[string]string{
				"Authorization": "Bearer $TOKEN$",
			},
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v8/management/requests/api-call", strings.NewReader(string(bodyBytes)))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("APICall status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		if proxiedRequests != 1 {
			t.Fatalf("proxiedRequests = %d, want 1", proxiedRequests)
		}
		if seenAuthHeader != "Bearer sk-ocr-key" {
			t.Fatalf("upstream Authorization header = %q, want %q", seenAuthHeader, "Bearer sk-ocr-key")
		}
		var resp apiCallResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode apiCallResponse: %v", err)
		}
		if resp.StatusCode != http.StatusOK || resp.Body != `{"ok":true}` {
			t.Fatalf("unexpected apiCallResponse: %+v", resp)
		}
	})

	t.Run("api_key_usage_provider_key", func(t *testing.T) {
		t.Setenv("MANAGEMENT_PASSWORD", "")

		auth := &coreauth.Auth{
			ID:       "ocr-usage-auth",
			Provider: util.OpenAIChatResponsesProviderKey("MyResponses"),
			Attributes: map[string]string{
				"api_key":        "ocr-usage-key",
				"base_url":       "https://responses.example.invalid/v1",
				"responses_name": "MyResponses",
			},
		}
		if got := apiKeyUsageProviderKey(auth); got != "myresponses" {
			t.Fatalf("apiKeyUsageProviderKey() = %q, want %q", got, "myresponses")
		}

		manager := coreauth.NewManager(nil, nil, nil)
		if _, err := manager.Register(context.Background(), auth); err != nil {
			t.Fatalf("register auth: %v", err)
		}
		manager.MarkResult(context.Background(), coreauth.Result{
			AuthID:   "ocr-usage-auth",
			Provider: auth.Provider,
			Model:    "gpt-5",
			Success:  true,
		})

		h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)
		rec := httptest.NewRecorder()
		ginCtx, _ := gin.CreateTestContext(rec)
		ginCtx.Request = httptest.NewRequest(http.MethodGet, "/v8/management/observability/usage/api-keys", nil)
		h.GetAPIKeyUsage(ginCtx)

		if rec.Code != http.StatusOK {
			t.Fatalf("GetAPIKeyUsage status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		var payload map[string]map[string]apiKeyUsageEntry
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		if _, exists := payload[auth.Provider]; exists {
			t.Fatalf("unexpected namespaced provider bucket %q in payload: %#v", auth.Provider, payload)
		}
		bucket, exists := payload["myresponses"]
		if !exists {
			t.Fatalf("missing lowercase responses_name bucket in payload: %#v", payload)
		}
		entry := bucket["https://responses.example.invalid/v1|ocr-usage-key"]
		if entry.Success != 1 || entry.Failed != 0 {
			t.Fatalf("usage totals = %d/%d, want 1/0", entry.Success, entry.Failed)
		}
	})
}
