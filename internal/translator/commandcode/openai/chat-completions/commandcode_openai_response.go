// Package chat_completions translates CommandCode NDJSON stream events to OpenAI chat.completion format.
package chat_completions

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
)

// commandCodeStreamState holds streaming conversion state across NDJSON lines.
type commandCodeStreamState struct {
	ResponseID    string
	Created       int64
	Model         string
	ChunkIndex    int
	ToolIndex     int
	ToolIndexByID map[string]int
	FinishReason  string
	PromptTokens  int64
	CompletionTok int64
	CachedTokens  int64
	HasUsage      bool
}

func ensureStreamState(param *any, model string) *commandCodeStreamState {
	if param == nil {
		return newStreamState(model)
	}
	if *param == nil {
		s := newStreamState(model)
		*param = s
		return s
	}
	if s, ok := (*param).(*commandCodeStreamState); ok {
		return s
	}
	s := newStreamState(model)
	*param = s
	return s
}

func newStreamState(model string) *commandCodeStreamState {
	m := model
	if m == "" {
		m = "commandcode"
	}
	return &commandCodeStreamState{
		ResponseID:    fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano()),
		Created:       time.Now().Unix(),
		Model:         m,
		ToolIndexByID: make(map[string]int),
	}
}

func makeOpenAIChunkDoc(state *commandCodeStreamState, deltaDoc *ojson.Doc, finishReason *string) *ojson.Doc {
	doc := ojson.NewDoc([]byte(`{"id":"","object":"chat.completion.chunk","created":0,"model":"","choices":[{"index":0,"delta":{},"finish_reason":null}]}`))
	_ = doc.Set("id", state.ResponseID)
	_ = doc.Set("created", state.Created)
	_ = doc.Set("model", state.Model)
	if deltaDoc != nil {
		_ = doc.SetRawBytes("choices.0.delta", deltaDoc.Bytes())
	}
	if finishReason != nil {
		_ = doc.Set("choices.0.finish_reason", *finishReason)
	}
	return doc
}

func mapFinishReason(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "tool-calls", "tool_calls", "tool-use", "tool_use":
		return "tool_calls"
	case "length", "max_tokens", "max-tokens":
		return "length"
	case "content_filter", "content-filter":
		return "content_filter"
	case "stop", "end_turn", "end-turn", "":
		return "stop"
	default:
		return "stop"
	}
}

func applyUsageDoc(doc *ojson.Doc, prompt, completion, cached int64) {
	_ = doc.Set("usage.prompt_tokens", prompt)
	_ = doc.Set("usage.completion_tokens", completion)
	_ = doc.Set("usage.total_tokens", prompt+completion)
	if cached > 0 {
		_ = doc.Set("usage.prompt_tokens_details.cached_tokens", cached)
	}
}

// CommandCodeUsageCounts holds normalized token counts extracted from a
// CommandCode usage or totalUsage JSON object.
type CommandCodeUsageCounts struct {
	Input      int64
	Output     int64
	CacheRead  int64
	CacheWrite int64
}

// ParseCommandCodeUsageCounts extracts input, output, and cache token counts
// from a CommandCode usage or totalUsage JSON object.
func ParseCommandCodeUsageCounts(usage ojson.Result) CommandCodeUsageCounts {
	counts := CommandCodeUsageCounts{
		Input:  firstJSONInt(usage, "promptTokens", "prompt_tokens", "inputTokens", "input_tokens"),
		Output: firstJSONInt(usage, "completionTokens", "completion_tokens", "outputTokens", "output_tokens"),
	}
	if details := usage.Get("inputTokenDetails"); details.Exists() {
		counts.CacheRead = firstJSONInt(details, "cacheReadTokens", "cache_read_tokens", "cachedTokens", "cached_tokens")
		counts.CacheWrite = firstJSONInt(details, "cacheWriteTokens", "cache_write_tokens", "cacheCreationTokens", "cache_creation_tokens")
	}
	return counts
}

func firstJSONInt(node ojson.Result, keys ...string) int64 {
	for _, k := range keys {
		if v := node.Get(k); v.Exists() {
			return v.Int()
		}
	}
	return 0
}

