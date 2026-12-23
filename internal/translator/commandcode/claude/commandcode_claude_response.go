// Package claude translates CommandCode NDJSON stream events to Claude /v1/messages SSE/JSON format.
package claude

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
	ccchat "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/commandcode/openai/chat-completions"
	translatorcommon "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/common"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
)

type claudeStreamState struct {
	MessageID         string
	Model             string
	MessageStarted    bool
	MessageStopped    bool
	OpenBlock         string // "", "thinking", "text", "tool_use"
	OpenIndex         int
	NextIndex         int
	SawToolUse        bool
	ToolIndexByID     map[string]int
	InputTokens       int64
	OutputTokens      int64
	CacheReadTokens   int64
	CacheWriteTokens  int64
	HasUsage          bool
	PendingStopReason string
}

func newClaudeStreamState(model string) *claudeStreamState {
	if model == "" {
		model = "commandcode"
	}
	return &claudeStreamState{
		MessageID:     fmt.Sprintf("msg_%d", time.Now().UnixNano()),
		Model:         model,
		ToolIndexByID: make(map[string]int),
	}
}

func ensureClaudeStreamState(param *any, model string) *claudeStreamState {
	if param == nil {
		return newClaudeStreamState(model)
	}
	if *param == nil {
		s := newClaudeStreamState(model)
		*param = s
		return s
	}
	if s, ok := (*param).(*claudeStreamState); ok {
		return s
	}
	s := newClaudeStreamState(model)
	*param = s
	return s
}

func isRecognizedCommandCodeEvent(eventType string) bool {
	switch eventType {
	case "text-delta", "reasoning-delta", "tool-input-start", "tool-input-delta", "tool-call", "finish-step", "finish", "error":
		return true
	default:
		return false
	}
}

func mapClaudeStopReason(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "tool-use", "tool_use", "tool_calls", "tool-calls":
		return "tool_use"
	case "length", "max_tokens", "max-tokens":
		return "max_tokens"
	default:
		return "end_turn"
	}
}

func mergeClaudeUsage(state *claudeStreamState, usage ojson.Result) {
	if !usage.Exists() {
		return
	}
	state.HasUsage = true
	counts := ccchat.ParseCommandCodeUsageCounts(usage)
	state.InputTokens = counts.Input
	state.OutputTokens = counts.Output
	state.CacheReadTokens = counts.CacheRead
	state.CacheWriteTokens = counts.CacheWrite
}

func toolCallID(root ojson.Result) string {
	return firstNonEmpty(root.Get("id").String(), root.Get("toolCallId").String())
}

func commandCodeErrorMessage(root ojson.Result) string {
	errVal := root.Get("error")
	if !errVal.Exists() {
		errVal = root.Get("message")
	}
	errStr := errVal.String()
	if errVal.IsObject() || errVal.IsArray() {
		errStr = errVal.Raw
	}
	if errStr == "" {
		return "unknown"
	}
	return errStr
}

func toolCallInputJSON(root ojson.Result) string {
	in := root.Get("input")
	if !in.Exists() {
		return "{}"
	}
	if in.Type == ojson.String {
		if s := in.String(); s != "" {
			return s
		}
		return "{}"
	}
	if in.Raw != "" {
		return in.Raw
	}
	return "{}"
}

func emitSSE(event string, payload []byte) []byte {
	return translatorcommon.AppendSSEEventBytes(nil, event, payload, 2)
}

func emitMessageStart(state *claudeStreamState) [][]byte {
	if state.MessageStarted {
		return nil
	}
	doc := ojson.NewDoc([]byte(`{"type":"message_start","message":{"id":"","type":"message","role":"assistant","content":[],"model":"","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":0,"output_tokens":0}}}`))
	_ = doc.Set("message.id", state.MessageID)
	_ = doc.Set("message.model", state.Model)
	state.MessageStarted = true
	return [][]byte{emitSSE("message_start", doc.Bytes())}
}

func stopOpenBlock(state *claudeStreamState) [][]byte {
	if state.OpenBlock == "" {
		return nil
	}
	doc := ojson.NewDoc([]byte(`{"type":"content_block_stop","index":0}`))
	_ = doc.Set("index", state.OpenIndex)
	state.OpenBlock = ""
	return [][]byte{emitSSE("content_block_stop", doc.Bytes())}
}

