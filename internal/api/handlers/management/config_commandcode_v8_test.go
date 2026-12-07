package management

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/watcher/synthesizer"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestCommandCodeV8APIKeysAuthIndex(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	if err := os.WriteFile(path, []byte("config-version: 8\nport: 8317\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	manager := coreauth.NewManager(nil, nil, nil)
	h := &Handler{cfg: cfg, configFilePath: path, authManager: manager}
	router := gin.New()
	router.GET("/v8/management/config", h.ConfigV8)
	router.GET("/v8/management/config/*path", h.ConfigV8)
	router.PUT("/v8/management/config/*path", h.ConfigV8)

	putBody := `[{"name":"primary","keys":[{"api-key":"user_a"},{"api-key":"user_b","weight":2}]}]`
	putRec := httptest.NewRecorder()
	putReq := httptest.NewRequest(http.MethodPut, "/v8/management/config/api-keys/commandcode", bytes.NewBufferString(putBody))
	putReq.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /v8/management/config/api-keys/commandcode: status=%d body=%s", putRec.Code, putRec.Body.String())
	}

	updatedCfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	h.cfg = updatedCfg
	auths, err := synthesizer.NewConfigSynthesizer().Synthesize(&synthesizer.SynthesisContext{
		Config: updatedCfg, Now: time.Now(), IDGenerator: synthesizer.NewStableIDGenerator(),
	})
	if err != nil {
		t.Fatalf("synthesize auths: %v", err)
	}
	if len(auths) != 2 {
		t.Fatalf("synthesized auths = %d, want 2", len(auths))
	}
	for _, auth := range auths {
		if _, errRegister := manager.Register(context.Background(), auth); errRegister != nil {
			t.Fatalf("register auth: %v", errRegister)
		}
	}

	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/v8/management/config", nil))
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /v8/management/config: status=%d body=%s", getRec.Code, getRec.Body.String())
	}
	var cfgMap map[string]any
	if err := json.Unmarshal(getRec.Body.Bytes(), &cfgMap); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	apiKeys := cfgMap["api-keys"].(map[string]any)
	groups := apiKeys["commandcode"].([]any)
	keys := groups[0].(map[string]any)["keys"].([]any)
	if len(keys) != 2 {
		t.Fatalf("expected 2 keys, got %#v", keys)
	}
	seen := make(map[string]struct{}, 2)
	for i, key := range keys {
		keyMap, ok := key.(map[string]any)
		if !ok {
			t.Fatalf("key[%d] wrong type: %#v", i, key)
		}
		authIdx, _ := keyMap["auth_index"].(string)
		if authIdx == "" {
			t.Fatalf("key[%d] missing auth_index: %#v", i, keyMap)
		}
		if _, dup := seen[authIdx]; dup {
			t.Fatalf("duplicate auth_index %q across commandcode keys", authIdx)
		}
		seen[authIdx] = struct{}{}
	}
}

func TestCommandCodeV8AuthIndexUsesSanitizedConfigIndex(t *testing.T) {
	gin.SetMode(gin.TestMode)
	path := filepath.Join(t.TempDir(), "config.yaml")
	rawYAML := `config-version: 8
port: 8317
commandcode-api-key:
  - api-key: dca:oauth-token
  - api-key: user-key
`
	if err := os.WriteFile(path, []byte(rawYAML), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.CommandCodeKey) != 1 || cfg.CommandCodeKey[0].APIKey != "user-key" {
		t.Fatalf("sanitized keys=%+v, want only user-key", cfg.CommandCodeKey)
	}
	manager := coreauth.NewManager(nil, nil, nil)
	h := &Handler{cfg: cfg, configFilePath: path, authManager: manager}
	router := gin.New()
	router.GET("/v8/management/config", h.ConfigV8)
	router.GET("/v8/management/config/*path", h.ConfigV8)
	auths, err := synthesizer.NewConfigSynthesizer().Synthesize(&synthesizer.SynthesisContext{
		Config: cfg, Now: time.Now(), IDGenerator: synthesizer.NewStableIDGenerator(),
	})
	if err != nil {
		t.Fatalf("synthesize auths: %v", err)
	}
	for _, auth := range auths {
		if _, errRegister := manager.Register(context.Background(), auth); errRegister != nil {
			t.Fatalf("register auth: %v", errRegister)
		}
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v8/management/config", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET config status=%d body=%s", rec.Code, rec.Body.String())
	}
	var cfgMap map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &cfgMap); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	apiKeys := cfgMap["api-keys"].(map[string]any)
	groups := apiKeys["commandcode"].([]any)
	keys := groups[0].(map[string]any)["keys"].([]any)
	if len(keys) != 1 {
		t.Fatalf("returned keys=%d want 1", len(keys))
	}
	if got := keys[0].(map[string]any)["auth_index"]; got == nil || got == "" {
		t.Fatalf("valid key missing auth_index: %#v", keys[0])
	}
}
