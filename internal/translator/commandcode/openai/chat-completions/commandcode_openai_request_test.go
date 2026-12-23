package chat_completions

import (
	"runtime"
	"testing"

	"github.com/MoeForge/moego/ojson"
)

func TestConvertOpenAIRequestToCommandCode_SystemAndTools(t *testing.T) {
	in := []byte(`{
	  "model":"deepseek/deepseek-v4-flash",
	  "messages":[
	    {"role":"system","content":"be brief"},
	    {"role":"user","content":"hi"}
	  ],
	  "tools":[{"type":"function","function":{"name":"ping","description":"p","parameters":{"type":"object"}}}],
	  "max_tokens": 128,
	  "temperature": 0.2,
	  "top_p": 0.9
	}`)
	out, err := ConvertOpenAIRequestToCommandCode("deepseek/deepseek-v4-flash", in, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ojson.GetBytesNoCopy(out, "params.stream").Bool() {
		t.Fatal("params.stream want true")
	}
	if ojson.GetBytesNoCopy(out, "params.system").String() != "be brief" {
		t.Fatalf("system=%s", ojson.GetBytesNoCopy(out, "params.system").Raw)
	}
	if ojson.GetBytesNoCopy(out, "params.max_tokens").Int() != 128 {
		t.Fatalf("max_tokens=%d", ojson.GetBytesNoCopy(out, "params.max_tokens").Int())
	}
	if ojson.GetBytesNoCopy(out, "params.temperature").Float() != 0.2 {
		t.Fatalf("temperature=%v", ojson.GetBytesNoCopy(out, "params.temperature").Float())
	}
	if ojson.GetBytesNoCopy(out, "params.top_p").Float() != 0.9 {
		t.Fatalf("top_p=%v", ojson.GetBytesNoCopy(out, "params.top_p").Float())
	}
	msgs := ojson.GetBytesNoCopy(out, "params.messages")
	if !msgs.IsArray() || len(msgs.Array()) != 1 {
		t.Fatalf("messages=%s", msgs.Raw)
	}
	if msgs.Array()[0].Get("role").String() != "user" {
		t.Fatal("system must not remain in messages")
	}
	if !msgs.Array()[0].Get("content").IsArray() {
		t.Fatal("content must be array")
	}
	if ojson.GetBytesNoCopy(out, "params.tools.0.name").String() != "ping" {
		t.Fatal("tools not converted")
	}
	if ojson.GetBytesNoCopy(out, "threadId").String() == "" {
		t.Fatal("threadId required")
	}
}

func TestConvertOpenAIRequestToCommandCode_DefaultsAndTokenFallbacks(t *testing.T) {
	// Default max_tokens=64000 and temperature=0.3
	outDefault, err := ConvertOpenAIRequestToCommandCode("m", []byte(`{"messages":[{"role":"user","content":"hi"}]}`), false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := ojson.GetBytesNoCopy(outDefault, "params.max_tokens").Int(); got != 64000 {
		t.Fatalf("default max_tokens=%d want 64000", got)
	}
	if got := ojson.GetBytesNoCopy(outDefault, "params.temperature").Float(); got != 0.3 {
		t.Fatalf("default temperature=%v want 0.3", got)
	}

	// Null max_tokens must not suppress a numeric fallback.
	outNullPrimary, err := ConvertOpenAIRequestToCommandCode("m", []byte(`{"messages":[{"role":"user","content":"hi"}],"max_tokens":null,"max_completion_tokens":2048,"temperature":null,"top_p":null}`), false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := ojson.GetBytesNoCopy(outNullPrimary, "params.max_tokens").Int(); got != 2048 {
		t.Fatalf("null max_tokens fallback=%d want 2048", got)
	}
	if got := ojson.GetBytesNoCopy(outNullPrimary, "params.temperature").Float(); got != 0.3 {
		t.Fatalf("null temperature=%v want default 0.3", got)
	}
	if ojson.GetBytesNoCopy(outNullPrimary, "params.top_p").Exists() {
		t.Fatalf("null top_p should be omitted: %s", outNullPrimary)
	}

	// max_completion_tokens fallback
	outCompletion, err := ConvertOpenAIRequestToCommandCode("m", []byte(`{"messages":[{"role":"user","content":"hi"}],"max_completion_tokens":2048}`), false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := ojson.GetBytesNoCopy(outCompletion, "params.max_tokens").Int(); got != 2048 {
		t.Fatalf("max_completion_tokens fallback=%d want 2048", got)
	}

	// max_output_tokens fallback
	outOutput, err := ConvertOpenAIRequestToCommandCode("m", []byte(`{"messages":[{"role":"user","content":"hi"}],"max_output_tokens":4096}`), false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := ojson.GetBytesNoCopy(outOutput, "params.max_tokens").Int(); got != 4096 {
		t.Fatalf("max_output_tokens fallback=%d want 4096", got)
	}
}

func TestConvertOpenAIRequestToCommandCode_MultimodalUserParts(t *testing.T) {
	in := []byte(`{
	  "messages":[
	    {"role":"user","content":[
	      {"type":"text","text":"look at this"},
	      {"type":"image_url","image_url":{"url":"https://example.com/a.png"}}
	    ]}
	  ]
	}`)
	out, err := ConvertOpenAIRequestToCommandCode("m", in, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	content := ojson.GetBytesNoCopy(out, "params.messages.0.content").Array()
	if len(content) != 2 {
		t.Fatalf("len(content)=%d want 2: %s", len(content), out)
	}
	if content[0].Get("text").String() != "look at this" {
		t.Fatalf("part0=%s", content[0].Raw)
	}
	if content[1].Get("text").String() != "[image omitted]" {
		t.Fatalf("part1=%s", content[1].Raw)
	}
}

func TestConvertOpenAIRequestToCommandCode_ToolCallsAndResults(t *testing.T) {
	in := []byte(`{
	  "messages":[
	    {"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"ping","arguments":"{\"x\":1}"}}]},
	    {"role":"tool","tool_call_id":"c1","name":"ping","content":"pong"}
	  ]
	}`)
	out, err := ConvertOpenAIRequestToCommandCode("m", in, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	msgs := ojson.GetBytesNoCopy(out, "params.messages").Array()
	if len(msgs) != 2 {
		t.Fatalf("messages=%s", ojson.GetBytesNoCopy(out, "params.messages").Raw)
	}
	asst := msgs[0]
	if asst.Get("content.0.type").String() != "tool-call" {
		t.Fatalf("assistant block=%s", asst.Get("content").Raw)
	}
	if asst.Get("content.0.toolCallId").String() != "c1" {
		t.Fatal("toolCallId missing")
	}
	if asst.Get("content.0.input.x").Int() != 1 {
		t.Fatalf("input=%s", asst.Get("content.0.input").Raw)
	}
	tool := msgs[1]
	if tool.Get("role").String() != "tool" {
		t.Fatal("tool role")
	}
	if tool.Get("content.0.type").String() != "tool-result" {
		t.Fatalf("tool content=%s", tool.Get("content").Raw)
	}
	if tool.Get("content.0.output.value").String() != "pong" {
		t.Fatal("tool output")
	}
	if tool.Get("content.0.toolName").String() != "ping" {
		t.Fatalf("toolName=%q", tool.Get("content.0.toolName").String())
	}
	if ojson.GetBytesNoCopy(out, "params.stream").Bool() {
		t.Fatal("stream want false")
	}
}

func TestConvertOpenAIRequestToCommandCode_BackfillsToolNameAndCallID(t *testing.T) {
	// OpenCode/AI SDK style: tool messages often omit "name" and may only send call_id.
	in := []byte(`{
	  "messages":[
	    {"role":"assistant","content":null,"tool_calls":[
	      {"id":"c1","type":"function","function":{"name":"ping","arguments":"{}"}},
	      {"id":"c2","type":"function","function":{"name":"pong","arguments":"{\"y\":2}"}}
	    ]},
	    {"role":"tool","tool_call_id":"c1","content":"one"},
	    {"role":"tool","call_id":"c2","content":"two"}
	  ]
	}`)
	out, err := ConvertOpenAIRequestToCommandCode("m", in, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	msgs := ojson.GetBytesNoCopy(out, "params.messages").Array()
	if len(msgs) != 3 {
		t.Fatalf("messages=%s", ojson.GetBytesNoCopy(out, "params.messages").Raw)
	}

	if got := msgs[1].Get("content.0.toolCallId").String(); got != "c1" {
		t.Fatalf("tool1 toolCallId=%q", got)
	}
	if got := msgs[1].Get("content.0.toolName").String(); got != "ping" {
		t.Fatalf("tool1 toolName=%q want ping (backfilled)", got)
	}
	if got := msgs[1].Get("content.0.output.value").String(); got != "one" {
		t.Fatalf("tool1 output=%q", got)
	}

	if got := msgs[2].Get("content.0.toolCallId").String(); got != "c2" {
		t.Fatalf("tool2 toolCallId=%q want c2 from call_id fallback", got)
	}
	if got := msgs[2].Get("content.0.toolName").String(); got != "pong" {
		t.Fatalf("tool2 toolName=%q want pong (backfilled)", got)
	}
	if got := msgs[2].Get("content.0.output.value").String(); got != "two" {
		t.Fatalf("tool2 output=%q", got)
	}
}

func TestConvertToolsRaw_OpenAIAndAnthropic(t *testing.T) {
	in := ojson.Parse(`[
	  {"type":"function","function":{"name":"oa","description":"d1","parameters":{"type":"object"}}},
	  {"name":"anth","description":"d2","input_schema":{"type":"object","properties":{"a":{"type":"string"}}}}
	]`)
	raw, ok := ConvertToolsRaw(in)
	if !ok {
		t.Fatal("expected ConvertToolsRaw ok=true")
	}
	arr := ojson.ParseBytes(raw).Array()
	if len(arr) != 2 {
		t.Fatalf("len=%d raw=%s", len(arr), raw)
	}
	if arr[0].Get("name").String() != "oa" || !arr[0].Get("input_schema").Exists() {
		t.Fatalf("tool0=%s", arr[0].Raw)
	}
	if arr[1].Get("name").String() != "anth" || arr[1].Get("input_schema.properties.a.type").String() != "string" {
		t.Fatalf("tool1=%s", arr[1].Raw)
	}
}

func TestConvertOpenAIRequestToCommandCode_InvalidJSON(t *testing.T) {
	if _, err := ConvertOpenAIRequestToCommandCode("m", []byte(`{invalid`), false); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestBuildCommandCodeEnvelopeDoc_ZodShape(t *testing.T) {
	doc := BuildCommandCodeEnvelopeDoc("deepseek/deepseek-v4-pro", true)
	out := doc.Bytes()
	if ojson.GetBytesNoCopy(out, "memory").Type != ojson.Null {
		t.Fatalf("memory type=%s raw=%s", ojson.GetBytesNoCopy(out, "memory").Type, out)
	}
	if ojson.GetBytesNoCopy(out, "permissionMode").String() != "standard" {
		t.Fatalf("permissionMode=%s", ojson.GetBytesNoCopy(out, "permissionMode").Raw)
	}
	if !ojson.GetBytesNoCopy(out, "config").IsObject() {
		t.Fatalf("config must be object: %s", out)
	}
	if ojson.GetBytesNoCopy(out, "config.environment").String() != runtime.GOOS {
		t.Fatalf("config.environment=%s want %s", ojson.GetBytesNoCopy(out, "config.environment").String(), runtime.GOOS)
	}
	if ojson.GetBytesNoCopy(out, "params.model").String() != "deepseek/deepseek-v4-pro" {
		t.Fatalf("params.model=%s", ojson.GetBytesNoCopy(out, "params.model").Raw)
	}
	if !ojson.GetBytesNoCopy(out, "params.stream").Bool() {
		t.Fatal("params.stream want true")
	}
	if ojson.GetBytesNoCopy(out, "threadId").String() == "" {
		t.Fatal("threadId required")
	}
	if ojson.GetBytesNoCopy(out, "params.messages").Exists() {
		t.Fatal("envelope must not set params.messages")
	}
}

func TestConvertOpenAIRequestToCommandCode_DataBridgeEdgeCases(t *testing.T) {
	in := []byte(`{
		"max_tokens": 350000,
		"output_config": {"effort": "high"},
		"messages": [
			{"role": "assistant", "reasoning_content": "   ", "tool_calls": [{"id": "c1", "function": {"name": "read_file", "arguments": "not-json"}}]},
			{"role": "tool", "tool_call_id": "c1", "is_error": true, "content": "boom"},
			{"role": "tool", "tool_call_id": "missing_id", "content": "ok"}
		]
	}`)
	out, err := ConvertOpenAIRequestToCommandCode("m", in, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := ojson.GetBytesNoCopy(out, "params.max_tokens").Int(); got != 200000 {
		t.Fatalf("capped max_tokens=%d want 200000", got)
	}
	if got := ojson.GetBytesNoCopy(out, "params.reasoning_effort").String(); got != "high" {
		t.Fatalf("params.reasoning_effort=%q want high", got)
	}
	// Empty whitespace reasoning_content must not emit a dummy reasoning block.
	if got := ojson.GetBytesNoCopy(out, "params.messages.0.content.0.type").String(); got != "tool-call" {
		t.Fatalf("assistant content.0.type=%q want tool-call", got)
	}
	if got := ojson.GetBytesNoCopy(out, "params.messages.0.content.0.input.raw").String(); got != "not-json" {
		t.Fatalf("rescued input.raw=%q want not-json", got)
	}
	if got := ojson.GetBytesNoCopy(out, "params.messages.1.content.0.output.type").String(); got != "error-text" {
		t.Fatalf("error tool output.type=%q want error-text", got)
	}
	if got := ojson.GetBytesNoCopy(out, "params.messages.2.content.0.toolName").String(); got != "unknown" {
		t.Fatalf("missing toolName=%q want unknown", got)
	}
}