func startContentBlock(state *claudeStreamState, kind string, block []byte) [][]byte {
	out := stopOpenBlock(state)
	idx := state.NextIndex
	state.NextIndex++
	state.OpenBlock = kind
	state.OpenIndex = idx
	doc := ojson.NewDoc([]byte(`{"type":"content_block_start","index":0,"content_block":{}}`))
	_ = doc.Set("index", idx)
	_ = doc.SetRawBytes("content_block", block)
	return append(out, emitSSE("content_block_start", doc.Bytes()))
}

func ensureOpenBlock(state *claudeStreamState, kind string) [][]byte {
	if state.OpenBlock == kind {
		return nil
	}
	var block []byte
	switch kind {
	case "thinking":
		block = []byte(`{"type":"thinking","thinking":""}`)
	default:
		block = []byte(`{"type":"text","text":""}`)
	}
	return startContentBlock(state, kind, block)
}

func emitContentDelta(state *claudeStreamState, deltaType, field, value string) [][]byte {
	if value == "" {
		return nil
	}
	doc := ojson.NewDoc([]byte(`{"type":"content_block_delta","index":0,"delta":{"type":""}}`))
	_ = doc.Set("index", state.OpenIndex)
	_ = doc.Set("delta.type", deltaType)
	_ = doc.Set("delta."+field, value)
	return [][]byte{emitSSE("content_block_delta", doc.Bytes())}
}

func startToolUse(state *claudeStreamState, id, name string) [][]byte {
	blockDoc := ojson.NewDoc([]byte(`{"type":"tool_use","id":"","name":"","input":{}}`))
	_ = blockDoc.Set("id", id)
	_ = blockDoc.Set("name", name)
	out := startContentBlock(state, "tool_use", blockDoc.Bytes())
	state.ToolIndexByID[id] = state.OpenIndex
	state.SawToolUse = true
	return out
}

