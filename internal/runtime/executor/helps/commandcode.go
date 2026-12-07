package helps

import (
	"bytes"
	"net/http"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
)

const commandCodeIncompleteStreamMessage = "stream error: stream disconnected before completion: CommandCode stream closed before the finish event"

type commandCodeIncompleteStreamError struct {
	code int
	msg  string
}

func (e commandCodeIncompleteStreamError) Error() string   { return e.msg }
func (e commandCodeIncompleteStreamError) StatusCode() int { return e.code }

// NewCommandCodeIncompleteStreamError returns an error marking a CommandCode NDJSON
// stream that ended before a terminal event was received.
func NewCommandCodeIncompleteStreamError() error {
	return commandCodeIncompleteStreamError{
		code: http.StatusRequestTimeout,
		msg:  commandCodeIncompleteStreamMessage,
	}
}

// StripCommandCodeDataPrefix trims whitespace and an optional leading "data:" SSE
// prefix from an NDJSON line.
func StripCommandCodeDataPrefix(line []byte) []byte {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return nil
	}
	if bytes.HasPrefix(line, []byte("data:")) {
		line = bytes.TrimSpace(line[5:])
	}
	return line
}

// IsCommandCodeTerminalEvent reports whether a CommandCode NDJSON line is a
// terminal "finish" or "error" event.
func IsCommandCodeTerminalEvent(line []byte) bool {
	line = StripCommandCodeDataPrefix(line)
	if len(line) == 0 {
		return false
	}
	switch ojson.GetBytesNoCopy(line, "type").String() {
	case "finish", "error":
		return true
	default:
		return false
	}
}

// ParseCommandCodeUsage scans a full CommandCode NDJSON payload and returns the
// last non-zero usage detail found.
func ParseCommandCodeUsage(data []byte) usage.Detail {
	var last usage.Detail
	for _, line := range bytes.Split(data, []byte("\n")) {
		if u := ParseCommandCodeUsageLine(line); u.TotalTokens > 0 || u.InputTokens > 0 || u.OutputTokens > 0 {
			last = u
		}
	}
	if last.TotalTokens == 0 && (last.InputTokens > 0 || last.OutputTokens > 0) {
		last.TotalTokens = last.InputTokens + last.OutputTokens
	}
	return last
}

// ParseCommandCodeUsageLine extracts token usage from a single CommandCode NDJSON line.
func ParseCommandCodeUsageLine(line []byte) usage.Detail {
	line = StripCommandCodeDataPrefix(line)
	if len(line) == 0 {
		return usage.Detail{}
	}
	node := ojson.GetBytesNoCopy(line, "totalUsage")
	if !node.Exists() {
		node = ojson.GetBytesNoCopy(line, "usage")
	}
	if !node.Exists() {
		return usage.Detail{}
	}
	u := usage.Detail{
		InputTokens:  firstCommandCodeInt(node, "promptTokens", "prompt_tokens", "inputTokens", "input_tokens"),
		OutputTokens: firstCommandCodeInt(node, "completionTokens", "completion_tokens", "outputTokens", "output_tokens"),
	}
	if v := node.Get("totalTokens"); v.Exists() {
		u.TotalTokens = v.Int()
	} else if v := node.Get("total_tokens"); v.Exists() {
		u.TotalTokens = v.Int()
	} else {
		u.TotalTokens = u.InputTokens + u.OutputTokens
	}
	return u
}

func firstCommandCodeInt(node ojson.Result, keys ...string) int64 {
	for _, k := range keys {
		if v := node.Get(k); v.Exists() {
			return v.Int()
		}
	}
	return 0
}
