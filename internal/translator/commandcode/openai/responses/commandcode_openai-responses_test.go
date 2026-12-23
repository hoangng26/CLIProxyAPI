package responses

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
)

func TestConvertOpenAIResponsesRequestToCommandCode_BasicEnvelope(t *testing.T) {
	in := []byte(`{
	  "model":"deepseek/deepseek-v4-flash",
	  "instructions":"be brief",
	  "input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}],
	  "stream":true
	}`)
	out, err := ConvertOpenAIResponsesRequestToCommandCode("deepseek/deepseek-v4-flash", in, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if ojson.GetBytesNoCopy(out, "memory").Type != ojson.Null {
		t.Fatalf("memory must be null, got %s", ojson.GetBytesNoCopy(out, "memory").Raw)
	}
	if ojson.GetBytesNoCopy(out, "permissionMode").String() != "standard" {
		t.Fatalf("permissionMode must be standard, got %s", ojson.GetBytesNoCopy(out, "permissionMode").Raw)
	}
	if !ojson.GetBytesNoCopy(out, "config").IsObject() {
		t.Fatalf("config must be object, got %s", ojson.GetBytesNoCopy(out, "config").Raw)
	}
	msgs := ojson.GetBytesNoCopy(out, "params.messages")
	if !msgs.IsArray() || len(msgs.Array()) == 0 {
		t.Fatalf("params.messages missing: %s", out)
	}
	if ojson.GetBytesNoCopy(out, "params.model").String() != "deepseek/deepseek-v4-flash" {
		t.Fatalf("params.model=%s", ojson.GetBytesNoCopy(out, "params.model").Raw)
	}
	if !ojson.GetBytesNoCopy(out, "params.stream").Bool() {
		t.Fatal("params.stream want true")
	}
	if ojson.GetBytesNoCopy(out, "params.system").String() != "be brief" {
		t.Fatalf("params.system=%q out=%s", ojson.GetBytesNoCopy(out, "params.system").String(), out)
	}
}

func TestConvertOpenAIResponsesRequestToCommandCode_ToolRoundTrip(t *testing.T) {
	in := []byte(`{
	  "model":"m",
	  "input":[
	    {"type":"function_call","call_id":"c1","name":"ping","arguments":"{\"x\":1}"},
	    {"type":"function_call_output","call_id":"c1","output":"pong"}
	  ]
	}`)
	out, err := ConvertOpenAIResponsesRequestToCommandCode("m", in, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	msgs := ojson.GetBytesNoCopy(out, "params.messages").Array()
	if len(msgs) < 2 {
		t.Fatalf("want tool round-trip messages, got %s", ojson.GetBytesNoCopy(out, "params.messages").Raw)
	}
	joined := ojson.GetBytesNoCopy(out, "params.messages").Raw
	if !ojson.Valid(joined) {
		t.Fatalf("invalid messages json: %s", joined)
	}
	foundToolish := false
	for _, m := range msgs {
		role := m.Get("role").String()
		if role == "assistant" || role == "tool" {
			foundToolish = true
		}
		m.Get("content").ForEach(func(_, c ojson.Result) bool {
			typ := c.Get("type").String()
			if typ == "tool-call" || typ == "tool-result" {
				foundToolish = true
			}
			return true
		})
	}
	if !foundToolish {
		t.Fatalf("expected tool-ish messages after composition: %s", joined)
	}
}

func TestConvertCommandCodeResponseToOpenAIResponses_TextAndSingleCompleted(t *testing.T) {
	var param any
	ctx := context.Background()
	orig := []byte(`{"model":"m","instructions":"x"}`)

	c1 := ConvertCommandCodeResponseToOpenAIResponses(ctx, "m", orig, orig, []byte(`{"type":"text-delta","text":"Hello"}`), &param)
	if len(c1) == 0 {
		t.Fatal("expected some Responses events for text-delta")
	}
	joined1 := string(bytes.Join(c1, nil))
	if !strings.Contains(joined1, "Hello") && !strings.Contains(joined1, "response.") {
		t.Fatalf("unexpected text events: %s", joined1)
	}

	c2 := ConvertCommandCodeResponseToOpenAIResponses(ctx, "m", orig, orig, []byte(`{"type":"finish","finishReason":"stop","totalUsage":{"promptTokens":1,"completionTokens":2}}`), &param)
	joined2 := string(bytes.Join(c2, nil))
	if !strings.Contains(joined2, "response.completed") && !strings.Contains(joined2, `"status":"completed"`) {
		t.Fatalf("expected completed after finish+[DONE] injection, got: %s", joined2)
	}

	// Trailing lines after finish must not duplicate response.completed.
	c3 := ConvertCommandCodeResponseToOpenAIResponses(ctx, "m", orig, orig, []byte(`{"type":"finish","finishReason":"stop"}`), &param)
	joined3 := string(bytes.Join(c3, nil))
	if strings.Contains(joined3, "response.completed") {
		t.Fatalf("trailing line must not duplicate response.completed: %s", joined3)
	}
}

func TestConvertCommandCodeResponseToOpenAIResponses_ToolCall(t *testing.T) {
	var param any
	ctx := context.Background()
	_ = ConvertCommandCodeResponseToOpenAIResponses(ctx, "m", nil, nil, []byte(`{"type":"tool-input-start","id":"t1","toolName":"ping"}`), &param)
	_ = ConvertCommandCodeResponseToOpenAIResponses(ctx, "m", nil, nil, []byte(`{"type":"tool-input-delta","id":"t1","delta":"{}"}`), &param)
	out := ConvertCommandCodeResponseToOpenAIResponses(ctx, "m", nil, nil, []byte(`{"type":"finish","finishReason":"stop"}`), &param)
	joined := string(bytes.Join(out, nil))
	if !strings.Contains(joined, "function_call") && !strings.Contains(joined, "ping") {
		t.Fatalf("expected function call in Responses stream: %s", joined)
	}
}

func TestConvertCommandCodeResponseToOpenAIResponsesNonStream(t *testing.T) {
	body := []byte(`{"type":"text-delta","text":"Hi"}
{"type":"finish","finishReason":"stop","totalUsage":{"promptTokens":3,"completionTokens":4}}
`)
	out := ConvertCommandCodeResponseToOpenAIResponsesNonStream(context.Background(), "m", nil, nil, body, nil)
	if ojson.GetBytesNoCopy(out, "object").String() != "response" && ojson.GetBytesNoCopy(out, "status").String() != "completed" {
		if ojson.GetBytesNoCopy(out, "status").String() == "" && ojson.GetBytesNoCopy(out, "object").String() == "" {
			t.Fatalf("non-stream out=%s", out)
		}
	}
	if !bytes.Contains(out, []byte("Hi")) {
		t.Fatalf("expected Hi in non-stream Responses: %s", out)
	}
}

func TestConvertCommandCodeResponseToOpenAIResponses_DualStateSurvivesWrongParam(t *testing.T) {
	var param any = "wrong-type"
	ctx := context.Background()
	// Must not panic
	_ = ConvertCommandCodeResponseToOpenAIResponses(ctx, "m", nil, nil, []byte(`{"type":"text-delta","text":"x"}`), &param)
}
