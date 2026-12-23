// Package claude translates Claude /v1/messages requests to CommandCode format.
package claude

import (
	"errors"
	"strings"

	"github.com/MoeForge/moego/ojson"
	ccchat "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/commandcode/openai/chat-completions"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
)

// ConvertClaudeRequestToCommandCode maps a Claude /v1/messages body into a
// CommandCode /alpha/generate envelope.
func ConvertClaudeRequestToCommandCode(modelName string, rawJSON []byte, stream bool) ([]byte, error) {
	if !ojson.ValidBytes(rawJSON) {
		return nil, errors.New("invalid JSON request")
	}

	root := util.ParseGJSONBytesNoCopy(rawJSON)
	doc := ccchat.BuildCommandCodeEnvelopeDoc(modelName, stream)

	maxTokens := int64(ccchat.DefaultMaxTokens)
	if v := root.Get("max_tokens"); v.Exists() && v.Type != ojson.Null {
		maxTokens = v.Int()
	}
	_ = doc.Set("params.max_tokens", ccchat.ClampMaxTokens(maxTokens))

	temp := ccchat.DefaultTemperature
	if v := root.Get("temperature"); v.Exists() && v.Type != ojson.Null {
		temp = v.Float()
	}
	_ = doc.Set("params.temperature", temp)

	if v := root.Get("top_p"); v.Exists() && v.Type != ojson.Null {
		_ = doc.Set("params.top_p", v.Float())
	}

	if effort := ccchat.ExtractReasoningEffort(root); effort != "" {
		_ = doc.Set("params.reasoning_effort", effort)
	}

	if system := convertClaudeSystem(root.Get("system")); system != "" {
		_ = doc.Set("params.system", system)
	}

	messagesDoc := convertClaudeMessagesDoc(root.Get("messages"))
	_ = doc.SetRawBytes("params.messages", messagesDoc.Bytes())

	if tools, ok := ccchat.ConvertToolsRaw(root.Get("tools")); ok {
		_ = doc.SetRawBytes("params.tools", tools)
	}

	return doc.Bytes(), nil
}

func convertClaudeSystem(system ojson.Result) string {
	if !system.Exists() || system.Type == ojson.Null {
		return ""
	}
	if system.Type == ojson.String {
		return system.String()
	}
	if !system.IsArray() {
		return ""
	}
	var parts []string
	system.ForEach(func(_, block ojson.Result) bool {
		if block.Type == ojson.String {
			parts = append(parts, block.String())
			return true
		}
		if t := block.Get("text"); t.Exists() && t.Type == ojson.String {
			parts = append(parts, t.String())
		}
		return true
	})
	return strings.Join(parts, "\n\n")
}

func convertClaudeMessagesDoc(messages ojson.Result) *ojson.Doc {
	outDoc := ojson.NewDoc([]byte("[]"))
	if !messages.Exists() || !messages.IsArray() {
		return outDoc
	}

	toolNameByCallID := make(map[string]string)
	sawUserOrAssistant := false
	emittedFromUserOrAssistant := false

	messages.ForEach(func(_, m ojson.Result) bool {
		role := m.Get("role").String()
		switch role {
		case "assistant":
			sawUserOrAssistant = true
			contentDoc, names := convertAssistantContentDoc(m.Get("content"))
			for id, name := range names {
				toolNameByCallID[id] = name
			}
			if contentDoc == nil {
				return true
			}
			msgDoc := ojson.NewDoc([]byte(`{"role":"assistant"}`))
			_ = msgDoc.SetRawBytes("content", contentDoc.Bytes())
			_ = outDoc.SetRawBytes("-1", msgDoc.Bytes())
			emittedFromUserOrAssistant = true
		case "user":
			sawUserOrAssistant = true
			userDocs := convertUserContentDocs(m.Get("content"), toolNameByCallID)
			if len(userDocs) == 0 {
				return true
			}
			for _, msgDoc := range userDocs {
				_ = outDoc.SetRawBytes("-1", msgDoc.Bytes())
			}
			emittedFromUserOrAssistant = true
		}
		return true
	})

	if sawUserOrAssistant && !emittedFromUserOrAssistant {
		emptyDoc := ojson.NewDoc([]byte(`{"role":"user","content":[{"type":"text","text":""}]}`))
		_ = outDoc.SetRawBytes("-1", emptyDoc.Bytes())
	}
	return outDoc
}

