package helps

import (
	"net/http"
	"testing"
)

func TestCommandCodeUsageLine(t *testing.T) {
	t.Run("prefers totalUsage over usage and supports camelCase", func(t *testing.T) {
		line := []byte(`{"type":"finish","usage":{"promptTokens":1,"completionTokens":2},"totalUsage":{"promptTokens":10,"completionTokens":20}}`)
		got := ParseCommandCodeUsageLine(line)
		if got.InputTokens != 10 || got.OutputTokens != 20 || got.TotalTokens != 30 {
			t.Fatalf("ParseCommandCodeUsageLine() = %+v, want Input=10 Output=20 Total=30", got)
		}
	})

	t.Run("supports snake_case and explicit total_tokens", func(t *testing.T) {
		line := []byte(`{"type":"finish","usage":{"prompt_tokens":7,"completion_tokens":8,"total_tokens":20}}`)
		got := ParseCommandCodeUsageLine(line)
		if got.InputTokens != 7 || got.OutputTokens != 8 || got.TotalTokens != 20 {
			t.Fatalf("ParseCommandCodeUsageLine() = %+v, want Input=7 Output=8 Total=20", got)
		}
	})

	t.Run("supports inputTokens/outputTokens and data prefix", func(t *testing.T) {
		line := []byte(`data: {"type":"finish","totalUsage":{"inputTokens":4,"outputTokens":6,"totalTokens":10}}`)
		got := ParseCommandCodeUsageLine(line)
		if got.InputTokens != 4 || got.OutputTokens != 6 || got.TotalTokens != 10 {
			t.Fatalf("ParseCommandCodeUsageLine() = %+v, want Input=4 Output=6 Total=10", got)
		}
	})

	t.Run("ParseCommandCodeUsage picks last non-zero usage line", func(t *testing.T) {
		body := []byte("{\"type\":\"text-delta\",\"textDelta\":\"hi\"}\n{\"type\":\"step-finish\",\"usage\":{\"promptTokens\":3,\"completionTokens\":4}}\n{\"type\":\"finish\",\"totalUsage\":{\"promptTokens\":12,\"completionTokens\":18}}\n")
		got := ParseCommandCodeUsage(body)
		if got.InputTokens != 12 || got.OutputTokens != 18 || got.TotalTokens != 30 {
			t.Fatalf("ParseCommandCodeUsage() = %+v, want Input=12 Output=18 Total=30", got)
		}
	})

	t.Run("parses inputTokenDetails cacheReadTokens and cacheWriteTokens", func(t *testing.T) {
		line := []byte(`{"type":"finish","totalUsage":{"inputTokens":100,"outputTokens":25,"inputTokenDetails":{"cacheReadTokens":60,"cacheWriteTokens":15}}}`)
		got := ParseCommandCodeUsageLine(line)
		if got.InputTokens != 100 || got.OutputTokens != 25 || got.TotalTokens != 125 || got.CacheReadTokens != 60 || got.CachedTokens != 60 || got.CacheCreationTokens != 15 {
			t.Fatalf("ParseCommandCodeUsageLine() = %+v, want cacheRead=60 cacheCreate=15", got)
		}
	})
}

func TestSlugifyCommandCodePath(t *testing.T) {
	if got := SlugifyCommandCodePath("/home/u/My Project"); got != "home-u-my-project" {
		t.Fatalf("SlugifyCommandCodePath() = %q, want %q", got, "home-u-my-project")
	}
	if got := SlugifyCommandCodePath("/Users/MAC/Workspace/CLIProxyAPI"); got != "users-mac-workspace-cli-proxy-api" {
		t.Fatalf("SlugifyCommandCodePath() = %q, want %q", got, "users-mac-workspace-cli-proxy-api")
	}
}

func TestCommandCodeTerminalEvent(t *testing.T) {
	cases := []struct {
		name string
		line string
		want bool
	}{
		{name: "finish", line: `{"type":"finish","finishReason":"stop"}`, want: true},
		{name: "error", line: `{"type":"error","error":"boom"}`, want: true},
		{name: "data prefixed finish", line: `data: {"type":"finish"}`, want: true},
		{name: "text-delta", line: `{"type":"text-delta","textDelta":"hello"}`, want: false},
		{name: "empty", line: "   ", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsCommandCodeTerminalEvent([]byte(tc.line)); got != tc.want {
				t.Fatalf("IsCommandCodeTerminalEvent(%q) = %v, want %v", tc.line, got, tc.want)
			}
		})
	}
}

func TestCommandCodeIncompleteStreamError(t *testing.T) {
	err := NewCommandCodeIncompleteStreamError()
	if err == nil {
		t.Fatal("NewCommandCodeIncompleteStreamError() = nil, want non-nil")
	}
	statusErr, ok := err.(interface{ StatusCode() int })
	if !ok {
		t.Fatalf("error %T does not implement StatusCode() int", err)
	}
	if statusErr.StatusCode() != http.StatusRequestTimeout {
		t.Fatalf("StatusCode() = %d, want %d", statusErr.StatusCode(), http.StatusRequestTimeout)
	}
}
