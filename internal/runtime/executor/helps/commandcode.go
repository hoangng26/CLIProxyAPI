package helps

import (
	"bytes"
	"net/http"
	"os"
	"strings"
	"unicode"

	"github.com/MoeForge/moego/ojson"
	"github.com/MoeForge/moego/regexp"
	ccchat "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/commandcode/openai/chat-completions"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	"golang.org/x/text/unicode/norm"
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
	counts := ccchat.ParseCommandCodeUsageCounts(node)
	u := usage.Detail{
		InputTokens:         counts.Input,
		OutputTokens:        counts.Output,
		CacheReadTokens:     counts.CacheRead,
		CachedTokens:        counts.CacheRead,
		CacheCreationTokens: counts.CacheWrite,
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

var (
	ccDecamelRe1 = regexp.MustCompile(`([A-Z]{2,})(\d+)`)
	ccDecamelRe2 = regexp.MustCompile(`([a-z\d])([A-Z]{2,})`)
	ccDecamelRe3 = regexp.MustCompile(`([a-z\d])([A-Z])`)
	ccDecamelRe4 = regexp.MustCompile(`([A-Z]+)([A-Z][a-rt-z\d]+)`)
	ccNonAlnumRe = regexp.MustCompile(`[^a-z\d]+`)
)

var ccCharReplacements = map[rune]string{
	'&': " and ", 'ß': "ss", 'ẞ': "Ss",
	'ä': "ae", 'Ä': "Ae", 'ö': "oe", 'Ö': "Oe", 'ü': "ue", 'Ü': "Ue",
	'Æ': "AE", 'æ': "ae", 'Ø': "O", 'ø': "o", 'Œ': "OE", 'œ': "oe",
	'Ð': "D", 'ð': "d", 'Đ': "D", 'đ': "d", 'Þ': "TH", 'þ': "th",
	'Ł': "L", 'ł': "l", 'ı': "i",
}

// SlugifyCommandCodePath converts a working directory path into the kebab-case
// x-project-slug expected by CommandCode CLI headers.
func SlugifyCommandCodePath(value string) string {
	var b strings.Builder
	for _, r := range value {
		if rep, ok := ccCharReplacements[r]; ok {
			b.WriteString(rep)
		} else {
			b.WriteRune(r)
		}
	}
	decomposed := norm.NFD.String(b.String())
	var stripped strings.Builder
	for _, r := range decomposed {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		stripped.WriteRune(r)
	}
	s := stripped.String()
	s = ccDecamelRe1.ReplaceAllString(s, "$1 $2")
	s = ccDecamelRe2.ReplaceAllString(s, "$1 $2")
	s = ccDecamelRe3.ReplaceAllString(s, "$1 $2")
	s = ccDecamelRe4.ReplaceAllString(s, "$1 $2")
	s = strings.ToLower(s)
	s = ccNonAlnumRe.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

// DefaultCommandCodeProjectSlug returns the slugified current working directory.
func DefaultCommandCodeProjectSlug() string {
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return SlugifyCommandCodePath(wd)
}
