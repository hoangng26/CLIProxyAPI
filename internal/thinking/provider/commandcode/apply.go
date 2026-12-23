// Package commandcode implements thinking configuration for CommandCode models.
package commandcode

import (
	"fmt"
	"slices"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/thinking"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
)

const commandCodeLevelOff = "off"

var validCommandCodeLevels = []string{
	commandCodeLevelOff,
	string(thinking.LevelLow),
	string(thinking.LevelMedium),
	string(thinking.LevelHigh),
	string(thinking.LevelXHigh),
	string(thinking.LevelMax),
}

// Applier implements thinking.ProviderApplier for CommandCode models.
type Applier struct{}

var _ thinking.ProviderDocApplier = (*Applier)(nil)

// NewApplier creates a new CommandCode thinking applier.
func NewApplier() *Applier {
	return &Applier{}
}

func init() {
	thinking.RegisterProvider("commandcode", NewApplier())
}

// Apply applies thinking configuration to a CommandCode request body.
func (a *Applier) Apply(body []byte, config thinking.ThinkingConfig, modelInfo *registry.ModelInfo) ([]byte, error) {
	if len(body) == 0 || !ojson.ValidBytes(body) {
		body = []byte("{}")
	}
	doc := ojson.NewDoc(body)
	if err := a.ApplyDoc(doc, config, modelInfo); err != nil {
		return body, err
	}
	return doc.Bytes(), nil
}

// ApplyDoc applies thinking configuration onto doc in place.
func (a *Applier) ApplyDoc(doc *ojson.Doc, config thinking.ThinkingConfig, modelInfo *registry.ModelInfo) error {
	if doc == nil {
		return nil
	}
	effort, clear, err := resolveCommandCodeEffort(config)
	if err != nil {
		return err
	}
	if clear {
		if errDelete := util.DeleteJSONDocIfExists(doc, "params.reasoning_effort"); errDelete != nil {
			return fmt.Errorf("commandcode thinking: failed to clear params.reasoning_effort: %w", errDelete)
		}
		return nil
	}
	if effort == "" {
		return nil
	}
	if errSet := doc.Set("params.reasoning_effort", effort); errSet != nil {
		return fmt.Errorf("commandcode thinking: failed to set params.reasoning_effort: %w", errSet)
	}
	return nil
}

func resolveCommandCodeEffort(config thinking.ThinkingConfig) (effort string, clear bool, err error) {
	var raw string
	switch config.Mode {
	case thinking.ModeNone:
		// Per ThinkingConfig contract, ModeNone ignores Level.
		return "", true, nil
	case thinking.ModeAuto:
		raw = string(thinking.LevelHigh)
	case thinking.ModeLevel:
		raw = strings.ToLower(strings.TrimSpace(string(config.Level)))
	case thinking.ModeBudget:
		lvl, okConvert := thinking.ConvertBudgetToLevel(config.Budget)
		if !okConvert {
			return "", false, thinking.NewThinkingError(
				thinking.ErrUnknownLevel,
				fmt.Sprintf("budget %d cannot be converted to a valid level", config.Budget),
			)
		}
		raw = strings.ToLower(strings.TrimSpace(lvl))
	default:
		return "", false, nil
	}

	switch raw {
	case "":
		return "", false, nil
	case string(thinking.LevelNone):
		return "", true, nil
	case string(thinking.LevelAuto):
		raw = string(thinking.LevelHigh)
	case string(thinking.LevelMinimal):
		raw = string(thinking.LevelLow)
	}

	if !slices.Contains(validCommandCodeLevels, raw) {
		return "", false, thinking.NewThinkingError(
			thinking.ErrLevelNotSupported,
			fmt.Sprintf("level %q not supported for commandcode, valid levels: %s", raw, strings.Join(validCommandCodeLevels, ", ")),
		)
	}
	return raw, false, nil
}