func mergeUsageFromEvent(state *commandCodeStreamState, usage ojson.Result) {
	if !usage.Exists() {
		return
	}
	state.HasUsage = true
	counts := ParseCommandCodeUsageCounts(usage)
	state.PromptTokens = counts.Input
	state.CompletionTok = counts.Output
	state.CachedTokens = counts.CacheRead
}

// ConvertCommandCodeResponseToOpenAI converts one CommandCode NDJSON event line into
// zero or more OpenAI chat.completion.chunk JSON payloads (no data: prefix).
func ConvertCommandCodeResponseToOpenAI(_ context.Context, modelName string, _, _, rawJSON []byte, param *any) [][]byte {
	line := bytes.TrimSpace(rawJSON)
	if len(line) == 0 {
		return nil
	}
	if bytes.HasPrefix(line, []byte("data:")) {
		line = bytes.TrimSpace(line[5:])
	}
	if len(line) == 0 || bytes.Equal(line, []byte("[DONE]")) {
		return nil
	}

	// Pass-through already-OpenAI chunks.
	if ojson.GetBytesNoCopy(line, "object").String() == "chat.completion.chunk" {
		return [][]byte{line}
	}

	root := util.ParseGJSONBytesNoCopy(line)
	if !root.IsObject() {
		return nil
	}
	eventType := root.Get("type").String()
	if eventType == "" {
		return nil
	}

	state := ensureStreamState(param, modelName)
	if m := root.Get("model"); m.Exists() && m.String() != "" && state.ChunkIndex == 0 && state.Model == "commandcode" {
		state.Model = m.String()
	}
	if modelName != "" {
		state.Model = modelName
	}

	switch eventType {
	case "text-delta":
		text := root.Get("text").String()
		if text == "" {
			text = root.Get("delta").String()
		}
		if text == "" {
			return nil
		}
		deltaDoc := ojson.NewDoc([]byte(`{}`))
		if state.ChunkIndex == 0 {
			_ = deltaDoc.Set("role", "assistant")
		}
		_ = deltaDoc.Set("content", text)
		state.ChunkIndex++
		return [][]byte{makeOpenAIChunkDoc(state, deltaDoc, nil).Bytes()}

	case "reasoning-delta":
		text := root.Get("text").String()
		if text == "" {
			return nil
		}
		deltaDoc := ojson.NewDoc([]byte(`{}`))
		if state.ChunkIndex == 0 {
			_ = deltaDoc.Set("role", "assistant")
		}
		_ = deltaDoc.Set("reasoning_content", text)
		state.ChunkIndex++
		return [][]byte{makeOpenAIChunkDoc(state, deltaDoc, nil).Bytes()}

	case "tool-input-start":
		id := root.Get("id").String()
		if id == "" {
			id = root.Get("toolCallId").String()
		}
		if id == "" {
			id = fmt.Sprintf("call_%d", state.ToolIndex)
		}
		idx, ok := state.ToolIndexByID[id]
		if !ok {
			idx = state.ToolIndex
			state.ToolIndex++
			state.ToolIndexByID[id] = idx
		}
		deltaDoc := ojson.NewDoc([]byte(`{}`))
		if state.ChunkIndex == 0 {
			_ = deltaDoc.Set("role", "assistant")
		}
		_ = deltaDoc.Set("tool_calls.0.index", idx)
		_ = deltaDoc.Set("tool_calls.0.id", id)
		_ = deltaDoc.Set("tool_calls.0.type", "function")
		_ = deltaDoc.Set("tool_calls.0.function.name", root.Get("toolName").String())
		_ = deltaDoc.Set("tool_calls.0.function.arguments", "")
		state.ChunkIndex++
		return [][]byte{makeOpenAIChunkDoc(state, deltaDoc, nil).Bytes()}

	case "tool-input-delta":
		id := root.Get("id").String()
		if id == "" {
			id = root.Get("toolCallId").String()
		}
		idx, ok := state.ToolIndexByID[id]
		if !ok {
			return nil
		}
		args := root.Get("delta").String()
		if args == "" {
			args = root.Get("inputTextDelta").String()
		}
		deltaDoc := ojson.NewDoc([]byte(`{}`))
		_ = deltaDoc.Set("tool_calls.0.index", idx)
		_ = deltaDoc.Set("tool_calls.0.function.arguments", args)
		return [][]byte{makeOpenAIChunkDoc(state, deltaDoc, nil).Bytes()}

	case "tool-call":
		id := root.Get("toolCallId").String()
		if id == "" {
			id = root.Get("id").String()
		}
		if id == "" {
			id = fmt.Sprintf("call_%d", state.ToolIndex)
		}
		if _, seen := state.ToolIndexByID[id]; seen {
			// Already streamed via tool-input-*; skip consolidated event.
			return nil
		}
		idx := state.ToolIndex
		state.ToolIndex++
		state.ToolIndexByID[id] = idx
		argsStr := ""
		if in := root.Get("input"); in.Exists() {
			if in.Type == ojson.String {
				argsStr = in.String()
			} else {
				argsStr = in.Raw
			}
		}
		if argsStr == "" {
			argsStr = "{}"
		}
		deltaDoc := ojson.NewDoc([]byte(`{}`))
		if state.ChunkIndex == 0 {
			_ = deltaDoc.Set("role", "assistant")
		}
		_ = deltaDoc.Set("tool_calls.0.index", idx)
		_ = deltaDoc.Set("tool_calls.0.id", id)
		_ = deltaDoc.Set("tool_calls.0.type", "function")
		_ = deltaDoc.Set("tool_calls.0.function.name", root.Get("toolName").String())
		_ = deltaDoc.Set("tool_calls.0.function.arguments", argsStr)
		state.ChunkIndex++
		return [][]byte{makeOpenAIChunkDoc(state, deltaDoc, nil).Bytes()}

	case "finish-step":
		if fr := root.Get("finishReason"); fr.Exists() {
			state.FinishReason = mapFinishReason(fr.String())
		}
		mergeUsageFromEvent(state, root.Get("usage"))
		return nil

	case "finish":
		fr := state.FinishReason
		if fr == "" {
			fr = mapFinishReason(root.Get("finishReason").String())
			if fr == "" {
				fr = "stop"
			}
		}
		totalUsage := root.Get("totalUsage")
		if !totalUsage.Exists() {
			totalUsage = root.Get("usage")
		}
		mergeUsageFromEvent(state, totalUsage)
		if len(state.ToolIndexByID) > 0 && (fr == "" || fr == "stop") {
			fr = "tool_calls"
		}
		chunkDoc := makeOpenAIChunkDoc(state, nil, &fr)
		if state.HasUsage {
			applyUsageDoc(chunkDoc, state.PromptTokens, state.CompletionTok, state.CachedTokens)
		}
		return [][]byte{chunkDoc.Bytes()}

	case "error":
		errVal := root.Get("error")
		if !errVal.Exists() {
			errVal = root.Get("message")
		}
		errStr := errVal.String()
		if errVal.IsObject() || errVal.IsArray() {
			errStr = errVal.Raw
		}
		if errStr == "" {
			errStr = "unknown"
		}
		deltaDoc := ojson.NewDoc([]byte(`{}`))
		if state.ChunkIndex == 0 {
			_ = deltaDoc.Set("role", "assistant")
		}
		_ = deltaDoc.Set("content", "\n\n[CommandCode error: "+errStr+"]")
		state.ChunkIndex++
		fr := "stop"
		return [][]byte{
			makeOpenAIChunkDoc(state, deltaDoc, nil).Bytes(),
			makeOpenAIChunkDoc(state, nil, &fr).Bytes(),
		}

	default:
		// start, start-step, reasoning-start/end, text-start/end, metadata, etc.
		return nil
	}
}

