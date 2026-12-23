package claude

import (
	"testing"

	"github.com/MoeForge/moego/ojson"
	. "github.com/router-for-me/CLIProxyAPI/v8/internal/constant"
	itranslator "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/translator"
)

func assertZodEnvelope(t *testing.T, out []byte) {
	t.Helper()
	if ojson.GetBytesNoCopy(out, "memory").Type != ojson.Null {
		t.Fatalf("memory must be null: %s", out)
	}
	if ojson.GetBytesNoCopy(out, "permissionMode").String() != "standard" {
		t.Fatalf("permissionMode must be standard: %s", out)
	}
	if !ojson.GetBytesNoCopy(out, "config").IsObject() {
		t.Fatalf("config must be object: %s", out)
	}
	msgs := ojson.GetBytesNoCopy(out, "params.messages")
	if !msgs.Exists() || !msgs.IsArray() {
		t.Fatalf("params.messages must be array: %s", out)
	}
}

func TestConvertClaudeRequestToCommandCode_MinimalZod(t *testing.T) {
	in := []byte(`{"model":"deepseek/deepseek-v4-pro","max_tokens":32,"messages":[{"role":"user","content":"Hello"}]}`)
	out, err := ConvertClaudeRequestToCommandCode("deepseek/deepseek-v4-pro", in, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertZodEnvelope(t, out)
	if ojson.GetBytesNoCopy(out, "params.model").String() != "deepseek/deepseek-v4-pro" {
		t.Fatalf("params.model=%s", ojson.GetBytesNoCopy(out, "params.model").Raw)
	}
	if !ojson.GetBytesNoCopy(out, "params.stream").Bool() {
		t.Fatal("params.stream want true")
	}
	if ojson.GetBytesNoCopy(out, "params.max_tokens").Int() != 32 {
		t.Fatalf("max_tokens=%s", ojson.GetBytesNoCopy(out, "params.max_tokens").Raw)
	}
	msgs := ojson.GetBytesNoCopy(out, "params.messages").Array()
	if len(msgs) != 1 || msgs[0].Get("role").String() != "user" {
		t.Fatalf("messages=%s", ojson.GetBytesNoCopy(out, "params.messages").Raw)
	}
	if msgs[0].Get("content.0.text").String() != "Hello" {
		t.Fatalf("user text=%s", msgs[0].Get("content").Raw)
	}
}

func TestConvertClaudeRequestToCommandCode_UsesDefaultsForNullParameters(t *testing.T) {
	in := []byte(`{"max_tokens":null,"temperature":null,"top_p":null,"messages":[{"role":"user","content":"hi"}]}`)
	out, err := ConvertClaudeRequestToCommandCode("m", in, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := ojson.GetBytesNoCopy(out, "params.max_tokens").Int(); got != 64000 {
		t.Fatalf("max_tokens=%d want 64000", got)
	}
	if got := ojson.GetBytesNoCopy(out, "params.temperature").Float(); got != 0.3 {
		t.Fatalf("temperature=%v want 0.3", got)
	}
	if ojson.GetBytesNoCopy(out, "params.top_p").Exists() {
		t.Fatalf("null top_p should be omitted: %s", out)
	}
}

func TestConvertClaudeRequestToCommandCode_SystemStringAndArray(t *testing.T) {
	inStr := []byte(`{"system":"be concise","messages":[{"role":"user","content":"hi"}]}`)
	outStr, err := ConvertClaudeRequestToCommandCode("m", inStr, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ojson.GetBytesNoCopy(outStr, "params.system").String() != "be concise" {
		t.Fatalf("system=%q", ojson.GetBytesNoCopy(outStr, "params.system").String())
	}

	inArr := []byte(`{
	  "system":[{"type":"text","text":"a"},{"type":"text","text":"b"}],
	  "messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]
	}`)
	outArr, err := ConvertClaudeRequestToCommandCode("m", inArr, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ojson.GetBytesNoCopy(outArr, "params.system").String() != "a\n\nb" {
		t.Fatalf("system=%q", ojson.GetBytesNoCopy(outArr, "params.system").String())
	}
}

func TestConvertClaudeRequestToCommandCode_ThinkingTextToolUseAndResult(t *testing.T) {
	in := []byte(`{
	  "messages":[
	    {"role":"assistant","content":[
	      {"type":"thinking","thinking":"internal"},
	      {"type":"text","text":"calling ping"},
	      {"type":"tool_use","id":"c1","name":"ping","input":{"x":1}}
	    ]},
	    {"role":"user","content":[{"type":"tool_result","tool_use_id":"c1","content":"pong"}]}
	  ],
	  "tools":[{"name":"ping","description":"p","input_schema":{"type":"object"}}]
	}`)
	out, err := ConvertClaudeRequestToCommandCode("m", in, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertZodEnvelope(t, out)
	if ojson.GetBytesNoCopy(out, "params.tools.0.name").String() != "ping" {
		t.Fatalf("tools=%s", ojson.GetBytesNoCopy(out, "params.tools").Raw)
	}
	msgs := ojson.GetBytesNoCopy(out, "params.messages").Array()
	if len(msgs) != 2 {
		t.Fatalf("messages=%s", ojson.GetBytesNoCopy(out, "params.messages").Raw)
	}
	if msgs[0].Get("content.#").Int() != 2 {
		t.Fatalf("assistant should drop thinking and keep text+tool_use: %s", msgs[0].Get("content").Raw)
	}
	if msgs[0].Get("content.0.type").String() != "text" || msgs[0].Get("content.0.text").String() != "calling ping" {
		t.Fatalf("assistant content.0=%s", msgs[0].Get("content.0").Raw)
	}
	if msgs[0].Get("content.1.type").String() != "tool-call" {
		t.Fatalf("assistant content.1=%s", msgs[0].Get("content.1").Raw)
	}
	if msgs[0].Get("content.1.toolCallId").String() != "c1" {
		t.Fatal("toolCallId")
	}
	if msgs[0].Get("content.1.input.x").Int() != 1 {
		t.Fatalf("input=%s", msgs[0].Get("content.1.input").Raw)
	}
	if msgs[1].Get("role").String() != "tool" {
		t.Fatalf("tool role=%s", msgs[1].Raw)
	}
	if msgs[1].Get("content.0.toolName").String() != "ping" {
		t.Fatalf("backfill toolName=%q", msgs[1].Get("content.0.toolName").String())
	}
	if msgs[1].Get("content.0.output.value").String() != "pong" {
		t.Fatalf("tool output=%s", msgs[1].Get("content.0").Raw)
	}
}

func TestConvertClaudeRequestToCommandCode_MixedUserPreservesBlockOrder(t *testing.T) {
	in := []byte(`{
	  "messages":[
	    {"role":"assistant","content":[{"type":"tool_use","id":"c1","name":"ping","input":{}}]},
	    {"role":"user","content":[
	      {"type":"tool_result","tool_use_id":"c1","content":"pong"},
	      {"type":"text","text":"continue"}
	    ]}
	  ]
	}`)
	out, err := ConvertClaudeRequestToCommandCode("m", in, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertZodEnvelope(t, out)
	msgs := ojson.GetBytesNoCopy(out, "params.messages").Array()
	if len(msgs) != 3 {
		t.Fatalf("messages=%s", ojson.GetBytesNoCopy(out, "params.messages").Raw)
	}
	if msgs[1].Get("role").String() != "tool" {
		t.Fatalf("want tool then user, got messages=%s", ojson.GetBytesNoCopy(out, "params.messages").Raw)
	}
	if msgs[1].Get("content.0.output.value").String() != "pong" {
		t.Fatalf("tool output=%s", msgs[1].Raw)
	}
	if msgs[2].Get("role").String() != "user" || msgs[2].Get("content.0.text").String() != "continue" {
		t.Fatalf("want leftover text after tool, got messages=%s", ojson.GetBytesNoCopy(out, "params.messages").Raw)
	}
}

func TestConvertClaudeRequestToCommandCode_DropsThinkingAndImages(t *testing.T) {
	in := []byte(`{
	  "messages":[{
	    "role":"user",
	    "content":[
	      {"type":"thinking","thinking":"secret"},
	      {"type":"redacted_thinking","data":"x"},
	      {"type":"image","source":{"type":"base64","data":"abc"}},
	      {"type":"text","text":"keep"}
	    ]
	  }]
	}`)
	out, err := ConvertClaudeRequestToCommandCode("m", in, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	raw := ojson.GetBytesNoCopy(out, "params.messages").Raw
	if ojson.GetBytesNoCopy(out, "params.messages.0.content.#").Int() != 1 {
		t.Fatalf("want only leftover text, got %s", raw)
	}
	if ojson.GetBytesNoCopy(out, "params.messages.0.content.0.text").String() != "keep" {
		t.Fatalf("text=%s", raw)
	}
}

func TestConvertClaudeRequestToCommandCode_InvalidJSONReturnsError(t *testing.T) {
	_, err := ConvertClaudeRequestToCommandCode("m", []byte(`not-json`), false)
	if err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestConvertClaudeRequestToCommandCode_AllPartsDroppedEmitsEmptyUser(t *testing.T) {
	in := []byte(`{"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","data":"x"}}]}]}`)
	out, err := ConvertClaudeRequestToCommandCode("m", in, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertZodEnvelope(t, out)
	msgs := ojson.GetBytesNoCopy(out, "params.messages").Array()
	if len(msgs) != 1 || msgs[0].Get("role").String() != "user" {
		t.Fatalf("want one empty user, got %s", ojson.GetBytesNoCopy(out, "params.messages").Raw)
	}
}

func TestClaudeCommandCodeRegistered(t *testing.T) {
	out := itranslator.Request(Claude, CommandCode, "deepseek/deepseek-v4-pro", []byte(`{"messages":[{"role":"user","content":"Hello"}]}`), true)
	if ojson.GetBytesNoCopy(out, "memory").Type != ojson.Null {
		t.Fatalf("registry did not use Claude mapper: %s", out)
	}
	if !ojson.GetBytesNoCopy(out, "params.messages").IsArray() {
		t.Fatalf("params.messages: %s", out)
	}
}
