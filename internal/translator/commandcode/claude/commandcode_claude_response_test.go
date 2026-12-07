package claude

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
)

func collectTypes(frames [][]byte) []string {
	var types []string
	for _, f := range frames {
		for _, line := range bytes.Split(f, []byte("\n")) {
			line = bytes.TrimSpace(line)
			if !bytes.HasPrefix(line, []byte("data:")) {
				continue
			}
			payload := bytes.TrimSpace(line[5:])
			if typ := ojson.GetBytesNoCopy(payload, "type").String(); typ != "" {
				types = append(types, typ)
			}
		}
	}
	return types
}

func TestConvertCommandCodeResponseToClaude_TextThenFinish(t *testing.T) {
	var param any
	ctx := context.Background()
	start := ConvertCommandCodeResponseToClaude(ctx, "m", nil, nil, []byte(`{"type":"text-delta","text":"Hi"}`), &param)
	end := ConvertCommandCodeResponseToClaude(ctx, "m", nil, nil, []byte(`{"type":"finish","finishReason":"stop","totalUsage":{"promptTokens":4,"completionTokens":7}}`), &param)
	types := append(collectTypes(start), collectTypes(end)...)
	want := []string{"message_start", "content_block_start", "content_block_delta", "content_block_stop", "message_delta", "message_stop"}
	if strings.Join(types, ",") != strings.Join(want, ",") {
		t.Fatalf("types=%v want=%v", types, want)
	}
	joined := string(bytes.Join(append(start, end...), nil))
	if !strings.Contains(joined, `"text":"Hi"`) && !strings.Contains(joined, `"text": "Hi"`) {
		t.Fatalf("missing text delta: %s", joined)
	}
	if !strings.Contains(joined, `"stop_reason":"end_turn"`) && !strings.Contains(joined, `"stop_reason": "end_turn"`) {
		t.Fatalf("stop_reason: %s", joined)
	}
	if !strings.Contains(joined, `"input_tokens":4`) || !strings.Contains(joined, `"output_tokens":7`) {
		t.Fatalf("usage missing: %s", joined)
	}
}

func TestConvertCommandCodeResponseToClaude_ThinkingTextToolUseAndStopReasons(t *testing.T) {
	var param any
	ctx := context.Background()
	var frames [][]byte
	for _, line := range []string{
		`{"type":"reasoning-delta","text":"think"}`,
		`{"type":"text-delta","text":"hi"}`,
		`{"type":"tool-call","name":"ping","input":{"x":1}}`,
		`{"type":"finish","finishReason":"tool-use","totalUsage":{"promptTokens":10,"completionTokens":5}}`,
	} {
		frames = append(frames, ConvertCommandCodeResponseToClaude(ctx, "m", nil, nil, []byte(line), &param)...)
	}
	types := collectTypes(frames)
	joinedTypes := strings.Join(types, ",")
	if !strings.HasPrefix(joinedTypes, "message_start,") {
		t.Fatalf("must start with message_start: %v", types)
	}
	if !strings.HasSuffix(joinedTypes, ",message_delta,message_stop") {
		t.Fatalf("must end with message_delta,message_stop: %v", types)
	}
	raw := string(bytes.Join(frames, nil))
	if !strings.Contains(raw, `"thinking":"think"`) {
		t.Fatalf("missing thinking delta: %s", raw)
	}
	if !strings.Contains(raw, `"text":"hi"`) {
		t.Fatalf("missing text delta: %s", raw)
	}
	// tool-call without toolCallId backfills id and maps name -> tool_use.name
	if !strings.Contains(raw, `"id":"call_2"`) {
		t.Fatalf("expected backfilled toolCallId call_2: %s", raw)
	}
	if !strings.Contains(raw, `"name":"ping"`) {
		t.Fatalf("expected toolName ping from name field: %s", raw)
	}
	if !strings.Contains(raw, `"stop_reason":"tool_use"`) {
		t.Fatalf("expected stop_reason tool_use: %s", raw)
	}
}

func TestConvertCommandCodeResponseToClaude_MaxTokensStopReason(t *testing.T) {
	var param any
	ctx := context.Background()
	_ = ConvertCommandCodeResponseToClaude(ctx, "m", nil, nil, []byte(`{"type":"text-delta","text":"cut"}`), &param)
	end := ConvertCommandCodeResponseToClaude(ctx, "m", nil, nil, []byte(`{"type":"finish","finishReason":"max_tokens"}`), &param)
	raw := string(bytes.Join(end, nil))
	if !strings.Contains(raw, `"stop_reason":"max_tokens"`) {
		t.Fatalf("expected stop_reason max_tokens: %s", raw)
	}
}

