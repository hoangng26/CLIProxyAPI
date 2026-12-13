package helps

import (
	"strings"

	"github.com/MoeForge/moego/json"
	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
)

// PromoteResponsesAdditionalToolsDoc moves Codex-specific additional_tools
// declarations (from input[] items and any top-level additional_tools array)
// into top-level tools[] for standard OpenAI Responses endpoints.
// Declarations are deduplicated by tool name with first-wins precedence so
// existing top-level tools remain authoritative.
func PromoteResponsesAdditionalToolsDoc(doc *ojson.Doc) bool {
	if doc == nil {
		return false
	}

	var promotedTools []ojson.Result
	inputChanged := false

	if input := doc.Get("input"); input.IsArray() {
		inputItems := input.Array()
		remainingInput := make([]json.RawMessage, 0, len(inputItems))
		for _, item := range inputItems {
			if strings.TrimSpace(item.Get("type").String()) != "additional_tools" {
				remainingInput = append(remainingInput, json.RawMessage(item.Raw))
				continue
			}
			inputChanged = true
			if extra := item.Get("tools"); extra.IsArray() {
				promotedTools = append(promotedTools, extra.Array()...)
			}
		}
		if inputChanged {
			rawInput, errMarshal := json.Marshal(remainingInput)
			if errMarshal != nil {
				return false
			}
			if errSet := doc.SetRawBytes("input", rawInput); errSet != nil {
				return false
			}
		}
	}

	topExtra := doc.Get("additional_tools")
	hasTopExtra := topExtra.Exists()
	if topExtra.IsArray() {
		promotedTools = append(promotedTools, topExtra.Array()...)
	}
	if hasTopExtra {
		_ = util.DeleteJSONDocIfExists(doc, "additional_tools")
	}

	if len(promotedTools) == 0 {
		return inputChanged || hasTopExtra
	}

	topLevelTools := doc.Get("tools")
	topLevelArray := topLevelTools.Array()
	tools := make([]json.RawMessage, 0, len(topLevelArray)+len(promotedTools))
	seenNames := make(map[string]struct{}, len(topLevelArray)+len(promotedTools))

	appendTool := func(tool ojson.Result) {
		if name := responsesDeduplicatedToolName(tool); name != "" {
			if _, exists := seenNames[name]; exists {
				return
			}
			seenNames[name] = struct{}{}
		}
		tools = append(tools, json.RawMessage(tool.Raw))
	}

	if topLevelTools.IsArray() {
		for _, tool := range topLevelArray {
			appendTool(tool)
		}
	}
	for _, tool := range promotedTools {
		appendTool(tool)
	}

	rawTools, errMarshal := json.Marshal(tools)
	if errMarshal != nil {
		return inputChanged || hasTopExtra
	}
	if errSet := doc.SetRawBytes("tools", rawTools); errSet != nil {
		return inputChanged || hasTopExtra
	}
	return true
}

func responsesDeduplicatedToolName(tool ojson.Result) string {
	switch strings.TrimSpace(tool.Get("type").String()) {
	case "function", "custom", "namespace":
		return strings.TrimSpace(tool.Get("name").String())
	default:
		return ""
	}
}
