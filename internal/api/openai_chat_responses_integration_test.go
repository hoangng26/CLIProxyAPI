package api

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/gorilla/websocket"
	proxyconfig "github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/constant"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/watcher/synthesizer"
	sdkconfig "github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

func TestOpenAIChatResponsesEndToEndServerRouting(t *testing.T) {
	var (
		mu             sync.Mutex
		httpRequests   []string
		httpModels     []string
		wsModels       []string
		wsAuthHeaders  []string
		wsBetaHeaders  []string
		wsConnectCount int
	)

	upgrader := websocket.Upgrader{
		CheckOrigin: func(*http.Request) bool { return true },
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if websocket.IsWebSocketUpgrade(r) {
			conn, errUpgrade := upgrader.Upgrade(w, r, nil)
			if errUpgrade != nil {
				t.Errorf("upstream websocket upgrade failed: %v", errUpgrade)
				return
			}
			defer func() { _ = conn.Close() }()

			mu.Lock()
			wsConnectCount++
			wsAuthHeaders = append(wsAuthHeaders, r.Header.Get("Authorization"))
			wsBetaHeaders = append(wsBetaHeaders, r.Header.Get("OpenAI-Beta"))
			mu.Unlock()

			for {
				_, msg, errRead := conn.ReadMessage()
				if errRead != nil {
					return
				}
				model := ojson.GetBytesNoCopy(msg, "model").String()
				mu.Lock()
				wsModels = append(wsModels, model)
				mu.Unlock()

				completed := `{"type":"response.completed","response":{"id":"resp-ws-1","object":"response","status":"completed","model":"` + model + `","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ws-ok"}]}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`
				if errWrite := conn.WriteMessage(websocket.TextMessage, []byte(completed)); errWrite != nil {
					return
				}
			}
		}

		body, errRead := io.ReadAll(r.Body)
		if errRead != nil {
			http.Error(w, errRead.Error(), http.StatusBadRequest)
			return
		}
		if r.URL.Path != "/v1/responses" {
			http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
			return
		}
		if gotAuth := r.Header.Get("Authorization"); gotAuth != "Bearer sk-resp-int" {
			http.Error(w, "unauthorized: "+gotAuth, http.StatusUnauthorized)
			return
		}

		model := ojson.GetBytesNoCopy(body, "model").String()
		mu.Lock()
		httpRequests = append(httpRequests, r.URL.Path)
		httpModels = append(httpModels, model)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp-http-1","object":"response","status":"completed","model":"` + model + `","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"http-ok"}]}],"usage":{"input_tokens":12,"output_tokens":6,"total_tokens":18}}`))
	}))
	defer upstream.Close()

	yamlCfg := []byte(`
config-version: 8
server:
  port: 0
api-keys:
  openai-chat-responses:
    - name: primary
      prefix: teamA
      base-url: ` + upstream.URL + `
      websockets: true
      models:
        - name: gpt-5-upstream
          alias: gpt-5-public
      keys:
        - api-key: sk-resp-int
