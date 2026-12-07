// Package chat_completions translates OpenAI Chat Completions requests to CommandCode format.
package chat_completions

import (
	"errors"
	"runtime"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/google/uuid"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
)

const (
	defaultMaxTokens   = 32000
	defaultTemperature = 0.3
)

// BuildCommandCodeEnvelopeDoc returns the /alpha/generate skeleton as an *ojson.Doc.
func BuildCommandCodeEnvelopeDoc(modelName string, stream bool) *ojson.Doc {
	doc := ojson.NewDoc([]byte(`{"threadId":"","memory":"","config":{},"params":{}}`))
	_ = doc.Set("threadId", uuid.NewString())
	_ = doc.Set("memory", "")
	_ = doc.Set("config.workingDir", "")
	_ = doc.Set("config.date", time.Now().UTC().Format("2006-01-02"))
	_ = doc.Set("config.environment", runtime.GOOS)
	_ = doc.SetRawBytes("config.structure", []byte("[]"))
	_ = doc.Set("config.isGitRepo", false)
	_ = doc.Set("config.currentBranch", "")
	_ = doc.Set("config.mainBranch", "")
	_ = doc.Set("config.gitStatus", "")
	_ = doc.SetRawBytes("config.recentCommits", []byte("[]"))
	_ = doc.Set("params.model", modelName)
	_ = doc.Set("params.stream", stream)
	return doc
}

// ConvertToolsRaw maps OpenAI or Anthropic tool lists to CommandCode params.tools.
func ConvertToolsRaw(tools ojson.Result) ([]byte, bool) {
	if !tools.IsArray() || len(tools.Array()) == 0 {
		return nil, false
	}
	outDoc := ojson.NewDoc([]byte("[]"))
	count := 0
	tools.ForEach(func(_, t ojson.Result) bool {
		var name, desc string
		var schema []byte
		if t.Get("type").String() == "function" && t.Get("function").Exists() {
			fn := t.Get("function")
			name = fn.Get("name").String()
			desc = fn.Get("description").String()
			if p := fn.Get("parameters"); p.Exists() {
				schema = []byte(p.Raw)
			} else {
				schema = []byte(`{"type":"object"}`)
			}
		} else if t.Get("name").Exists() {
			name = t.Get("name").String()
			desc = t.Get("description").String()
			if s := t.Get("input_schema"); s.Exists() {
				schema = []byte(s.Raw)
			} else if p := t.Get("parameters"); p.Exists() {
				schema = []byte(p.Raw)
			} else {
				return true
			}
		} else {
			return true
		}
		itemDoc := ojson.NewDoc([]byte(`{}`))
		_ = itemDoc.Set("name", name)
		_ = itemDoc.Set("description", desc)
		_ = itemDoc.SetRawBytes("input_schema", schema)
		_ = outDoc.SetRawBytes("-1", itemDoc.Bytes())
		count++
		return true
	})
	if count == 0 {
		return nil, false
	}
	return outDoc.Bytes(), true
}

// ConvertOpenAIRequestToCommandCode transforms an OpenAI chat-completions body into a
// CommandCode /alpha/generate envelope.
func ConvertOpenAIRequestToCommandCode(modelName string, rawJSON []byte, stream bool) ([]byte, error) {
	if !ojson.ValidBytes(rawJSON) {
		return nil, errors.New("invalid JSON request")
	}
	root := util.ParseGJSONBytesNoCopy(rawJSON)

	doc := BuildCommandCodeEnvelopeDoc(modelName, stream)

	maxTokens := int64(defaultMaxTokens)
	if v := root.Get("max_tokens"); v.Exists() && v.Type != ojson.Null {
		maxTokens = v.Int()
	} else if v := root.Get("max_completion_tokens"); v.Exists() && v.Type != ojson.Null {
		maxTokens = v.Int()
	} else if v := root.Get("max_output_tokens"); v.Exists() && v.Type != ojson.Null {
		maxTokens = v.Int()
	}
	_ = doc.Set("params.max_tokens", maxTokens)

	temp := defaultTemperature
	if v := root.Get("temperature"); v.Exists() && v.Type != ojson.Null {
		temp = v.Float()
	}
	_ = doc.Set("params.temperature", temp)

	if v := root.Get("top_p"); v.Exists() && v.Type != ojson.Null {
		_ = doc.Set("params.top_p", v.Float())
	}

	messages, system := convertMessages(root.Get("messages"))
	_ = doc.SetRawBytes("params.messages", messages)
	if system != "" {
		_ = doc.Set("params.system", system)
	}

	if tools, ok := ConvertToolsRaw(root.Get("tools")); ok {
		_ = doc.SetRawBytes("params.tools", tools)
	}

	return doc.Bytes(), nil
}