func TestConvertCommandCodeResponseToClaude_ToolInput(t *testing.T) {
	var param any
	ctx := context.Background()
	frames := [][]byte{}
	for _, line := range []string{
		`{"type":"tool-input-start","id":"c1","toolName":"ping"}`,
		`{"type":"tool-input-delta","id":"c1","delta":"{\"x\":1}"}`,
		`{"type":"finish","finishReason":"tool-use"}`,
	} {
		frames = append(frames, ConvertCommandCodeResponseToClaude(ctx, "m", nil, nil, []byte(line), &param)...)
	}
	raw := string(bytes.Join(frames, nil))
	if !strings.Contains(raw, `"type":"tool_use"`) && !strings.Contains(raw, `"type": "tool_use"`) {
		t.Fatalf("missing tool_use: %s", raw)
	}
	if !strings.Contains(raw, `"stop_reason":"tool_use"`) && !strings.Contains(raw, `"stop_reason": "tool_use"`) {
		t.Fatalf("stop_reason: %s", raw)
	}
}

func TestConvertCommandCodeResponseToClaude_SkipsBadLine(t *testing.T) {
	var param any
	got := ConvertCommandCodeResponseToClaude(context.Background(), "m", nil, nil, []byte(`not-json`), &param)
	if len(got) != 0 {
		t.Fatalf("bad line must skip, got %q", got)
	}
}

func TestConvertCommandCodeResponseToClaudeNonStream_StopsAtFinish(t *testing.T) {
	body := []byte("{\"type\":\"text-delta\",\"text\":\"before\"}\n" +
		"{\"type\":\"finish\",\"finishReason\":\"stop\"}\n" +
		"{\"type\":\"text-delta\",\"text\":\"after\"}\n")
	out := ConvertCommandCodeResponseToClaudeNonStream(context.Background(), "m", nil, nil, body, nil)
	if got := ojson.GetBytesNoCopy(out, "content.0.text").String(); got != "before" {
		t.Fatalf("text=%q want only pre-finish text", got)
	}
}

func TestConvertCommandCodeResponseToClaudeNonStream_StopsAtError(t *testing.T) {
	body := []byte("{\"type\":\"text-delta\",\"text\":\"before\"}\n" +
		"{\"type\":\"error\",\"error\":{\"message\":\"failed\"}}\n" +
		"{\"type\":\"text-delta\",\"text\":\"after\"}\n")
	out := ConvertCommandCodeResponseToClaudeNonStream(context.Background(), "m", nil, nil, body, nil)
	if got := ojson.GetBytesNoCopy(out, "content.#").Int(); got != 1 {
		t.Fatalf("content blocks=%d want 1", got)
	}
	if got := ojson.GetBytesNoCopy(out, "content.0.text").String(); got != "before" {
		t.Fatalf("text=%q want only pre-error text", got)
	}
}

func TestConvertCommandCodeResponseToClaudeNonStream_ToolDefaultsStopReason(t *testing.T) {
	body := []byte("{\"type\":\"tool-call\",\"id\":\"call-1\",\"name\":\"ping\",\"input\":{}}\n")
	out := ConvertCommandCodeResponseToClaudeNonStream(context.Background(), "m", nil, nil, body, nil)
	if got := ojson.GetBytesNoCopy(out, "stop_reason").String(); got != "tool_use" {
		t.Fatalf("stop_reason=%q want tool_use", got)
	}
}

func TestConvertCommandCodeResponseToClaudeNonStream_TextAndUsage(t *testing.T) {
	body := []byte("{\"type\":\"text-delta\",\"text\":\"Hi\"}\n{\"type\":\"finish\",\"finishReason\":\"stop\",\"totalUsage\":{\"promptTokens\":3,\"completionTokens\":2}}\n")
	out := ConvertCommandCodeResponseToClaudeNonStream(context.Background(), "m", nil, nil, body, nil)
	if ojson.GetBytesNoCopy(out, "type").String() != "message" {
		t.Fatalf("type=%s out=%s", ojson.GetBytesNoCopy(out, "type").String(), out)
	}
	if ojson.GetBytesNoCopy(out, "role").String() != "assistant" {
		t.Fatal("role")
	}
	if ojson.GetBytesNoCopy(out, "content.0.type").String() != "text" || ojson.GetBytesNoCopy(out, "content.0.text").String() != "Hi" {
		t.Fatalf("content=%s", ojson.GetBytesNoCopy(out, "content").Raw)
	}
	if ojson.GetBytesNoCopy(out, "stop_reason").String() != "end_turn" {
		t.Fatalf("stop_reason=%s", ojson.GetBytesNoCopy(out, "stop_reason").Raw)
	}
	if ojson.GetBytesNoCopy(out, "usage.input_tokens").Int() != 3 || ojson.GetBytesNoCopy(out, "usage.output_tokens").Int() != 2 {
		t.Fatalf("usage=%s", ojson.GetBytesNoCopy(out, "usage").Raw)
	}
}
