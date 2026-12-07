package registry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEmbeddedCommandCodeModelsLoaded(t *testing.T) {
	models := GetCommandCodeModels()
	if len(models) != 13 {
		t.Fatalf("expected 13 embedded CommandCode models, got %d", len(models))
	}
	if models[0].ID != "deepseek/deepseek-v4-pro" {
		t.Fatalf("first model ID = %q, want %q", models[0].ID, "deepseek/deepseek-v4-pro")
	}
	if models[len(models)-1].ID != "stepfun/Step-3.5-Flash" {
		t.Fatalf("last model ID = %q, want %q", models[len(models)-1].ID, "stepfun/Step-3.5-Flash")
	}
	for i, m := range models {
		if m == nil {
			t.Fatalf("model[%d] is nil", i)
		}
		if m.OwnedBy != "commandcode" {
			t.Errorf("model[%d] (%s) OwnedBy = %q, want %q", i, m.ID, m.OwnedBy, "commandcode")
		}
		if m.Type != "commandcode" {
			t.Errorf("model[%d] (%s) Type = %q, want %q", i, m.ID, m.Type, "commandcode")
		}
	}

	// Mutating the returned slice or its elements must not affect subsequent calls.
	models[0].ID = "mutated-id"
	models[0] = nil
	again := GetCommandCodeModels()
	if len(again) != 13 || again[0] == nil || again[0].ID != "deepseek/deepseek-v4-pro" {
		t.Fatalf("GetCommandCodeModels was mutated by caller: %+v", again[0])
	}
}

func TestValidateCommandCodeModelsJSON_DedupeAndRejectEmpty(t *testing.T) {
	before := GetCommandCodeModels()

	for _, bad := range [][]byte{
		[]byte(`{}`),
		[]byte(`{"object":"list","data":[]}`),
		[]byte(`{"object":"list","data":[{"id":"   ","name":"Blank"}]}`),
	} {
		if _, err := ValidateCommandCodeModelsJSON(bad); err == nil {
			t.Fatalf("expected error for payload %s, got nil", string(bad))
		}
	}

	afterBad := GetCommandCodeModels()
	if len(afterBad) != len(before) {
		t.Fatalf("catalog length changed after rejected payloads: got %d, want %d", len(afterBad), len(before))
	}

	dedupePayload := []byte(`{"object":"list","data":[{"id":" deepseek/deepseek-v4-pro ","name":"DS Pro","context_length":131072},{"id":"deepseek/deepseek-v4-pro","name":"Duplicate"}]}`)
	models, err := ValidateCommandCodeModelsJSON(dedupePayload)
	if err != nil {
		t.Fatalf("ValidateCommandCodeModelsJSON failed: %v", err)
	}
	if len(models) != 1 {
		t.Fatalf("expected 1 deduplicated model, got %d", len(models))
	}
	m := models[0]
	if m.ID != "deepseek/deepseek-v4-pro" {
		t.Errorf("ID = %q, want %q", m.ID, "deepseek/deepseek-v4-pro")
	}
	if m.DisplayName != "DS Pro" {
		t.Errorf("DisplayName = %q, want %q", m.DisplayName, "DS Pro")
	}
	if m.ContextLength != 131072 {
		t.Errorf("ContextLength = %d, want 131072", m.ContextLength)
	}
	if m.InputTokenLimit != 131072 {
		t.Errorf("InputTokenLimit = %d, want 131072", m.InputTokenLimit)
	}
}

func TestCatalogSourcesValidateCommandCodeCatalog(t *testing.T) {
	errBad := (CatalogSources{CommandCodeCatalog: "relative/path.json"}).Validate()
	if errBad == nil {
		t.Fatal("expected error for relative CommandCodeCatalog path")
	}
	if !strings.Contains(errBad.Error(), "models.commandcode-catalog") {
		t.Fatalf("error %q does not mention %q", errBad.Error(), "models.commandcode-catalog")
	}

	if errURL := (CatalogSources{CommandCodeCatalog: "https://example.com/models.json"}).Validate(); errURL != nil {
		t.Fatalf("unexpected error for HTTPS URL: %v", errURL)
	}
	absPath := filepath.Join(t.TempDir(), "models.json")
	if errAbs := (CatalogSources{CommandCodeCatalog: absPath}).Validate(); errAbs != nil {
		t.Fatalf("unexpected error for absolute path: %v", errAbs)
	}
}

func TestRefreshModelCatalogsIncludesCommandCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"cc/test-1","name":"CC Test 1"}]}`))
	}))
	defer srv.Close()

	SetLocalModelCatalogs(true)
	t.Cleanup(func() {
		SetLocalModelCatalogs(false)
		if _, errRestore := loadCommandCodeModelsFromBytes(embeddedCommandCodeModelsJSON, "test-cleanup"); errRestore != nil {
			t.Errorf("restore embedded commandcode catalog failed: %v", errRestore)
		}
	})

	res, errRefresh := RefreshModelCatalogsWithPolicy(context.Background(), CatalogSources{
		CommandCodeCatalog: srv.URL,
	}, false)
	if errRefresh != nil {
		t.Fatalf("RefreshModelCatalogsWithPolicy failed: %v", errRefresh)
	}
	if res.CommandCodeCatalog != srv.URL {
		t.Errorf("res.CommandCodeCatalog = %q, want %q", res.CommandCodeCatalog, srv.URL)
	}
	status, ok := res.Catalogs["commandcode-catalog"]
	if !ok {
		t.Fatalf("res.Catalogs missing %q: %+v", "commandcode-catalog", res.Catalogs)
	}
	if !status.Refreshed {
		t.Errorf("res.Catalogs[%q].Refreshed = false, want true", "commandcode-catalog")
	}
	if !slices.Contains(res.ChangedProviders, "commandcode") {
		t.Errorf("res.ChangedProviders = %v, want %q included", res.ChangedProviders, "commandcode")
	}

	defs := GetStaticModelDefinitionsByChannel("commandcode")
	found := false
	for _, m := range defs {
		if m != nil && m.ID == "cc/test-1" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("GetStaticModelDefinitionsByChannel(%q) missing %q: %+v", "commandcode", "cc/test-1", defs)
	}
}