// ConvertCommandCodeResponseToOpenAINonStream folds a full NDJSON body into one
// OpenAI chat.completion JSON object.
func ConvertCommandCodeResponseToOpenAINonStream(ctx context.Context, modelName string, originalRequestRawJSON, requestRawJSON, rawJSON []byte, _ *any) []byte {
	var param any
	var contentParts []string
	var reasoningParts []string
	type toolAcc struct {
		ID, Name, Args string
	}
	toolsByIdx := map[int]*toolAcc{}
	var finishReason string
	var promptTok, completionTok int64
	hasUsage := false
	responseID := ""
	created := int64(0)
	model := modelName

	lines := bytes.Split(rawJSON, []byte("\n"))
	for _, line := range lines {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		chunks := ConvertCommandCodeResponseToOpenAI(ctx, modelName, originalRequestRawJSON, requestRawJSON, line, &param)
		if st, ok := param.(*commandCodeStreamState); ok && st != nil {
			if responseID == "" {
				responseID = st.ResponseID
				created = st.Created
				model = st.Model
			}
			if st.FinishReason != "" {
				finishReason = st.FinishReason
			}
			if st.HasUsage {
				hasUsage = true
				promptTok = st.PromptTokens
				completionTok = st.CompletionTok
			}
		}
		for _, ch := range chunks {
			root := util.ParseGJSONBytesNoCopy(ch)
			if fr := root.Get("choices.0.finish_reason"); fr.Exists() && fr.Type != ojson.Null {
				finishReason = fr.String()
			}
			if u := root.Get("usage"); u.Exists() {
				hasUsage = true
				promptTok = u.Get("prompt_tokens").Int()
				completionTok = u.Get("completion_tokens").Int()
			}
			delta := root.Get("choices.0.delta")
			if c := delta.Get("content"); c.Exists() && c.String() != "" {
				contentParts = append(contentParts, c.String())
			}
			if r := delta.Get("reasoning_content"); r.Exists() && r.String() != "" {
				reasoningParts = append(reasoningParts, r.String())
			}
			if tcs := delta.Get("tool_calls"); tcs.IsArray() {
				tcs.ForEach(func(_, tc ojson.Result) bool {
					idx := int(tc.Get("index").Int())
					acc, ok := toolsByIdx[idx]
					if !ok {
						acc = &toolAcc{}
						toolsByIdx[idx] = acc
					}
					if id := tc.Get("id").String(); id != "" {
						acc.ID = id
					}
					if n := tc.Get("function.name").String(); n != "" {
						acc.Name = n
					}
					if a := tc.Get("function.arguments"); a.Exists() {
						acc.Args += a.String()
					}
					return true
				})
			}
		}
	}

	outDoc := ojson.NewDoc([]byte(`{"id":"","object":"chat.completion","created":0,"model":"","choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"stop"}],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}`))
	if responseID == "" {
		responseID = fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano())
	}
	if created == 0 {
		created = time.Now().Unix()
	}
	if model == "" {
		model = "commandcode"
	}
	_ = outDoc.Set("id", responseID)
	_ = outDoc.Set("created", created)
	_ = outDoc.Set("model", model)
	_ = outDoc.Set("choices.0.message.content", strings.Join(contentParts, ""))
	if len(reasoningParts) > 0 {
		_ = outDoc.Set("choices.0.message.reasoning_content", strings.Join(reasoningParts, ""))
	}
	if len(toolsByIdx) > 0 {
		// Emit in index order.
		maxIdx := -1
		for i := range toolsByIdx {
			if i > maxIdx {
				maxIdx = i
			}
		}
		n := 0
		for i := 0; i <= maxIdx; i++ {
			acc, ok := toolsByIdx[i]
			if !ok {
				continue
			}
			args := acc.Args
			if args == "" {
				args = "{}"
			}
			base := fmt.Sprintf("choices.0.message.tool_calls.%d", n)
			_ = outDoc.Set(base+".id", acc.ID)
			_ = outDoc.Set(base+".type", "function")
			_ = outDoc.Set(base+".function.name", acc.Name)
			_ = outDoc.Set(base+".function.arguments", args)
			n++
		}
		if n > 0 && (finishReason == "" || finishReason == "stop") {
			finishReason = "tool_calls"
		}
	}
	if finishReason == "" {
		finishReason = "stop"
	}
	_ = outDoc.Set("choices.0.finish_reason", finishReason)
	if hasUsage {
		var cachedTok int64
		if st, ok := param.(*commandCodeStreamState); ok && st != nil {
			cachedTok = st.CachedTokens
		}
		applyUsageDoc(outDoc, promptTok, completionTok, cachedTok)
	}
	return outDoc.Bytes()
}
