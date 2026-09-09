package responses

import (
	. "github.com/router-for-me/CLIProxyAPI/v7/internal/constant"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/interfaces"
	openairesp "github.com/router-for-me/CLIProxyAPI/v7/internal/translator/openai/openai/responses"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/translator/translator"
)

func init() {
	translator.Register(
		OpenaiResponse,
		Claude,
		ConvertOpenAIResponsesRequestToClaude,
		interfaces.TranslateResponse{
			Stream:    ConvertClaudeResponseToOpenAIResponses,
			NonStream: ConvertClaudeResponseToOpenAIResponsesNonStream,
		},
	)
	translator.Register(
		Claude,
		OpenaiResponse,
		openairesp.ConvertClaudeRequestToOpenAIResponses,
		interfaces.TranslateResponse{
			Stream:    openairesp.ConvertOpenAIResponsesResponseToClaude,
			NonStream: openairesp.ConvertOpenAIResponsesResponseToClaudeNonStream,
		},
	)
}
