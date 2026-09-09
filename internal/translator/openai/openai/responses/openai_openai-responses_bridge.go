package responses

import (
	"bytes"
	"context"
	"strings"

	codexclaude "github.com/router-for-me/CLIProxyAPI/v7/internal/translator/codex/claude"
	codexchat "github.com/router-for-me/CLIProxyAPI/v7/internal/translator/codex/openai/chat-completions"
	openaiclaude "github.com/router-for-me/CLIProxyAPI/v7/internal/translator/openai/claude"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// ConvertOpenAIChatCompletionsRequestToOpenAIResponses converts a Chat
// Completions request into the common Responses request shape used by the
// native Responses executor.
func ConvertOpenAIChatCompletionsRequestToOpenAIResponses(modelName string, rawJSON []byte, stream bool) []byte {
	root := gjson.ParseBytes(rawJSON)
	out := []byte(`{"model":"","input":[],"stream":false}`)
	out, _ = sjson.SetBytes(out, "model", modelName)
	out, _ = sjson.SetBytes(out, "stream", stream)

	instructions := make([]string, 0)
	input := make([][]byte, 0)
	root.Get("messages").ForEach(func(_, message gjson.Result) bool {
		role := message.Get("role").String()
		content := message.Get("content")
		switch role {
		case "system", "developer":
			if text := chatContentText(content); text != "" {
				instructions = append(instructions, text)
			}
		case "tool":
			item := []byte(`{"type":"function_call_output","call_id":"","output":""}`)
			item, _ = sjson.SetBytes(item, "call_id", message.Get("tool_call_id").String())
			item, _ = sjson.SetBytes(item, "output", chatContentText(content))
			input = append(input, item)
		default:
			item := []byte(`{"type":"message","role":"user","content":[]}`)
			if role == "assistant" {
				item, _ = sjson.SetBytes(item, "role", "assistant")
			}
			parts := responsesContentParts(content, role == "assistant")
			if len(parts) > 0 {
				item, _ = sjson.SetRawBytes(item, "content", rawArray(parts))
			}
			input = append(input, item)
			message.Get("tool_calls").ForEach(func(_, call gjson.Result) bool {
				function := call.Get("function")
				callItem := []byte(`{"type":"function_call","call_id":"","name":"","arguments":""}`)
				callItem, _ = sjson.SetBytes(callItem, "call_id", call.Get("id").String())
				callItem, _ = sjson.SetBytes(callItem, "name", function.Get("name").String())
				callItem, _ = sjson.SetBytes(callItem, "arguments", function.Get("arguments").String())
				input = append(input, callItem)
				return true
			})
		}
		return true
	})
	if len(instructions) > 0 {
		out, _ = sjson.SetBytes(out, "instructions", strings.Join(instructions, "\n\n"))
	}
	if len(input) > 0 {
		out, _ = sjson.SetRawBytes(out, "input", rawArray(input))
	}
	if tools := convertChatTools(root.Get("tools")); len(tools) > 0 {
		out, _ = sjson.SetRawBytes(out, "tools", rawArray(tools))
	}
	for _, field := range []string{"temperature", "top_p", "parallel_tool_calls", "tool_choice", "metadata", "store", "include", "reasoning"} {
		if value := root.Get(field); value.Exists() {
			out, _ = sjson.SetRawBytes(out, field, []byte(value.Raw))
		}
	}
	if value := root.Get("max_completion_tokens"); value.Exists() {
		out, _ = sjson.SetBytes(out, "max_output_tokens", value.Int())
	} else if value := root.Get("max_tokens"); value.Exists() {
		out, _ = sjson.SetBytes(out, "max_output_tokens", value.Int())
	}
	if responseFormat := root.Get("response_format"); responseFormat.Exists() {
		out, _ = sjson.SetRawBytes(out, "text.format", convertChatResponseFormat(responseFormat))
	}
	if effort := root.Get("reasoning_effort"); effort.Exists() {
		out, _ = sjson.SetBytes(out, "reasoning.effort", effort.String())
	}
	return out
}

func chatContentText(content gjson.Result) string {
	if content.Type == gjson.String {
		return content.String()
	}
	var parts []string
	content.ForEach(func(_, part gjson.Result) bool {
		if text := part.Get("text"); text.Exists() {
			parts = append(parts, text.String())
		}
		return true
	})
	return strings.Join(parts, "")
}

func responsesContentParts(content gjson.Result, assistant bool) [][]byte {
	textType := "input_text"
	if assistant {
		textType = "output_text"
	}
	if content.Type == gjson.String {
		part := []byte(`{"type":"input_text","text":""}`)
		part, _ = sjson.SetBytes(part, "type", textType)
		part, _ = sjson.SetBytes(part, "text", content.String())
		return [][]byte{part}
	}
	parts := make([][]byte, 0)
	content.ForEach(func(_, item gjson.Result) bool {
		switch item.Get("type").String() {
		case "text", "input_text", "output_text":
			part := []byte(`{"type":"input_text","text":""}`)
			part, _ = sjson.SetBytes(part, "type", textType)
			part, _ = sjson.SetBytes(part, "text", item.Get("text").String())
			parts = append(parts, part)
		case "image_url":
			image := []byte(`{"type":"input_image","image_url":""}`)
			image, _ = sjson.SetBytes(image, "image_url", item.Get("image_url.url").String())
			parts = append(parts, image)
		}
		return true
	})
	return parts
}

func convertChatTools(tools gjson.Result) [][]byte {
	converted := make([][]byte, 0)
	tools.ForEach(func(_, tool gjson.Result) bool {
		if tool.Get("type").String() != "function" {
			return true
		}
		function := tool.Get("function")
		item := []byte(`{"type":"function","name":"","description":"","parameters":{}}`)
		item, _ = sjson.SetBytes(item, "name", function.Get("name").String())
		if description := function.Get("description"); description.Exists() {
			item, _ = sjson.SetBytes(item, "description", description.String())
		}
		if parameters := function.Get("parameters"); parameters.Exists() {
			item, _ = sjson.SetRawBytes(item, "parameters", []byte(parameters.Raw))
		}
		converted = append(converted, item)
		return true
	})
	return converted
}

func convertChatResponseFormat(value gjson.Result) []byte {
	if value.Get("type").String() == "json_schema" {
		format := []byte(`{"type":"json_schema","name":"","schema":{},"strict":true}`)
		schema := value.Get("json_schema")
		format, _ = sjson.SetBytes(format, "name", schema.Get("name").String())
		if description := schema.Get("description"); description.Exists() {
			format, _ = sjson.SetBytes(format, "description", description.String())
		}
		if rawSchema := schema.Get("schema"); rawSchema.Exists() {
			format, _ = sjson.SetRawBytes(format, "schema", []byte(rawSchema.Raw))
		}
		if strict := schema.Get("strict"); strict.Exists() {
			format, _ = sjson.SetBytes(format, "strict", strict.Bool())
		}
		return format
	}
	return []byte(`{"type":"text"}`)
}

func rawArray(items [][]byte) []byte {
	var out bytes.Buffer
	out.WriteByte('[')
	for i, item := range items {
		if i > 0 {
			out.WriteByte(',')
		}
		out.Write(item)
	}
	out.WriteByte(']')
	return out.Bytes()
}

// ConvertOpenAIResponsesResponseToOpenAI converts one Responses SSE event or
// completed response to Chat Completions using the existing Responses state machine.
func ConvertOpenAIResponsesResponseToOpenAI(ctx context.Context, model string, originalRequest, request, raw []byte, param *any) [][]byte {
	return codexchat.ConvertCodexResponseToOpenAI(ctx, model, originalRequest, request, ensureResponsesStreamEvent(raw), param)
}

// ConvertOpenAIResponsesResponseToOpenAINonStream converts a completed Responses
// object to one Chat Completions response.
func ConvertOpenAIResponsesResponseToOpenAINonStream(ctx context.Context, model string, originalRequest, request, raw []byte, param *any) []byte {
	return codexchat.ConvertCodexResponseToOpenAINonStream(ctx, model, originalRequest, request, ensureResponsesEvent(raw), param)
}

// ConvertOpenAIResponsesResponseToClaude converts one Responses SSE event to Claude Messages SSE.
func ConvertOpenAIResponsesResponseToClaude(ctx context.Context, model string, originalRequest, request, raw []byte, param *any) [][]byte {
	return codexclaude.ConvertCodexResponseToClaude(ctx, model, originalRequest, request, ensureResponsesStreamEvent(raw), param)
}

// ConvertOpenAIResponsesResponseToClaudeNonStream converts a completed Responses
// object to one Claude Messages response.
func ConvertOpenAIResponsesResponseToClaudeNonStream(ctx context.Context, model string, originalRequest, request, raw []byte, param *any) []byte {
	return codexclaude.ConvertCodexResponseToClaudeNonStream(ctx, model, originalRequest, request, ensureResponsesEvent(raw), param)
}

// ConvertClaudeRequestToOpenAIResponses composes Claude -> Chat -> Responses request conversion.
func ConvertClaudeRequestToOpenAIResponses(model string, raw []byte, stream bool) []byte {
	chat := openaiclaude.ConvertClaudeRequestToOpenAI(model, raw, stream)
	return ConvertOpenAIChatCompletionsRequestToOpenAIResponses(model, chat, stream)
}

func ensureResponsesStreamEvent(raw []byte) []byte {
	line := bytes.TrimSpace(raw)
	if bytes.HasPrefix(line, []byte("data:")) {
		return line
	}
	return append([]byte("data: "), line...)
}

func ensureResponsesEvent(raw []byte) []byte {
	line := bytes.TrimSpace(raw)
	if bytes.HasPrefix(line, []byte("data:")) {
		line = bytes.TrimSpace(line[len("data:"):])
	}
	root := gjson.ParseBytes(line)
	if root.Get("type").Exists() {
		return line
	}
	wrapped := []byte(`{"type":"response.completed","response":{}}`)
	wrapped, _ = sjson.SetRawBytes(wrapped, "response", line)
	return wrapped
}
