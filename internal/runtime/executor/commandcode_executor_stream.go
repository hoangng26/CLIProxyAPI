package executor

import (
	"bufio"
	"bytes"
	"context"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/thinking"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
	log "github.com/sirupsen/logrus"
)

// ExecuteStream streams NDJSON lines through the commandcode->responseFormat translator.
func (e *CommandCodeExecutor) ExecuteStream(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (_ *cliproxyexecutor.StreamResult, err error) {
	baseModel := thinking.ParseSuffix(req.Model).ModelName
	reporter := helps.NewExecutorUsageReporter(ctx, e, baseModel, auth)
	defer reporter.TrackFailure(ctx, &err)

	from := opts.SourceFormat
	responseFormat := cliproxyexecutor.ResponseFormatOrSource(opts)
	to := sdktranslator.FromString("commandcode")

	body, errPrep := e.prepareBody(ctx, req, opts, from, to, baseModel)
	if errPrep != nil {
		return nil, errPrep
	}
	reporter.SetTranslatedReasoningEffort(body, e.Identifier())

	httpResp, translated, errDo := e.doUpstream(ctx, auth, body, reporter)
	if errDo != nil {
		return nil, errDo
	}

	out := make(chan cliproxyexecutor.StreamChunk)
	go func() {
		defer close(out)
		defer func() {
			if errClose := httpResp.Body.Close(); errClose != nil {
				log.Errorf("commandcode executor: close response body error: %v", errClose)
			}
			reporter.EnsurePublished(ctx)
		}()

		scanner := bufio.NewScanner(httpResp.Body)
		scanner.Buffer(nil, 1_048_576)
		var param any
		// Terminal events ("finish" and "error") cause the responseFormat converter
		// to emit its own final chunk. If none is seen before the body ends, we
		// inject a synthetic finish so the client still gets a terminal chunk.
		sawTerminalEvent := false

		for scanner.Scan() {
			line := helps.StripCommandCodeDataPrefix(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			helps.AppendAPIResponseChunk(ctx, e.cfg, line)
			if helps.IsCommandCodeTerminalEvent(line) {
				sawTerminalEvent = true
			}
			if u := helps.ParseCommandCodeUsageLine(line); u.TotalTokens > 0 || u.InputTokens > 0 || u.OutputTokens > 0 {
				reporter.Publish(ctx, u)
			}
			chunks := sdktranslator.TranslateStream(ctx, to, responseFormat, req.Model, opts.OriginalRequest, translated, bytes.Clone(line), &param)
			for i := range chunks {
				select {
				case out <- cliproxyexecutor.StreamChunk{Payload: chunks[i]}:
				case <-ctx.Done():
					return
				}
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
		if !sawTerminalEvent {
			// Upstream ended without a terminal event (e.g. a mid-response abort or
			// max-token cutoff). Emit a synthetic finish so the client still sees a
			// completed stream instead of a truncated one.
			helps.RecordAPIResponseError(ctx, e.cfg, helps.NewCommandCodeIncompleteStreamError())
			chunks := sdktranslator.TranslateStream(ctx, to, responseFormat, req.Model, opts.OriginalRequest, translated, []byte(`{"type":"finish","finishReason":"stop"}`), &param)
			for i := range chunks {
				select {
				case out <- cliproxyexecutor.StreamChunk{Payload: chunks[i]}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return &cliproxyexecutor.StreamResult{Headers: httpResp.Header.Clone(), Chunks: out}, nil
}
