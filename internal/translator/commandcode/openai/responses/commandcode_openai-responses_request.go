package responses

import (
	ccchat "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/commandcode/openai/chat-completions"
	oairesp "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/openai/openai/responses"
)

// ConvertOpenAIResponsesRequestToCommandCode maps Responses -> chat -> CommandCode envelope.
func ConvertOpenAIResponsesRequestToCommandCode(modelName string, rawJSON []byte, stream bool) ([]byte, error) {
	chat, err := oairesp.ConvertOpenAIResponsesRequestToOpenAIChatCompletions(modelName, rawJSON, stream)
	if err != nil {
		return nil, err
	}
	return ccchat.ConvertOpenAIRequestToCommandCode(modelName, chat, stream)
}
