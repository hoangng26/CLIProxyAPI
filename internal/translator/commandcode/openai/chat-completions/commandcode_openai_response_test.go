package chat_completions

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
)

func TestConvertCommandCodeResponseToOpenAI_TextDeltaAndFinish(t *testing.T) {
	var param any
	ctx := context.Background()
	c1 := ConvertCommandCodeResponseToOpenAI(ctx, "m", nil, nil, []byte(`{"type":"text-delta","text":"Hello"}`), &param)
	if len(c1) == 0 || !bytes.Contains(c1[0], []byte(`"content":"Hello"`)) {
		t.Fatalf("chunk1=%s", c1)
	}
	c2 := ConvertCommandCodeResponseToOpenAI(ctx, "m", nil, nil, []byte(`{"type":"finish","finishReason":"stop","totalUsage":{"promptTokens":1,"completionTokens":2}}`), &param)
	joined := string(bytes.Join(c2, nil))
	if !strings.Contains(joined, `"finish_reason"`) {
		t.Fatalf("finish=%s", joined)
	}
}

func TestConvertCommandCodeResponseToOpenAI_ReasoningAndToolCall(t *testing.T) {
	var param any
	ctx := context.Background()
	c0 := ConvertCommandCodeResponseToOpenAI(ctx, "m", nil, nil, []byte(`{"type":"reasoning-delta","text":"think"}`), &param)
	if len(c0) == 0 || !bytes.Contains(c0[0], []byte(`"reasoning_content":"think"`)) {
		t.Fatalf("reasoning=%s", c0)
	}
	c1 := ConvertCommandCodeResponseToOpenAI(ctx, "m", nil, nil, []byte(`{"type":"tool-input-start","id":"t1","toolName":"ping"}`), &param)
	if len(c1) == 0 || !bytes.Contains(c1[0], []byte(`"tool_calls"`)) {
		t.Fatalf("tool-start=%s", c1)
	}
	c2 := ConvertCommandCodeResponseToOpenAI(ctx, "m", nil, nil, []byte(`{"type":"tool-input-delta","id":"t1","delta":"{}"}`), &param)
	if len(c2) == 0 || !bytes.Contains(c2[0], []byte(`"arguments":"{}"`)) {
		t.Fatalf("tool-delta=%s", c2)
	}
}

func TestConvertCommandCodeResponseToOpenAI_ErrorFrame(t *testing.T) {
	var param any
	ctx := context.Background()
	chunks := ConvertCommandCodeResponseToOpenAI(ctx, "m", nil, nil, []byte(`{"type":"error","error":"rate limited"}`), &param)
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks for error frame, got %d", len(chunks))
	}
	if !strings.Contains(ojson.GetBytesNoCopy(chunks[0], "choices.0.delta.content").String(), "rate limited") {
		t.Fatalf("error content=%s", chunks[0])
	}
	if ojson.GetBytesNoCopy(chunks[1], "choices.0.finish_reason").String() != "stop" {
		t.Fatalf("finish_reason=%s", chunks[1])
	}
}

func TestConvertCommandCodeResponseToOpenAINonStream(t *testing.T) {
	body := []byte(`{"type":"text-delta","text":"Hi"}
{"type":"finish","finishReason":"stop","totalUsage":{"promptTokens":3,"completionTokens":4}}
`)
	out := ConvertCommandCodeResponseToOpenAINonStream(context.Background(), "m", nil, nil, body, nil)
	if ojson.GetBytesNoCopy(out, "object").String() != "chat.completion" {
		t.Fatalf("object=%s", out)
	}
	if ojson.GetBytesNoCopy(out, "choices.0.message.content").String() != "Hi" {
		t.Fatalf("content=%s", ojson.GetBytesNoCopy(out, "choices.0.message.content").String())
	}
	if ojson.GetBytesNoCopy(out, "choices.0.finish_reason").String() != "stop" {
		t.Fatalf("finish=%s", ojson.GetBytesNoCopy(out, "choices.0.finish_reason").String())
	}
	if ojson.GetBytesNoCopy(out, "usage.prompt_tokens").Int() != 3 {
		t.Fatalf("usage=%s", ojson.GetBytesNoCopy(out, "usage").Raw)
	}
}

func TestConvertCommandCodeResponseToOpenAI_StreamToolCallsFinishReasonUpgraded(t *testing.T) {
	var param any
	ctx := context.Background()
	c1 := ConvertCommandCodeResponseToOpenAI(ctx, "m", nil, nil, []byte(`{"type":"tool-input-start","id":"t1","toolName":"foo"}`), &param)
	if len(c1) == 0 || !bytes.Contains(c1[0], []byte(`"tool_calls"`)) {
		t.Fatalf("tool-start=%s", c1)
	}
	c2 := ConvertCommandCodeResponseToOpenAI(ctx, "m", nil, nil, []byte(`{"type":"tool-input-delta","id":"t1","delta":"{}"}`), &param)
	if len(c2) == 0 || !bytes.Contains(c2[0], []byte(`"arguments":"{}"`)) {
		t.Fatalf("tool-delta=%s", c2)
	}
	c3 := ConvertCommandCodeResponseToOpenAI(ctx, "m", nil, nil, []byte(`{"type":"finish","finishReason":"stop"}`), &param)
	joined := string(bytes.Join(c3, nil))
	if !strings.Contains(joined, `"finish_reason":"tool_calls"`) {
		t.Fatalf("expected finish_reason tool_calls, got: %s", joined)
	}
}

func TestConvertCommandCodeResponseToOpenAI_ToolCallSynthesizesEmptyID(t *testing.T) {
	var param any
	ctx := context.Background()
	chunks := ConvertCommandCodeResponseToOpenAI(ctx, "m", nil, nil, []byte(`{"type":"tool-call","toolName":"ping","input":{"x":1}}`), &param)
	if len(chunks) == 0 {
		t.Fatal("expected tool-call chunk")
	}
	id := ojson.GetBytesNoCopy(chunks[0], "choices.0.delta.tool_calls.0.id").String()
	if id == "" || !strings.HasPrefix(id, "call_") {
		t.Fatalf("synthesized id=%q want call_* prefix, chunk=%s", id, chunks[0])
	}
	if ojson.GetBytesNoCopy(chunks[0], "choices.0.delta.tool_calls.0.function.name").String() != "ping" {
		t.Fatalf("name missing: %s", chunks[0])
	}
}
