package interactions

import (
	ccchat "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/commandcode/openai/chat-completions"
	oiachat "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/openai/interactions/chat-completions"
)

// ConvertInteractionsRequestToCommandCode maps Interactions -> chat -> CommandCode envelope.
func ConvertInteractionsRequestToCommandCode(modelName string, rawJSON []byte, stream bool) ([]byte, error) {
	chat, err := oiachat.ConvertInteractionsRequestToOpenAI(modelName, rawJSON, stream)
	if err != nil {
		return nil, err
	}
	return ccchat.ConvertOpenAIRequestToCommandCode(modelName, chat, stream)
}
