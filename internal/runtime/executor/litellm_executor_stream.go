package executor

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/thinking"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
	log "github.com/sirupsen/logrus"
)

// ExecuteStream sends a streaming native request to LiteLLM Proxy and forwards SSE chunks.
func (e *LiteLLMExecutor) ExecuteStream(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (_ *cliproxyexecutor.StreamResult, err error) {
	reporter := helps.NewExecutorUsageReporter(ctx, e, thinking.ParseSuffix(req.Model).ModelName, auth)
	defer reporter.TrackFailure(ctx, &err)

	path, ok := helps.LiteLLMTargetPath(opts.SourceFormat)
	if !ok {
		return nil, statusErr{code: http.StatusBadRequest, msg: fmt.Sprintf("litellm executor: unsupported source format %q", opts.SourceFormat)}
	}
	body, forceAlias, errPrepare := e.prepareNativeBody(ctx, auth, req, opts)
	if errPrepare != nil {
		return nil, errPrepare
	}
	reporter.SetTranslatedReasoningEffort(body, opts.SourceFormat.String())

	httpResp, errDo := e.doUpstream(ctx, auth, path, body, opts.Headers, reporter)
	if errDo != nil {
		return nil, errDo
	}
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		data, errRead := io.ReadAll(httpResp.Body)
		if errClose := httpResp.Body.Close(); errClose != nil {
			log.Errorf("litellm executor: close error body error: %v", errClose)
		}
		helps.AppendAPIResponseChunk(ctx, e.cfg, data)
		if errRead != nil {
			helps.RecordAPIResponseError(ctx, e.cfg, errRead)
			return nil, errRead
		}
		return nil, statusErr{code: httpResp.StatusCode, msg: string(data)}
	}

	out := make(chan cliproxyexecutor.StreamChunk)
	go func() {
		defer close(out)
		defer func() {
			if errClose := httpResp.Body.Close(); errClose != nil {
				log.Errorf("litellm executor: close stream body error: %v", errClose)
			}
		}()

		scanner := bufio.NewScanner(httpResp.Body)
		scanner.Buffer(nil, 52_428_800)
		for scanner.Scan() {
			line := scanner.Bytes()
			helps.AppendAPIResponseChunk(ctx, e.cfg, line)
			switch opts.SourceFormat {
			case sdktranslator.FormatClaude:
				if detail, okUsage := helps.ParseClaudeStreamUsage(line); okUsage {
					reporter.Publish(ctx, detail)
				}
			case sdktranslator.FormatOpenAIResponse:
				if detail, okUsage := helps.ParseLiteLLMResponsesStreamUsage(line); okUsage {
					reporter.Publish(ctx, detail)
				}
			default:
				if detail, okUsage := helps.ParseOpenAIStreamUsage(line); okUsage {
					reporter.Publish(ctx, detail)
				}
			}

			var chunkBytes []byte
			if opts.SourceFormat == sdktranslator.FormatOpenAI {
				payload, okData := helps.ExtractLiteLLMOpenAIDataPayload(line)
				if !okData {
					continue
				}
				chunkBytes = bytes.Clone(helps.RewriteResponseModelDoc(payload, forceAlias))
			} else {
				rewritten := helps.RewriteLiteLLMStreamLine(line, forceAlias)
				chunkBytes = make([]byte, len(rewritten)+1)
				copy(chunkBytes, rewritten)
				chunkBytes[len(rewritten)] = '\n'
			}

			select {
			case out <- cliproxyexecutor.StreamChunk{Payload: chunkBytes}:
			case <-ctx.Done():
				return
			}
		}
		if errScan := scanner.Err(); errScan != nil {
			helps.RecordAPIResponseError(ctx, e.cfg, errScan)
			reporter.PublishFailure(ctx, errScan)
			select {
			case out <- cliproxyexecutor.StreamChunk{Err: errScan}:
			case <-ctx.Done():
			}
			return
		}
		reporter.EnsurePublished(ctx)
	}()

	return &cliproxyexecutor.StreamResult{Headers: httpResp.Header.Clone(), Chunks: out}, nil
}