`)
	cfg, errParse := proxyconfig.ParseConfigBytes(yamlCfg)
	if errParse != nil {
		t.Fatalf("ParseConfigBytes: %v", errParse)
	}
	cfg.SDKConfig = sdkconfig.SDKConfig{
		ForceModelPrefix: true,
		APIKeys:          []string{"proxy-client-key"},
	}

	server := newTestServerWithConfig(t, cfg)
	server.handlers.AuthManager.SetConfig(cfg)

	synth := synthesizer.NewConfigSynthesizer()
	auths, errSynth := synth.Synthesize(&synthesizer.SynthesisContext{
		Config:      cfg,
		Now:         time.Now(),
		IDGenerator: synthesizer.NewStableIDGenerator(),
	})
	if errSynth != nil {
		t.Fatalf("Synthesize: %v", errSynth)
	}
	if len(auths) != 1 {
		t.Fatalf("synthesized auth count = %d, want 1", len(auths))
	}

	reg := registry.GetGlobalRegistry()
	for _, a := range auths {
		server.handlers.AuthManager.RegisterExecutor(executor.NewOpenAIChatResponsesAutoExecutor(a.Provider, cfg))
		if _, errReg := server.handlers.AuthManager.Register(context.Background(), a); errReg != nil {
			t.Fatalf("Register auth: %v", errReg)
		}
		reg.RegisterClient(a.ID, a.Provider, []*registry.ModelInfo{{
			ID:      "teamA/gpt-5-public",
			Object:  "model",
			Type:    constant.OpenAIChatResponses,
			OwnedBy: "primary",
			Thinking: &registry.ThinkingSupport{
				Levels: []string{"low", "medium", "high"},
			},
		}})
		authID := a.ID
		t.Cleanup(func() {
			reg.UnregisterClient(authID)
		})
	}

	var requests sync.WaitGroup
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		defer requests.Done()
		server.engine.ServeHTTP(w, r)
	}))
	defer func() {
		httpServer.Close()
		requests.Wait()
	}()

	client := httpServer.Client()
	postJSON := func(path string, payload string) (int, []byte) {
		t.Helper()
		req, errReq := http.NewRequest(http.MethodPost, httpServer.URL+path, bytes.NewBufferString(payload))
		if errReq != nil {
			t.Fatalf("NewRequest(%s): %v", path, errReq)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer proxy-client-key")
		resp, errDo := client.Do(req)
		if errDo != nil {
			t.Fatalf("Do(%s): %v", path, errDo)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, errBody := io.ReadAll(resp.Body)
		if errBody != nil {
			t.Fatalf("ReadAll(%s): %v", path, errBody)
		}
		return resp.StatusCode, raw
	}

	// 1. POST /v1/chat/completions
	status, raw := postJSON("/v1/chat/completions", `{"model":"teamA/gpt-5-public","messages":[{"role":"user","content":"hi"}]}`)
	if status != http.StatusOK {
		t.Fatalf("POST /v1/chat/completions status = %d, body = %s", status, raw)
	}
	if !strings.Contains(string(raw), "http-ok") {
		t.Fatalf("POST /v1/chat/completions body = %s, want http-ok", raw)
	}

	// 2. POST /v1/responses
	status, raw = postJSON("/v1/responses", `{"model":"teamA/gpt-5-public","input":"hi"}`)
	if status != http.StatusOK {
		t.Fatalf("POST /v1/responses status = %d, body = %s", status, raw)
	}
	if !strings.Contains(string(raw), "http-ok") {
		t.Fatalf("POST /v1/responses body = %s, want http-ok", raw)
	}

	// 3. POST /v1/messages
	status, raw = postJSON("/v1/messages", `{"model":"teamA/gpt-5-public","max_tokens":32,"messages":[{"role":"user","content":"hi"}]}`)
	if status != http.StatusOK {
		t.Fatalf("POST /v1/messages status = %d, body = %s", status, raw)
	}
	if !strings.Contains(string(raw), "http-ok") {
		t.Fatalf("POST /v1/messages body = %s, want http-ok", raw)
	}

	// 4. POST /v1beta/models/...
	status, raw = postJSON("/v1beta/models/teamA/gpt-5-public:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	if status != http.StatusOK {
		t.Fatalf("POST /v1beta/models/... status = %d, body = %s", status, raw)
	}
	if !strings.Contains(string(raw), "http-ok") {
		t.Fatalf("POST /v1beta/models/... body = %s, want http-ok", raw)
	}

	// 5. POST /v1beta/interactions
	status, raw = postJSON("/v1beta/interactions", `{"model":"teamA/gpt-5-public","input":"hi"}`)
	if status != http.StatusOK {
		t.Fatalf("POST /v1beta/interactions status = %d, body = %s", status, raw)
	}
	if !strings.Contains(string(raw), "http-ok") {
		t.Fatalf("POST /v1beta/interactions body = %s, want http-ok", raw)
	}

	// 6. ws://.../v1/responses
	wsURL := "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/v1/responses"
	conn, _, errDial := websocket.DefaultDialer.Dial(wsURL, http.Header{
		"Authorization": []string{"Bearer proxy-client-key"},
	})
	if errDial != nil {
		t.Fatalf("dial ws://.../v1/responses: %v", errDial)
	}
	defer func() { _ = conn.Close() }()

	readCompletedEvent := func() []byte {
		t.Helper()
		for {
			_, msg, errReadWS := conn.ReadMessage()
			if errReadWS != nil {
				t.Fatalf("read ws response: %v", errReadWS)
			}
			eventType := ojson.GetBytesNoCopy(msg, "type").String()
			if eventType == "response.completed" {
				return msg
			}
			if eventType == "response.failed" || eventType == "error" {
				t.Fatalf("unexpected ws error event (%s): %s", eventType, msg)
			}
		}
	}

	if errWrite := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"teamA/gpt-5-public","input":[{"type":"message","role":"user","content":"ws hi"}]}`)); errWrite != nil {
		t.Fatalf("write ws request: %v", errWrite)
	}
	wsMsg := readCompletedEvent()
	if !strings.Contains(string(wsMsg), "ws-ok") {
		t.Fatalf("ws response = %s, want ws-ok", wsMsg)
	}

	// Incremental continuation turn requires native upstream WebSocket passthrough.
	if errWrite := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"teamA/gpt-5-public","previous_response_id":"resp-ws-1","input":[{"type":"message","role":"user","content":"ws turn 2"}]}`)); errWrite != nil {
		t.Fatalf("write ws turn 2 request: %v", errWrite)
	}
	wsMsg2 := readCompletedEvent()
	if !strings.Contains(string(wsMsg2), "ws-ok") {
		t.Fatalf("ws turn 2 response = %s, want ws-ok", wsMsg2)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(httpRequests) != 5 {
		t.Fatalf("upstream HTTP request count = %d, want 5 (%v)", len(httpRequests), httpRequests)
	}
	for i, model := range httpModels {
		if model != "gpt-5-upstream" {
			t.Fatalf("upstream HTTP model[%d] = %q, want %q (alias must resolve)", i, model, "gpt-5-upstream")
		}
	}
	if wsConnectCount != 1 {
		t.Fatalf("expected 1 reused upstream WebSocket connection when websockets=true, got %d", wsConnectCount)
	}
	if len(wsModels) != 2 || wsModels[0] != "gpt-5-upstream" || wsModels[1] != "gpt-5-upstream" {
		t.Fatalf("upstream WS models = %v, want [gpt-5-upstream gpt-5-upstream]", wsModels)
	}
	if len(wsAuthHeaders) == 0 || wsAuthHeaders[0] != "Bearer sk-resp-int" {
		t.Fatalf("upstream WS auth headers = %v, want [Bearer sk-resp-int]", wsAuthHeaders)
	}
	if len(wsBetaHeaders) == 0 || wsBetaHeaders[0] != "responses_websockets=2026-02-06" {
		t.Fatalf("upstream WS OpenAI-Beta headers = %v, want [responses_websockets=2026-02-06]", wsBetaHeaders)
	}
}
