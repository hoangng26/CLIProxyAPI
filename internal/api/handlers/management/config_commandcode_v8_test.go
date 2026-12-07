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

	rawYAML := `config-version: 8
port: 8317
`
	if err := os.WriteFile(path, []byte(rawYAML), 0600); err != nil {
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

	// 1. PUT /v8/management/config/api-keys/commandcode with a group omitting base-url.
	putBody := `[{"name":"primary","keys":[{"api-key":"user_a"},{"api-key":"user_b","weight":2}]}]`
	putRec := httptest.NewRecorder()
	putReq := httptest.NewRequest(http.MethodPut, "/v8/management/config/api-keys/commandcode", bytes.NewBufferString(putBody))
	putReq.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /v8/management/config/api-keys/commandcode: status=%d body=%s", putRec.Code, putRec.Body.String())
	}

	// Reload config and synthesize auths into the manager.
	updatedCfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	h.cfg = updatedCfg

	synth := synthesizer.NewConfigSynthesizer()
	auths, err := synth.Synthesize(&synthesizer.SynthesisContext{
		Config:      updatedCfg,
		Now:         time.Now(),
		IDGenerator: synthesizer.NewStableIDGenerator(),
	})
	if err != nil {
		t.Fatalf("synthesize auths: %v", err)
	}
	if len(auths) != 2 {
		t.Fatalf("synthesized auths = %d, want 2", len(auths))
	}
	for _, a := range auths {
		if _, errReg := manager.Register(context.Background(), a); errReg != nil {
			t.Fatalf("register auth: %v", errReg)
		}
	}

	// 2. GET /v8/management/config/api-keys/commandcode
	getGroupRec := httptest.NewRecorder()
	getGroupReq := httptest.NewRequest(http.MethodGet, "/v8/management/config/api-keys/commandcode", nil)
	router.ServeHTTP(getGroupRec, getGroupReq)
	if getGroupRec.Code != http.StatusOK {
		t.Fatalf("GET /v8/management/config/api-keys/commandcode: status=%d body=%s", getGroupRec.Code, getGroupRec.Body.String())
	}

	// 3. GET /v8/management/config and assert both keys have non-empty, distinct auth_index values.
	getRec := httptest.NewRecorder()
	getReq := httptest.NewRequest(http.MethodGet, "/v8/management/config", nil)
	router.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /v8/management/config: status=%d body=%s", getRec.Code, getRec.Body.String())
	}

	var cfgMap map[string]any
	if err := json.Unmarshal(getRec.Body.Bytes(), &cfgMap); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	apiKeys, ok := cfgMap["api-keys"].(map[string]any)
	if !ok {
		t.Fatalf("api-keys missing or wrong type: %#v", cfgMap["api-keys"])
	}
	ccGroups, ok := apiKeys["commandcode"].([]any)
	if !ok || len(ccGroups) != 1 {
		t.Fatalf("expected 1 commandcode group, got %#v", apiKeys["commandcode"])
	}
	groupMap, ok := ccGroups[0].(map[string]any)
	if !ok {
		t.Fatalf("commandcode[0] wrong type: %#v", ccGroups[0])
	}
	keys, ok := groupMap["keys"].([]any)
	if !ok || len(keys) != 2 {
		t.Fatalf("expected 2 keys in commandcode[0].keys, got %#v", groupMap["keys"])
	}

	seen := make(map[string]struct{}, 2)
	for i, k := range keys {
		keyMap, ok := k.(map[string]any)
		if !ok {
			t.Fatalf("key[%d] wrong type: %#v", i, k)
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
