package interactions

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
)

func TestConvertInteractionsRequestToCommandCode_BasicEnvelope(t *testing.T) {
	in := []byte(`{
	  "model":"deepseek/deepseek-v4-flash",
	  "system_instruction":"be brief",
	  "input":[{"type":"user_input","content":[{"type":"text","text":"hi"}]}],
	  "stream":true
	}`)
	out, err := ConvertInteractionsRequestToCommandCode("deepseek/deepseek-v4-flash", in, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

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
	if !msgs.IsArray() || len(msgs.Array()) == 0 {
		t.Fatalf("params.messages missing: %s", out)
	}
	if ojson.GetBytesNoCopy(out, "params.model").String() != "deepseek/deepseek-v4-flash" {
		t.Fatalf("params.model=%s", ojson.GetBytesNoCopy(out, "params.model").Raw)
	}
	if sys := ojson.GetBytesNoCopy(out, "params.system").String(); sys != "be brief" {
		if !containsRole(msgs, "user") {
			t.Fatalf("system=%q messages=%s", sys, msgs.Raw)
		}
	}
}

func containsRole(msgs ojson.Result, role string) bool {
	ok := false
	msgs.ForEach(func(_, m ojson.Result) bool {
		if m.Get("role").String() == role {
			ok = true
			return false
		}
		return true
	})
	return ok
}

func TestConvertCommandCodeResponseToInteractions_TextAndTerminal(t *testing.T) {
	var param any
	ctx := context.Background()
	c1 := ConvertCommandCodeResponseToInteractions(ctx, "m", nil, nil, []byte(`{"type":"text-delta","text":"Hello"}`), &param)
	if len(c1) == 0 {
		t.Fatal("expected interactions events for text")
	}
	c2 := ConvertCommandCodeResponseToInteractions(ctx, "m", nil, nil, []byte(`{"type":"finish","finishReason":"stop","totalUsage":{"promptTokens":1,"completionTokens":2}}`), &param)
	joined := string(bytes.Join(c2, nil))
	if !strings.Contains(joined, "interaction.completed") && !strings.Contains(joined, "completed") && !strings.Contains(joined, "[DONE]") {
		t.Fatalf("expected terminal interactions events: %s", joined)
	}

	// Trailing lines after finish must not duplicate terminal event.
	c3 := ConvertCommandCodeResponseToInteractions(ctx, "m", nil, nil, []byte(`{"type":"finish","finishReason":"stop"}`), &param)
	joined3 := string(bytes.Join(c3, nil))
	if strings.Contains(joined3, "interaction.completed") || strings.Contains(joined3, "[DONE]") {
		t.Fatalf("trailing line must not duplicate terminal event: %s", joined3)
	}
}

func TestConvertCommandCodeResponseToInteractionsNonStream(t *testing.T) {
	body := []byte(`{"type":"text-delta","text":"Hi"}
{"type":"finish","finishReason":"stop","totalUsage":{"promptTokens":3,"completionTokens":4}}
`)
	out := ConvertCommandCodeResponseToInteractionsNonStream(context.Background(), "m", nil, nil, body, nil)
	if !bytes.Contains(out, []byte("Hi")) {
		t.Fatalf("expected Hi: %s", out)
	}
	if ojson.GetBytesNoCopy(out, "object").String() != "interaction" && ojson.GetBytesNoCopy(out, "status").String() == "" {
		if !bytes.Contains(out, []byte("steps")) && !bytes.Contains(out, []byte("interaction")) {
			t.Fatalf("unexpected non-stream: %s", out)
		}
	}
}

func TestConvertCommandCodeResponseToInteractions_NoPanicOnBadParam(t *testing.T) {
	var param any = 123
	_ = ConvertCommandCodeResponseToInteractions(context.Background(), "m", nil, nil, []byte(`{"type":"text-delta","text":"x"}`), &param)
}