func convertAssistantContentDoc(content ojson.Result) (doc *ojson.Doc, toolNames map[string]string) {
	toolNames = make(map[string]string)
	if !content.Exists() || content.Type == ojson.Null {
		return nil, toolNames
	}

	outDoc := ojson.NewDoc([]byte("[]"))
	count := 0

	appendText := func(text string) {
		bDoc := ojson.NewDoc([]byte(`{"type":"text"}`))
		_ = bDoc.Set("text", text)
		_ = outDoc.SetRawBytes("-1", bDoc.Bytes())
		count++
	}

	if content.Type == ojson.String {
		appendText(content.String())
		return outDoc, toolNames
	}
	if !content.IsArray() {
		return nil, toolNames
	}

	content.ForEach(func(_, part ojson.Result) bool {
		if part.Type == ojson.String {
			appendText(part.String())
			return true
		}
		if shouldDropClaudePart(part) {
			return true
		}
		switch part.Get("type").String() {
		case "text":
			appendText(part.Get("text").String())
		case "tool_use":
			id := strings.TrimSpace(part.Get("id").String())
			name := strings.TrimSpace(part.Get("name").String())
			if id != "" && name != "" {
				toolNames[id] = name
			}
			blockDoc := ojson.NewDoc([]byte(`{"type":"tool-call"}`))
			_ = blockDoc.Set("toolCallId", id)
			_ = blockDoc.Set("toolName", name)
			if input := part.Get("input"); input.Exists() && input.IsObject() {
				_ = blockDoc.SetRawBytes("input", []byte(input.Raw))
			} else {
				_ = blockDoc.SetRawBytes("input", []byte("{}"))
			}
			_ = outDoc.SetRawBytes("-1", blockDoc.Bytes())
			count++
		}
		return true
	})
	if count == 0 {
		return nil, toolNames
	}
	return outDoc, toolNames
}

func convertUserContentDocs(content ojson.Result, toolNameByCallID map[string]string) []*ojson.Doc {
	if !content.Exists() || content.Type == ojson.Null {
		return nil
	}

	if content.Type == ojson.String {
		return []*ojson.Doc{newUserTextMessageDoc(content.String())}
	}
	if !content.IsArray() {
		return nil
	}

	var msgs []*ojson.Doc
	textBlocksDoc := ojson.NewDoc([]byte("[]"))
	textCount := 0

	flushText := func() {
		if textCount == 0 {
			return
		}
		msgDoc := ojson.NewDoc([]byte(`{"role":"user"}`))
		_ = msgDoc.SetRawBytes("content", textBlocksDoc.Bytes())
		msgs = append(msgs, msgDoc)
		textBlocksDoc = ojson.NewDoc([]byte("[]"))
		textCount = 0
	}

	appendText := func(text string) {
		bDoc := ojson.NewDoc([]byte(`{"type":"text"}`))
		_ = bDoc.Set("text", text)
		_ = textBlocksDoc.SetRawBytes("-1", bDoc.Bytes())
		textCount++
	}

	content.ForEach(func(_, part ojson.Result) bool {
		if part.Type == ojson.String {
			appendText(part.String())
			return true
		}
		if shouldDropClaudePart(part) {
			return true
		}
		switch part.Get("type").String() {
		case "text":
			appendText(part.Get("text").String())
		case "tool_result":
			flushText()
			msgs = append(msgs, newToolResultMessageDoc(part, toolNameByCallID))
		}
		return true
	})
	flushText()
	return msgs
}

func newUserTextMessageDoc(text string) *ojson.Doc {
	msgDoc := ojson.NewDoc([]byte(`{"role":"user","content":[{"type":"text"}]}`))
	_ = msgDoc.Set("content.0.text", text)
	return msgDoc
}

func newToolResultMessageDoc(part ojson.Result, toolNameByCallID map[string]string) *ojson.Doc {
	toolCallID := firstNonEmpty(
		strings.TrimSpace(part.Get("tool_use_id").String()),
		strings.TrimSpace(part.Get("tool_call_id").String()),
	)
	toolName := firstNonEmpty(strings.TrimSpace(part.Get("name").String()), toolNameByCallID[toolCallID], "unknown")
	outputType := "text"
	if part.Get("is_error").Bool() {
		outputType = "error-text"
	}
	blockDoc := ojson.NewDoc([]byte(`{"type":"tool-result"}`))
	_ = blockDoc.Set("toolCallId", toolCallID)
	_ = blockDoc.Set("toolName", toolName)
	_ = blockDoc.Set("output.type", outputType)
	_ = blockDoc.Set("output.value", flattenToolResultValue(part.Get("content")))
	msgDoc := ojson.NewDoc([]byte(`{"role":"tool","content":[]}`))
	_ = msgDoc.SetRawBytes("content.-1", blockDoc.Bytes())
	return msgDoc
}

func flattenToolResultValue(content ojson.Result) string {
	if !content.Exists() || content.Type == ojson.Null {
		return ""
	}
	if content.Type == ojson.String {
		return content.String()
	}
	if content.IsArray() {
		var parts []string
		content.ForEach(func(_, p ojson.Result) bool {
			if p.Type == ojson.String {
				parts = append(parts, p.String())
			} else if t := p.Get("text"); t.Exists() && t.Type == ojson.String {
				parts = append(parts, t.String())
			}
			return true
		})
		return strings.Join(parts, "")
	}
	return content.String()
}

func shouldDropClaudePart(part ojson.Result) bool {
	switch part.Get("type").String() {
	case "thinking", "redacted_thinking", "image", "image_url":
		return true
	}
	if part.Get("source.data").Exists() || part.Get("source.base64").Exists() {
		return true
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
