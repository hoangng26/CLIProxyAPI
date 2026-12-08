package helps

import (
	"bytes"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

const (
	liteLLMChatCompletionsPath = "/v1/chat/completions"
	liteLLMResponsesPath       = "/v1/responses"
	liteLLMMessagesPath        = "/v1/messages"
)

// NormalizeLiteLLMBaseURL trims whitespace, trailing slashes, and a trailing /v1 segment.
func NormalizeLiteLLMBaseURL(raw string) string {
	return config.NormalizeLiteLLMBaseURL(raw)
}

// LiteLLMTargetPath resolves the native LiteLLM Proxy endpoint path for a client protocol.
func LiteLLMTargetPath(format sdktranslator.Format) (string, bool) {
	switch format {
	case sdktranslator.FormatOpenAI:
		return liteLLMChatCompletionsPath, true
	case sdktranslator.FormatOpenAIResponse:
		return liteLLMResponsesPath, true
	case sdktranslator.FormatClaude:
		return liteLLMMessagesPath, true
	default:
		return "", false
	}
}

// RewriteResponseModelDoc rewrites "model", "message.model", or "response.model" to alias when non-empty.
func RewriteResponseModelDoc(data []byte, alias string) []byte {
	alias = strings.TrimSpace(alias)
	if alias == "" || len(data) == 0 {
		return data
	}
	var targetPath string
	switch {
	case ojson.GetBytes(data, "model").Exists():
		targetPath = "model"
	case ojson.GetBytes(data, "message.model").Exists():
		targetPath = "message.model"
	case ojson.GetBytes(data, "response.model").Exists():
		targetPath = "response.model"
	default:
		return data
	}
	doc := ojson.NewDoc(data)
	if err := doc.Set(targetPath, alias); err != nil {
		return data
	}
	return doc.Bytes()
}

// ExtractLiteLLMOpenAIDataPayload strips "data:" framing and skips non-data / [DONE] SSE lines for OpenAI Chat handlers.
func ExtractLiteLLMOpenAIDataPayload(line []byte) ([]byte, bool) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || trimmed[0] == ':' || !bytes.HasPrefix(trimmed, []byte("data:")) {
		return nil, false
	}
	payload := bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
		return nil, false
	}
	return payload, true
}

// RewriteLiteLLMStreamLine rewrites model fields inside an SSE data line when alias is non-empty.
func RewriteLiteLLMStreamLine(line []byte, alias string) []byte {
	alias = strings.TrimSpace(alias)
	if alias == "" || len(line) == 0 {
		return line
	}
	payload, ok := ExtractLiteLLMOpenAIDataPayload(line)
	if !ok {
		return line
	}
	rewritten := RewriteResponseModelDoc(payload, alias)
	if bytes.Equal(rewritten, payload) {
		return line
	}
	out := make([]byte, 0, len("data: ")+len(rewritten))
	out = append(out, "data: "...)
	out = append(out, rewritten...)
	return out
}

// ParseLiteLLMResponsesStreamUsage extracts usage from OpenAI Responses SSE lines (nested under response.usage).
func ParseLiteLLMResponsesStreamUsage(line []byte) (usage.Detail, bool) {
	payload, ok := ExtractLiteLLMOpenAIDataPayload(line)
	if !ok {
		return usage.Detail{}, false
	}
	respUsage := ojson.GetBytes(payload, "response.usage")
	if !respUsage.Exists() {
		return ParseOpenAIStreamUsage(line)
	}
	in := respUsage.Get("input_tokens").Int()
	out := respUsage.Get("output_tokens").Int()
	total := respUsage.Get("total_tokens").Int()
	if total == 0 {
		total = in + out
	}
	cached := respUsage.Get("input_tokens_details.cached_tokens").Int()
	reasoning := respUsage.Get("output_tokens_details.reasoning_tokens").Int()
	if in == 0 && out == 0 && total == 0 {
		return usage.Detail{}, false
	}
	return usage.Detail{
		InputTokens:     in,
		OutputTokens:    out,
		TotalTokens:     total,
		CachedTokens:    cached,
		ReasoningTokens: reasoning,
	}, true
}
