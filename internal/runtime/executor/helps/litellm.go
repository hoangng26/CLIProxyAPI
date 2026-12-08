package helps

import (
	"bytes"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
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

// RewriteResponseModelDoc rewrites top-level "model" to alias when alias is non-empty.
func RewriteResponseModelDoc(data []byte, alias string) []byte {
	alias = strings.TrimSpace(alias)
	if alias == "" || len(data) == 0 {
		return data
	}
	if !ojson.GetBytes(data, "model").Exists() {
		return data
	}
	doc := ojson.NewDoc(data)
	if err := doc.Set("model", alias); err != nil {
		return data
	}
	return doc.Bytes()
}

// RewriteLiteLLMStreamLine rewrites "model" in an SSE data line when alias is non-empty.
func RewriteLiteLLMStreamLine(line []byte, alias string) []byte {
	alias = strings.TrimSpace(alias)
	if alias == "" || len(line) == 0 {
		return line
	}
	trimmed := bytes.TrimSpace(line)
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return line
	}
	payload := bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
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
