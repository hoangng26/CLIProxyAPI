package registry

import (
	"bytes"
	_ "embed"
	"fmt"
	"strings"
	"sync"

	"github.com/MoeForge/moego/json"
	log "github.com/sirupsen/logrus"
)

//go:embed models/commandcode_models.json
var embeddedCommandCodeModelsJSON []byte

type commandCodeModelsPayload struct {
	Object string                      `json:"object"`
	Data   []commandCodeModelWireEntry `json:"data"`
}

type commandCodeModelWireEntry struct {
	ID            string `json:"id"`
	Object        string `json:"object"`
	Created       int64  `json:"created"`
	OwnedBy       string `json:"owned_by"`
	Name          string `json:"name"`
	ContextLength int    `json:"context_length"`
}

type commandCodeModelsStore struct {
	mu       sync.RWMutex
	models   []*ModelInfo
	rawJSON  []byte
	revision uint64
}

var commandCodeCatalogStore = &commandCodeModelsStore{}

func init() {
	if _, err := loadCommandCodeModelsFromBytes(embeddedCommandCodeModelsJSON, "embed"); err != nil {
		log.Warnf("registry: failed to parse embedded commandcode_models.json: %v", err)
	}
}

// GetCommandCodeModels returns a defensive copy of the active CommandCode model catalog.
func GetCommandCodeModels() []*ModelInfo {
	return cloneModelInfos(commandCodeModelDefinitions())
}

func commandCodeModelDefinitions() []*ModelInfo {
	commandCodeCatalogStore.mu.RLock()
	defer commandCodeCatalogStore.mu.RUnlock()
	return commandCodeCatalogStore.models
}

func loadCommandCodeModelsFromBytes(data []byte, source string) (bool, error) {
	models, err := ValidateCommandCodeModelsJSON(data)
	if err != nil {
		return false, fmt.Errorf("%s: %w", source, err)
	}

	clonedData := append([]byte(nil), data...)
	commandCodeCatalogStore.mu.Lock()
	if bytes.Equal(commandCodeCatalogStore.rawJSON, clonedData) {
		commandCodeCatalogStore.mu.Unlock()
		return false, nil
	}
	commandCodeCatalogStore.models = models
	commandCodeCatalogStore.rawJSON = clonedData
	commandCodeCatalogStore.revision++
	commandCodeCatalogStore.mu.Unlock()

	return true, nil
}

// ValidateCommandCodeModelsJSON parses and validates a CommandCode model catalog payload
// in {"object":"list","data":[...]} wire format.
func ValidateCommandCodeModelsJSON(data []byte) ([]*ModelInfo, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("empty CommandCode models payload")
	}

	var payload commandCodeModelsPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("decode CommandCode models: %w", err)
	}
	if len(payload.Data) == 0 {
		return nil, fmt.Errorf("CommandCode models payload has no data")
	}

	out := make([]*ModelInfo, 0, len(payload.Data))
	seen := make(map[string]struct{}, len(payload.Data))
	for i, entry := range payload.Data {
		id := strings.TrimSpace(entry.ID)
		if id == "" {
			return nil, fmt.Errorf("CommandCode models data[%d]: id is required", i)
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}

		displayName := strings.TrimSpace(entry.Name)
		if displayName == "" {
			displayName = id
		}
		object := strings.TrimSpace(entry.Object)
		if object == "" {
			object = "model"
		}

		out = append(out, &ModelInfo{
			ID:              id,
			Object:          object,
			Created:         entry.Created,
			OwnedBy:         "commandcode",
			Type:            "commandcode",
			DisplayName:     displayName,
			Name:            id,
			ContextLength:   entry.ContextLength,
			InputTokenLimit: entry.ContextLength,
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("CommandCode models payload produced no valid models")
	}
	return out, nil
}
