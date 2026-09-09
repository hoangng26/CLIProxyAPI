package responses

import (
	"context"
	"testing"

	"github.com/tidwall/gjson"
)

func TestConvertOpenAIChatCompletionsRequestToOpenAIResponses(t *testing.T) {
	body := ConvertOpenAIChatCompletionsRequestToOpenAIResponses("gpt-5", []byte(`{"model":"gpt-5","messages":[{"role":"system","content":"be concise"},{"role":"user","content":"hello"}],"tools":[{"type":"function","function":{"name":"lookup","description":"find","parameters":{"type":"object"}}}],"max_tokens":32}`), false)
	if got := gjson.GetBytes(body, "model").String(); got != "gpt-5" {
		t.Fatalf("model = %q", got)
	}
	if got := gjson.GetBytes(body, "instructions").String(); got != "be concise" {
		t.Fatalf("instructions = %q", got)
	}
	if got := gjson.GetBytes(body, "input.0.content.0.text").String(); got != "hello" {
		t.Fatalf("input text = %q; body=%s", got, body)
	}
	if got := gjson.GetBytes(body, "tools.0.name").String(); got != "lookup" {
		t.Fatalf("tool name = %q; body=%s", got, body)
	}
	if got := gjson.GetBytes(body, "max_output_tokens").Int(); got != 32 {
		t.Fatalf("max output tokens = %d", got)
	}
}

func TestConvertOpenAIResponsesResponseToOpenAI(t *testing.T) {
	var param any
	out := ConvertOpenAIResponsesResponseToOpenAI(context.Background(), "gpt-5", nil, nil, []byte(`data: {"type":"response.output_text.delta","delta":"hello"}`), &param)
	if len(out) != 1 || gjson.GetBytes(out[0], "choices.0.delta.content").String() != "hello" {
		t.Fatalf("out = %s", out)
	}
}

func TestConvertClaudeRequestToOpenAIResponses(t *testing.T) {
	body := ConvertClaudeRequestToOpenAIResponses("gpt-5", []byte(`{"model":"gpt-5","max_tokens":32,"messages":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}`), false)
	if got := gjson.GetBytes(body, "input.0.content.0.text").String(); got != "hello" {
		t.Fatalf("input text = %q; body=%s", got, body)
	}
	if got := gjson.GetBytes(body, "max_output_tokens").Int(); got != 32 {
		t.Fatalf("max output tokens = %d; body=%s", got, body)
	}
}
