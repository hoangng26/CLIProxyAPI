package helps

import (
	"bytes"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
)

// ResolveOpenAIChatResponsesEndpointURL resolves an HTTP/HTTPS Responses API endpoint URL
// from a configured provider base-url, supporting root URLs, /v1-suffixed URLs, and full
// /responses URLs.
func ResolveOpenAIChatResponsesEndpointURL(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	switch {
	case strings.HasSuffix(lower, "/responses"):
		return trimmed
	case strings.HasSuffix(lower, "/v1"):
		return trimmed + "/responses"
	default:
		return trimmed + "/v1/responses"
	}
}

// ResolveOpenAIChatResponsesWebsocketURL resolves a ws/wss Responses API URL from a
// configured provider base-url.
func ResolveOpenAIChatResponsesWebsocketURL(baseURL string) string {
	endpoint := ResolveOpenAIChatResponsesEndpointURL(baseURL)
	if endpoint == "" {
		return ""
	}
	lower := strings.ToLower(endpoint)
	switch {
	case strings.HasPrefix(lower, "https://"):
		return "wss://" + endpoint[len("https://"):]
	case strings.HasPrefix(lower, "http://"):
		return "ws://" + endpoint[len("http://"):]
	default:
		return endpoint
	}
}

// WrapOpenAIResponsesObjectAsTerminalEvent adapts a non-streaming Responses JSON object
// into a terminal SSE event envelope (`response.completed` or `response.incomplete`) for
// shared Codex/Responses response translators. Existing terminal events are preserved.
func WrapOpenAIResponsesObjectAsTerminalEvent(rawJSON []byte) ([]byte, bool) {
	trimmed := bytes.TrimSpace(rawJSON)
	if len(trimmed) == 0 || !ojson.ValidBytes(trimmed) {
		return nil, false
	}
	root := util.ParseGJSONBytesNoCopy(trimmed)
	eventType := root.Get("type").String()
	switch eventType {
	case "response.completed", "response.incomplete":
		return trimmed, true
	case "response.done":
		targetType := "response.completed"
		if strings.EqualFold(strings.TrimSpace(root.Get("response.status").String()), "incomplete") {
			targetType = "response.incomplete"
		}
		doc := ojson.NewDoc(trimmed)
		if errSet := doc.Set("type", targetType); errSet != nil {
			return nil, false
		}
		return doc.Bytes(), true
	}
	if eventType != "" {
		return nil, false
	}
	if root.Get("object").String() != "response" && !root.Get("output").Exists() {
		return nil, false
	}
	status := strings.ToLower(strings.TrimSpace(root.Get("status").String()))
	switch status {
	case "failed", "cancelled", "in_progress", "queued":
		return nil, false
	}
	targetType := "response.completed"
	if status == "incomplete" {
		targetType = "response.incomplete"
	}
	doc := ojson.NewDocString(`{}`)
	if errSet := doc.Set("type", targetType); errSet != nil {
		return nil, false
	}
	if errSet := doc.SetRawBytes("response", trimmed); errSet != nil {
		return nil, false
	}
	return doc.Bytes(), true
}