func convertMessages(messages ojson.Result) (raw []byte, system string) {
	if !messages.IsArray() {
		return []byte("[]"), ""
	}

	outDoc := ojson.NewDoc([]byte("[]"))
	var systemParts []string
	// OpenCode/AI SDK clients often omit tool message "name". CommandCode/AI SDK
	// tool-result parts require toolName, so backfill from the matching tool_call.
	toolNameByCallID := make(map[string]string)

	messages.ForEach(func(_, m ojson.Result) bool {
		role := m.Get("role").String()
		switch role {
		case "system":
			t := flattenText(m.Get("content"))
			if t != "" {
				systemParts = append(systemParts, t)
			}
		case "tool":
			value := flattenText(m.Get("content"))
			blockDoc := ojson.NewDoc([]byte(`{}`))
			_ = blockDoc.Set("type", "tool-result")
			toolCallID := firstNonEmpty(
				strings.TrimSpace(m.Get("tool_call_id").String()),
				strings.TrimSpace(m.Get("call_id").String()),
			)
			toolName := firstNonEmpty(strings.TrimSpace(m.Get("name").String()), toolNameByCallID[toolCallID])
			_ = blockDoc.Set("toolCallId", toolCallID)
			_ = blockDoc.Set("toolName", toolName)
			_ = blockDoc.Set("output.type", "text")
			_ = blockDoc.Set("output.value", value)
			msgDoc := ojson.NewDoc([]byte(`{"role":"tool","content":[]}`))
			_ = msgDoc.SetRawBytes("content.-1", blockDoc.Bytes())
			_ = outDoc.SetRawBytes("-1", msgDoc.Bytes())
		case "assistant":
			contentDoc := ojson.NewDoc([]byte("[]"))
			blockCount := 0
			if text := flattenText(m.Get("content")); text != "" {
				tbDoc := ojson.NewDoc([]byte(`{"type":"text"}`))
				_ = tbDoc.Set("text", text)
				_ = contentDoc.SetRawBytes("-1", tbDoc.Bytes())
				blockCount++
			}
			if tcs := m.Get("tool_calls"); tcs.IsArray() {
				tcs.ForEach(func(_, tc ojson.Result) bool {
					fn := tc.Get("function")
					blockDoc := ojson.NewDoc([]byte(`{"type":"tool-call"}`))
					toolCallID := firstNonEmpty(
						strings.TrimSpace(tc.Get("id").String()),
						strings.TrimSpace(tc.Get("tool_call_id").String()),
						strings.TrimSpace(tc.Get("call_id").String()),
					)
					toolName := strings.TrimSpace(fn.Get("name").String())
					if toolCallID != "" && toolName != "" {
						toolNameByCallID[toolCallID] = toolName
					}
					_ = blockDoc.Set("toolCallId", toolCallID)
					_ = blockDoc.Set("toolName", toolName)
					_ = blockDoc.SetRawBytes("input", safeParseJSON(fn.Get("arguments").String()))
					_ = contentDoc.SetRawBytes("-1", blockDoc.Bytes())
					blockCount++
					return true
				})
			}
			contentBytes := contentDoc.Bytes()
			if blockCount == 0 {
				contentBytes = []byte(`[{"type":"text","text":""}]`)
			}
			msgDoc := ojson.NewDoc([]byte(`{"role":"assistant"}`))
			_ = msgDoc.SetRawBytes("content", contentBytes)
			_ = outDoc.SetRawBytes("-1", msgDoc.Bytes())
		default: // user and unknown -> user
			msgDoc := ojson.NewDoc([]byte(`{"role":"user"}`))
			_ = msgDoc.SetRawBytes("content", toContentBlocks(m.Get("content")))
			_ = outDoc.SetRawBytes("-1", msgDoc.Bytes())
		}
		return true
	})

	if len(systemParts) > 0 {
		system = strings.Join(systemParts, "\n\n")
	}
	return outDoc.Bytes(), system
}

func flattenText(content ojson.Result) string {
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
		return strings.Join(parts, "\n")
	}
	return content.String()
}

func toContentBlocks(content ojson.Result) []byte {
	if !content.Exists() || content.Type == ojson.Null {
		return []byte(`[{"type":"text","text":""}]`)
	}
	if content.Type == ojson.String {
		doc := ojson.NewDoc([]byte(`[{"type":"text"}]`))
		_ = doc.Set("0.text", content.String())
		return doc.Bytes()
	}
	if content.IsArray() {
		outDoc := ojson.NewDoc([]byte("[]"))
		count := 0
		content.ForEach(func(_, part ojson.Result) bool {
			if part.Type == ojson.String {
				bDoc := ojson.NewDoc([]byte(`{"type":"text"}`))
				_ = bDoc.Set("text", part.String())
				_ = outDoc.SetRawBytes("-1", bDoc.Bytes())
				count++
				return true
			}
			typ := part.Get("type").String()
			switch typ {
			case "text":
				bDoc := ojson.NewDoc([]byte(`{"type":"text"}`))
				_ = bDoc.Set("text", part.Get("text").String())
				_ = outDoc.SetRawBytes("-1", bDoc.Bytes())
				count++
			case "image_url", "image":
				_ = outDoc.SetRawBytes("-1", []byte(`{"type":"text","text":"[image omitted]"}`))
				count++
			default:
				if t := part.Get("text"); t.Exists() && t.Type == ojson.String {
					bDoc := ojson.NewDoc([]byte(`{"type":"text"}`))
					_ = bDoc.Set("text", t.String())
					_ = outDoc.SetRawBytes("-1", bDoc.Bytes())
					count++
				}
			}
			return true
		})
		if count == 0 {
			return []byte(`[{"type":"text","text":""}]`)
		}
		return outDoc.Bytes()
	}
	doc := ojson.NewDoc([]byte(`[{"type":"text"}]`))
	_ = doc.Set("0.text", content.String())
	return doc.Bytes()
}

func safeParseJSON(s string) []byte {
	if s == "" {
		return []byte("{}")
	}
	if ojson.Valid(s) {
		return []byte(s)
	}
	return []byte("{}")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