func emitInputJSONDelta(index int, partial string) [][]byte {
	doc := ojson.NewDoc([]byte(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":""}}`))
	_ = doc.Set("index", index)
	_ = doc.Set("delta.partial_json", partial)
	return [][]byte{emitSSE("content_block_delta", doc.Bytes())}
}

func emitMessageDeltaAndStop(state *claudeStreamState) [][]byte {
	if state.MessageStopped {
		return nil
	}
	reason := state.PendingStopReason
	if reason == "" {
		reason = "end_turn"
	}
	doc := ojson.NewDoc([]byte(`{"type":"message_delta","delta":{"stop_reason":"","stop_sequence":null},"usage":{"input_tokens":0,"output_tokens":0}}`))
	_ = doc.Set("delta.stop_reason", reason)
	_ = doc.Set("usage.input_tokens", state.InputTokens)
	_ = doc.Set("usage.output_tokens", state.OutputTokens)
	if state.CacheReadTokens > 0 {
		_ = doc.Set("usage.cache_read_input_tokens", state.CacheReadTokens)
	}
	if state.CacheWriteTokens > 0 {
		_ = doc.Set("usage.cache_creation_input_tokens", state.CacheWriteTokens)
	}
	state.MessageStopped = true
	return [][]byte{
		emitSSE("message_delta", doc.Bytes()),
		emitSSE("message_stop", []byte(`{"type":"message_stop"}`)),
	}
}

func finishClaudeStream(state *claudeStreamState) [][]byte {
	out := stopOpenBlock(state)
	return append(out, emitMessageDeltaAndStop(state)...)
}

// ConvertCommandCodeResponseToClaude converts one CommandCode NDJSON event line
// into zero or more Claude SSE frames.
func ConvertCommandCodeResponseToClaude(_ context.Context, modelName string, _, _, rawJSON []byte, param *any) [][]byte {
	line := bytes.TrimSpace(rawJSON)
	if len(line) == 0 {
		return nil
	}
	if bytes.HasPrefix(line, []byte("data:")) {
		line = bytes.TrimSpace(line[5:])
	}
	if len(line) == 0 {
		return nil
	}

	root := util.ParseGJSONBytesNoCopy(line)
	if !root.IsObject() {
		return nil
	}
	eventType := root.Get("type").String()
	if eventType == "" || !isRecognizedCommandCodeEvent(eventType) {
		return nil
	}

	if param != nil {
		if s, ok := (*param).(*claudeStreamState); ok && s != nil && s.MessageStopped {
			return nil
		}
	}

	state := ensureClaudeStreamState(param, modelName)
	if modelName != "" {
		state.Model = modelName
	}

	out := emitMessageStart(state)

	switch eventType {
	case "reasoning-delta":
		text := firstNonEmpty(root.Get("text").String(), root.Get("delta").String())
		out = append(out, ensureOpenBlock(state, "thinking")...)
		out = append(out, emitContentDelta(state, "thinking_delta", "thinking", text)...)

	case "text-delta":
		text := firstNonEmpty(root.Get("text").String(), root.Get("delta").String())
		out = append(out, ensureOpenBlock(state, "text")...)
		out = append(out, emitContentDelta(state, "text_delta", "text", text)...)

	case "tool-input-start":
		id := toolCallID(root)
		if id == "" {
			id = fmt.Sprintf("call_%d", state.NextIndex)
		}
		if _, seen := state.ToolIndexByID[id]; seen {
			return out
		}
		name := firstNonEmpty(root.Get("toolName").String(), root.Get("name").String())
		out = append(out, startToolUse(state, id, name)...)

	case "tool-input-delta":
		id := toolCallID(root)
		idx, ok := state.ToolIndexByID[id]
		if !ok {
			return out
		}
		partial := firstNonEmpty(root.Get("delta").String(), root.Get("inputTextDelta").String())
		if partial == "" {
			return out
		}
		out = append(out, emitInputJSONDelta(idx, partial)...)

	case "tool-call":
		id := firstNonEmpty(root.Get("toolCallId").String(), root.Get("id").String())
		if id == "" {
			id = fmt.Sprintf("call_%d", state.NextIndex)
		}
		if _, seen := state.ToolIndexByID[id]; seen {
			return out
		}
		name := firstNonEmpty(root.Get("toolName").String(), root.Get("name").String())
		out = append(out, startToolUse(state, id, name)...)
		out = append(out, emitInputJSONDelta(state.OpenIndex, toolCallInputJSON(root))...)
		out = append(out, stopOpenBlock(state)...)

	case "finish-step":
		if fr := root.Get("finishReason"); fr.Exists() {
			state.PendingStopReason = mapClaudeStopReason(fr.String())
		}
		mergeClaudeUsage(state, root.Get("usage"))

	case "finish":
		if state.PendingStopReason == "" {
			state.PendingStopReason = mapClaudeStopReason(root.Get("finishReason").String())
		}
		usage := root.Get("totalUsage")
		if !usage.Exists() {
			usage = root.Get("usage")
		}
		mergeClaudeUsage(state, usage)
		if state.SawToolUse && state.PendingStopReason == "end_turn" {
			state.PendingStopReason = "tool_use"
		}
		out = append(out, finishClaudeStream(state)...)

	case "error":
		msg := "\n\n[CommandCode error: " + commandCodeErrorMessage(root) + "]"
		out = append(out, ensureOpenBlock(state, "text")...)
		out = append(out, emitContentDelta(state, "text_delta", "text", msg)...)
		state.PendingStopReason = "end_turn"
		out = append(out, finishClaudeStream(state)...)
	}

	return out
}

// ConvertCommandCodeResponseToClaudeNonStream folds a full CommandCode NDJSON
// body into one Claude message object.
func ConvertCommandCodeResponseToClaudeNonStream(ctx context.Context, modelName string, originalRequestRawJSON, requestRawJSON, rawJSON []byte, _ *any) []byte {
	var param any
	var thinking, text strings.Builder
	type toolAcc struct {
		ID, Name, InputJSON string
	}
	var tools []*toolAcc
	toolsByID := map[string]*toolAcc{}

	for _, line := range bytes.Split(rawJSON, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if bytes.HasPrefix(line, []byte("data:")) {
			line = bytes.TrimSpace(line[5:])
		}
		if len(line) == 0 {
			continue
		}

		nextIdx := 0
		if st, ok := param.(*claudeStreamState); ok && st != nil {
			nextIdx = st.NextIndex
		}

		_ = ConvertCommandCodeResponseToClaude(ctx, modelName, originalRequestRawJSON, requestRawJSON, line, &param)

		root := util.ParseGJSONBytesNoCopy(line)
		if !root.IsObject() {
			continue
		}
		if st, ok := param.(*claudeStreamState); ok && st != nil && st.MessageStopped {
			break
		}
		if root.Get("type").String() == "finish" || root.Get("type").String() == "error" {
			break
		}
		switch root.Get("type").String() {
		case "reasoning-delta":
			thinking.WriteString(firstNonEmpty(root.Get("text").String(), root.Get("delta").String()))
		case "text-delta":
			text.WriteString(firstNonEmpty(root.Get("text").String(), root.Get("delta").String()))
		case "tool-input-start":
			id := toolCallID(root)
			if id == "" {
				id = fmt.Sprintf("call_%d", nextIdx)
			}
			if _, seen := toolsByID[id]; seen {
				continue
			}
			acc := &toolAcc{
				ID:   id,
				Name: firstNonEmpty(root.Get("toolName").String(), root.Get("name").String()),
			}
			toolsByID[id] = acc
			tools = append(tools, acc)
		case "tool-input-delta":
			id := toolCallID(root)
			acc, ok := toolsByID[id]
			if !ok {
				continue
			}
			acc.InputJSON += firstNonEmpty(root.Get("delta").String(), root.Get("inputTextDelta").String())
		case "tool-call":
			id := firstNonEmpty(root.Get("toolCallId").String(), root.Get("id").String())
			if id == "" {
				id = fmt.Sprintf("call_%d", nextIdx)
			}
			if _, seen := toolsByID[id]; seen {
				continue
			}
			acc := &toolAcc{
				ID:        id,
				Name:      firstNonEmpty(root.Get("toolName").String(), root.Get("name").String()),
				InputJSON: toolCallInputJSON(root),
			}
			toolsByID[id] = acc
			tools = append(tools, acc)
		case "error":
			text.WriteString("\n\n[CommandCode error: " + commandCodeErrorMessage(root) + "]")
		}
	}

	outDoc := ojson.NewDoc([]byte(`{"id":"","type":"message","role":"assistant","model":"","content":[],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":0,"output_tokens":0}}`))
	id := ""
	model := modelName
	stop := "end_turn"
	var inTok, outTok, cacheReadTok, cacheWriteTok int64
	if st, ok := param.(*claudeStreamState); ok && st != nil {
		id = st.MessageID
		model = st.Model
		if st.PendingStopReason != "" {
			stop = st.PendingStopReason
		}
		if st.SawToolUse && stop == "end_turn" {
			stop = "tool_use"
		}
		inTok = st.InputTokens
		outTok = st.OutputTokens
		cacheReadTok = st.CacheReadTokens
		cacheWriteTok = st.CacheWriteTokens
	}
	if id == "" {
		id = fmt.Sprintf("msg_%d", time.Now().UnixNano())
	}
	if model == "" {
		model = "commandcode"
	}
	_ = outDoc.Set("id", id)
	_ = outDoc.Set("model", model)
	_ = outDoc.Set("stop_reason", stop)
	_ = outDoc.Set("usage.input_tokens", inTok)
	_ = outDoc.Set("usage.output_tokens", outTok)
	if cacheReadTok > 0 {
		_ = outDoc.Set("usage.cache_read_input_tokens", cacheReadTok)
	}
	if cacheWriteTok > 0 {
		_ = outDoc.Set("usage.cache_creation_input_tokens", cacheWriteTok)
	}

	if thinking.Len() > 0 {
		blockDoc := ojson.NewDoc([]byte(`{"type":"thinking","thinking":""}`))
		_ = blockDoc.Set("thinking", thinking.String())
		_ = outDoc.SetRawBytes("content.-1", blockDoc.Bytes())
	}
	if text.Len() > 0 {
		blockDoc := ojson.NewDoc([]byte(`{"type":"text","text":""}`))
		_ = blockDoc.Set("text", text.String())
		_ = outDoc.SetRawBytes("content.-1", blockDoc.Bytes())
	}
	for _, acc := range tools {
		blockDoc := ojson.NewDoc([]byte(`{"type":"tool_use","id":"","name":"","input":{}}`))
		_ = blockDoc.Set("id", acc.ID)
		_ = blockDoc.Set("name", acc.Name)
		input := []byte("{}")
		if acc.InputJSON != "" && ojson.Valid(acc.InputJSON) {
			parsed := ojson.Parse(acc.InputJSON)
			if parsed.IsObject() {
				input = []byte(parsed.Raw)
			}
		}
		_ = blockDoc.SetRawBytes("input", input)
		_ = outDoc.SetRawBytes("content.-1", blockDoc.Bytes())
	}
	return outDoc.Bytes()
}
